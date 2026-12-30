package propose

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/shopspring/decimal"
)

// Candidates are every account's current proposals, with their evidence,
// and how each account's last proposal call went. Items are keyed by the
// pattern that made them, since one file holds every model pattern's. The
// built-in patterns' shared call is keyed by the bare account, and an added
// pattern's own call by its pattern too.
type Candidates struct {
	RefreshedAt *time.Time            `json:"refreshed_at,omitempty"`
	Calls       map[string]Call       `json:"calls"`
	Items       map[string]*Candidate `json:"items"`
}

// Call is how the last proposal call for an account went.
type Call struct {
	// AccountLabel is the account's label, as a person would know it.
	AccountLabel string    `json:"account_label"`
	At           time.Time `json:"at"`
	Status       string    `json:"status"`
	Model        string    `json:"model,omitempty"`
	Error        string    `json:"error,omitempty"`
	// Action is what the person can do about a skipped call, when it
	// waits on them rather than on time passing.
	Action string `json:"action,omitempty"`
	// Budget is which budget stopped a skipped call: pace, total, added
	// or off.
	Budget string `json:"budget,omitempty"`
	// Problem is what the person is told about a call that failed, or was
	// skipped until they act.
	Problem  string `json:"problem,omitempty"`
	Proposed int    `json:"proposed"`
	// Read is how much of the account's history the call was given.
	Read *history.Coverage `json:"read,omitempty"`
	// Input identifies what the call read, so an unchanged history is not
	// sent again.
	Input string `json:"input,omitempty"`
	// CompleteAt is when the last done call read every session. A sample
	// reads sessions newer than it first.
	CompleteAt time.Time `json:"complete_at,omitzero"`
	// Patterns are how each pattern's list in a done call's answer went, by
	// pattern id.
	Patterns map[string]PatternCall `json:"patterns,omitempty"`
}

// PatternCall is how one pattern's list in a call's answer went.
type PatternCall struct {
	Status   string `json:"status"`
	Proposed int    `json:"proposed"`
	Error    string `json:"error,omitempty"`
}

// allDone reports whether every pattern's list in the call was read.
func (c Call) allDone() bool { return len(c.failed()) == 0 }

// failed are the patterns whose list in the call couldn't be read, in id
// order.
func (c Call) failed() []string {
	out := []string{}
	for _, id := range slices.Sorted(maps.Keys(c.Patterns)) {
		if c.Patterns[id].Status != CallDone {
			out = append(out, id)
		}
	}
	return out
}

// SampledLines say, for each call made at at that read a sample, how much
// it read and what it had to spend, in account order.
func (c *Candidates) SampledLines(at time.Time) []string {
	out := []string{}
	for _, key := range slices.Sorted(maps.Keys(c.Calls)) {
		x := c.Calls[key]
		if x.Status != CallDone || !x.At.Equal(at.UTC()) || x.Read == nil || !x.Read.Sampled {
			continue
		}
		out = append(out, fmt.Sprintf("%s: read %d of %d sessions, sampled to fit $%s left of %s", x.AccountLabel, x.Read.SessionsShown, x.Read.Sessions, x.Read.AllotmentUSD.StringFixed(2), budgetName(x.Read.Paced)))
	}
	return out
}

// Problems are the lines to warn about and the notes to show for the calls:
// one line for each budget that stopped calls in the latest refresh, then
// each other call's problem, in key order. A budget skip from an earlier
// refresh gives no line, and a $0 budget gives a note, not a problem.
func Problems(calls map[string]Call) (problems, notes []string) {
	var latest time.Time
	for _, x := range calls {
		if x.At.After(latest) {
			latest = x.At
		}
	}
	problems = []string{}
	byBudget := map[string][]string{}
	var others []string
	for _, key := range slices.Sorted(maps.Keys(calls)) {
		x := calls[key]
		if x.Status == CallSkipped && x.Action != "" && !x.At.Equal(latest) {
			continue
		}
		if x.Status == CallSkipped && x.Budget != "" {
			if !slices.Contains(byBudget[x.Budget], x.AccountLabel) {
				byBudget[x.Budget] = append(byBudget[x.Budget], x.AccountLabel)
			}
			continue
		}
		if x.Problem != "" && !slices.Contains(others, x.Problem) {
			others = append(others, x.Problem)
		}
	}
	if total, ok := byBudget[budgetTotal]; ok {
		for _, a := range byBudget[budgetPace] {
			if !slices.Contains(total, a) {
				total = append(total, a)
			}
		}
		byBudget[budgetTotal] = total
		delete(byBudget, budgetPace)
	}
	for _, b := range []string{budgetTotal, budgetAdded, budgetPace} {
		if accounts, ok := byBudget[b]; ok {
			problems = append(problems, budgetProblem(b, accounts))
		}
	}
	problems = append(problems, others...)
	if accounts, ok := byBudget[budgetOff]; ok {
		notes = append(notes, budgetProblem(budgetOff, accounts))
	}
	return problems, notes
}

// budgetProblem is the one line for the accounts a budget stopped. It names
// the command that changes the budget and the one that refreshes now.
func budgetProblem(budget string, accounts []string) string {
	labels := make([]string, len(accounts))
	for i, a := range accounts {
		labels[i] = text.Printable(a)
	}
	who := "The last refresh skipped calls for " + strings.Join(labels, ", ")
	name := config.CommandName
	switch budget {
	case budgetPace:
		return fmt.Sprintf("%s: the last 7 days' share of the AI budget has too little left. %s recommendations refresh reads now, from the 30-day budget. %s config set budget.usd_30d <dollars> changes the budget.", who, name, name)
	case budgetAdded:
		return fmt.Sprintf("%s: packs that are not built in have spent their share of the AI budget. %s config set budget.added_percent <percent> changes their share, then %s recommendations refresh reads now.", who, name, name)
	case budgetOff:
		return fmt.Sprintf("The AI budget was $0 at the last refresh, so recommendations reuse earlier reviews. %s config set budget.usd_30d <dollars> turns on new ones.", name)
	}
	return fmt.Sprintf("%s: the AI budget has too little left for the last 30 days. %s config set budget.usd_30d <dollars> changes the budget, then %s recommendations refresh reads now.", who, name, name)
}

// Proposal call statuses. A skipped call was not made or was refused, and
// nothing was charged; a failed one waits failedRetry on the same input.
const (
	CallDone      = "done"
	CallUnchanged = "unchanged"
	CallSkipped   = "skipped"
	CallFailed    = "failed"
)

// Candidate is one proposed recommendation and its evidence. Verification
// builds its item from the proposal.
type Candidate struct {
	Proposal proposal             `json:"proposal"`
	Item     store.Recommendation `json:"item"`
	// Citations are what the proposal cited, as a later digest names it:
	// prompt IDs, job keys and command group keys.
	Citations []string `json:"citations"`
	Verified  bool     `json:"verified"`
	// Rejection is why it failed verification.
	Rejection string `json:"rejection,omitempty"`
}

func candidatesPath(dir string) string { return filepath.Join(dir, "recommendation-candidates.json") }

// LoadCandidates reads the saved candidates; none saved, or a file that
// does not decode, is none.
func LoadCandidates(dir string) (*Candidates, error) {
	path := candidatesPath(dir)
	c := &Candidates{}
	var read *fs.PathError
	if err := fsutil.ReadJSON(path, c); errors.As(err, &read) && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("could not read %s: %w", path, err)
	} else if err != nil {
		c = &Candidates{}
	}
	if c.Items == nil {
		c.Items = map[string]*Candidate{}
	}
	if c.Calls == nil {
		c.Calls = map[string]Call{}
	}
	// A file written before records were keyed by pattern has no item_id and
	// no pack: the key is the id, and only one pattern produced them.
	for id, x := range c.Items {
		if x == nil {
			delete(c.Items, id)
			continue
		}
		if x.Item.ItemID != "" {
			continue
		}
		x.Item.ItemID = id
		x.Item.PackID, x.Item.PatternID = status.FirstProducer, status.FirstProducer
	}
	// The map was keyed by the item id alone, on which two patterns collide.
	keyed := make(map[string]*Candidate, len(c.Items))
	for _, x := range c.Items {
		keyed[status.Key(x.Item)] = x
	}
	c.Items = keyed
	return c, nil
}

// SaveCandidates writes the candidates. The caller holds the state
// directory's run lock.
func SaveCandidates(dir string, c *Candidates) error {
	return fsutil.AtomicJSON(candidatesPath(dir), c)
}

// PruneCalls deletes the records of calls that no pack makes now: an added
// pack that is gone, a disabled pattern's, or one of a pack's calls after
// its patterns moved, so no stale record keeps its warning line. calls are
// every call a run with no skipped pack makes. A record such a call may
// still read is kept: its own, and its patterns' own from before they
// shared one. The caller holds the run lock.
func PruneCalls(dir string, calls [][]Config) error {
	c, err := LoadCandidates(dir)
	if err != nil {
		return err
	}
	live := map[string]bool{}
	for _, cfgs := range calls {
		g, err := newGroup(cfgs)
		if err != nil {
			return err
		}
		live[g.callKey("")] = true
		for _, cfg := range g {
			live[cfg.callKey("")] = true
		}
	}
	n := len(c.Calls)
	maps.DeleteFunc(c.Calls, func(key string, _ Call) bool {
		// The built-in patterns' shared call is keyed by the account alone;
		// a refresh drops an account that is gone.
		i := strings.LastIndex(key, "\x00")
		return i >= 0 && !live[key[:i+1]]
	})
	if len(c.Calls) == n {
		return nil
	}
	return SaveCandidates(dir, c)
}

// Verified are cfg's candidates that passed verification, most valuable
// first: by monthly dollars plus minutes at $1 a minute, then by how often
// cited. One file holds every model pattern's items, so the rest are left.
func (c *Candidates) Verified(cfg Config) []store.Recommendation {
	out := []store.Recommendation{}
	for _, x := range c.Items {
		if x.Verified && cfg.owns(x.Item) {
			out = append(out, x.Item)
		}
	}
	// A record with no savings or evidence sorts last; code patterns make
	// none, and a proposed item always has both.
	value := func(i store.Recommendation) decimal.Decimal {
		v := decimal.Zero
		if i.Savings == nil {
			return v
		}
		if i.Savings.USDPerMonth != nil {
			v = *i.Savings.USDPerMonth
		}
		if m := i.Savings.MinutesPerMonth; m != nil {
			v = v.Add(decimal.NewFromInt(int64(*m)))
		}
		return v
	}
	count := func(i store.Recommendation) int {
		if i.Evidence == nil {
			return 0
		}
		return i.Evidence.Count
	}
	slices.SortFunc(out, func(a, b store.Recommendation) int {
		return cmp.Or(value(b).Cmp(value(a)), cmp.Compare(count(b), count(a)), cmp.Compare(a.ItemID, b.ItemID))
	})
	return out
}

// replace sets the digest account's candidates to its proposals, keeping
// those the person acted on, and returns how many items they make.
func (c *Candidates) replace(proposals []proposal, d *history.Digest, s status.Statuses, cfg Config) int {
	account := d.Account
	key := func(id string) string {
		return status.Key(store.Recommendation{PackID: cfg.PackID, PatternID: cfg.PatternID, ItemID: id})
	}
	earlier := map[string]bool{}
	for k, x := range c.Items {
		if x.Item.AccountKey == account.Key && cfg.owns(x.Item) {
			earlier[x.Item.ItemID] = true
			if _, acted := s[status.Key(x.Item)]; !acted {
				delete(c.Items, k)
			}
		}
	}
	proposed := map[string]bool{}
	for _, p := range proposals {
		refs := []string{}
		for _, label := range p.Citations {
			if ref, ok := d.Ref(label); ok {
				refs = append(refs, ref)
			}
		}
		p.Citations = nil
		if p.Signal.Type == signalJob {
			// A label this digest doesn't have would name another job in a
			// later one, so the signal is left without a value.
			j, ok := d.Job(p.Signal.Value)
			p.Signal.Value = ""
			if ok {
				p.Signal.Value = j.Key
			}
		}
		id := p.SameAs
		acted := s[key(id)].Item.AccountKey == account.Key && s[key(id)].Status != ""
		if id == "" || !earlier[id] && !acted {
			id = candidateID(account.Key, p.Kind, p.Signal, p.Existing, p.Title)
		}
		if proposed[id] {
			x := c.Items[key(id)]
			x.Citations = slices.Compact(slices.Sorted(slices.Values(append(x.Citations, refs...))))
			continue
		}
		proposed[id] = true
		slices.Sort(refs)
		c.Items[key(id)] = &Candidate{Proposal: p, Item: store.Recommendation{
			PackID: cfg.PackID, PackVersion: cfg.PackVersion,
			PatternID: cfg.PatternID, PatternVersion: cfg.PatternVersion,
			ItemID: id, AccountKey: account.Key,
		}, Citations: slices.Compact(refs)}
	}
	return len(proposed)
}

// restoreUnread puts back the earlier items a sampled call dropped whose
// cited prompts are all in sessions it didn't read: it never saw their
// evidence. An item it could see and didn't propose again stays dropped.
func (c *Candidates) restoreUnread(earlier map[string]*Candidate, d *history.Digest, keep map[*history.Session]bool) {
	if keep == nil {
		return
	}
	unread := map[string]bool{}
	for _, s := range d.Sessions {
		for _, t := range s.Turns {
			unread[t.Parsed.Prompt.ID] = !keep[s]
		}
	}
	for k, x := range earlier {
		if _, ok := c.Items[k]; ok || len(x.Citations) == 0 {
			continue
		}
		if !slices.ContainsFunc(x.Citations, func(ref string) bool { return !unread[ref] }) {
			c.Items[k] = x
		}
	}
}

// candidateID names a recommendation by what it is about, not its wording,
// so a later proposal of the same thing finds it. Its signal is normalized.
func candidateID(account, kind string, s Signal, existing, title string) string {
	key := []string{account, kind, existing, s.Type, s.Value, s.Project}
	if s.Type == SignalNone || s.Type == "" {
		key = []string{account, kind, existing, strings.ToLower(oneLine(title))}
	}
	return "rec-" + collected.Hash([]byte(strings.Join(key, "\x00")))[:10]
}

// fixPrompt is what the person's agent is asked to do to apply an item,
// before store.WrapFix guards it.
func fixPrompt(i *store.Recommendation) string {
	return fmt.Sprintf("Make this change to my AI agent setup.\n\nWhy: %s\n\nChange:\n%s", i.Text[store.SlotReport], i.Text[store.SlotNextStep])
}

// Restamp puts back a refresh time, for a caller whose later work failed.
// The gate on the next propose call reads it.
func Restamp(dir string, at *time.Time) error {
	c, err := LoadCandidates(dir)
	if err != nil {
		return err
	}
	c.RefreshedAt = at
	return SaveCandidates(dir, c)
}
