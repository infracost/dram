// Package propose runs a pattern's detection.model block: a model proposes
// changes to a person's agent setup from a digest of their history, and code
// checks each proposal against that history and works out every figure.
package propose

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/review"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/shopspring/decimal"
)

// The proposal call: its effort, how long it may run, the answer it is
// budgeted for, and how long a call that failed on the same input waits.
const (
	proposeEffort  = "medium"
	proposeTimeout = 15 * time.Minute
	proposeOutput  = 24_000
	failedRetry    = 24 * time.Hour
)

// defaultModels are the models that propose recommendations when settings
// name none: the most capable, since the call reads two weeks of history.
// Codex uses the model the account's config.toml sets, else its review
// model.
var defaultModels = map[string]string{config.Claude: "claude-opus-5-5"}

// proposeTarget is one account a refresh proposes for: which agent's CLI
// runs the call, under which account directory, what it reads, and on which
// model.
type proposeTarget struct {
	agent       string
	config      agent.Config
	modelChoice string
	// digest is the widest window any pattern reads, which the call reads;
	// windows holds a pattern's own when it reads less, by pattern id.
	digest  *history.Digest
	windows map[string]*history.Digest
	setup   agentSetup
}

// model is the model the target's call runs on.
func (t proposeTarget) model() string {
	return cmp.Or(t.modelChoice, defaultModels[t.agent], t.setup.account.Model, t.config.Model)
}

// window is the digest cfg's verify and confirm read: its own window.
func (t proposeTarget) window(cfg Config) *history.Digest {
	if d := t.windows[cfg.PatternID]; d != nil {
		return d
	}
	return t.digest
}

// Proposer makes a refresh's proposal calls against the shared usage
// ledger. Each call is reserved at its estimate and settled at what it cost;
// a saved agent pause, an unpriced model or a spent budget skips it.
type Proposer struct {
	Budget review.Budget
	// Headroom skips a Codex account whose plan use is past this percent.
	Headroom int
	// AddedPercent is the share of the budget packs that are not built in
	// may spend together. 0 or 100 leaves them uncapped.
	AddedPercent int
	// Open starts the agent's CLI for a target; the func it returns ends it.
	Open func(ctx context.Context, name string, c agent.Config) (agent.Runner, func(), error)
	// mu guards the candidates, and the budget check with its reservation,
	// while calls for several accounts run at once.
	mu       sync.Mutex
	usage    collected.RunUsage
	byAgent  map[string]collected.RunUsage
	outcomes Outcomes
}

// Usage is what the calls this proposer settled used.
func (p *Proposer) Usage() collected.RunUsage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.usage
}

// UsageByAgent is Usage split by the agent each call went through.
func (p *Proposer) UsageByAgent() map[string]collected.RunUsage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.byAgent)
}

// Outcomes count how the calls this proposer sent ended. A call left
// unchanged was not sent and is not counted.
type Outcomes struct {
	Done, Failed                                                  int
	SkippedBudget, SkippedLimit, SkippedUnavailable, SkippedOther int
}

func (p *Proposer) Outcomes() Outcomes {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.outcomes
}

func (o *Outcomes) count(call Call, skip *skipError) {
	switch {
	case call.Status == CallDone:
		o.Done++
	case skip != nil && skip.kind == skipBudget:
		o.SkippedBudget++
	case skip != nil && skip.kind == skipLimit:
		o.SkippedLimit++
	case skip != nil && skip.kind == skipUnavailable:
		o.SkippedUnavailable++
	case call.Status == CallSkipped:
		o.SkippedOther++
	default:
		o.Failed++
	}
}

// skipKind is what stopped a call: the budget, the agent's limit, an agent
// that would not start, or anything else.
type skipKind int

const (
	skipOther skipKind = iota
	skipBudget
	skipLimit
	skipUnavailable
)

// skipError is a call that was not made, or was refused: nothing was
// charged. action, when set, says what would let it run.
type skipError struct {
	reason, action string
	kind           skipKind
	// budget is which budget stopped the call, when one did.
	budget string
}

// Which budget stopped a call; Call.Budget and the docs use these values.
const (
	budgetPace  = "pace"
	budgetTotal = "total"
	budgetAdded = "added"
	budgetOff   = "off"
)

func (e *skipError) Error() string { return e.reason }

// planned is one account's call before it is sent: the full request, what
// it costs with no session text and with all of it, and what it may spend.
type planned struct {
	t     proposeTarget
	model string
	req   request
	call  Call
	// fixed and full are the call's estimates with no session text and with
	// every session; priced is false when the catalog has no price.
	fixed, full decimal.Decimal
	priced      bool
	// fixedBytes is the history text with no session in it.
	fixedBytes int
	// allot is what the call may spend; paced is set when the 7-day pace,
	// not the 30-day budget, set it.
	allot decimal.Decimal
	paced bool
	// off is set when the 30-day budget is $0: no new reviews.
	off bool
	// refused is why call would refuse the account, so it is allotted nothing.
	refused error
}

// send asks the target's model for proposals and replaces the account's
// candidates with them, pattern by pattern, reading a sample of the sessions
// when its allotment can't cover them all. A call that is skipped or fails
// leaves the candidates as they were, and so does a pattern whose list is
// missing or unreadable. It records how the call went under the account,
// and returns an error only when the ledger can't be written. Safe for
// several accounts at once.
func (p *Proposer) send(ctx context.Context, c *Candidates, s status.Statuses, pl *planned) error {
	t, call := pl.t, pl.call
	req, err := pl.req, pl.refused
	var keep map[*history.Session]bool
	if err == nil {
		req, keep, err = p.sampled(pl)
	}
	var answer []byte
	if err == nil {
		call.Read = &req.read
		answer, err = p.call(ctx, t, req, pl.model, pl.allot, pl.paced)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var skip *skipError
	switch {
	case errors.Is(err, errLedger):
		return err
	case err == nil:
		var got map[string]json.RawMessage
		if got, err = split(answer); err == nil {
			var earlier map[string]*Candidate
			if keep != nil {
				earlier = maps.Clone(c.Items)
			}
			call.Patterns = map[string]PatternCall{}
			var errs []error
			for _, cfg := range req.cfgs {
				one := PatternCall{Status: CallDone}
				if proposals, perr := cfg.slice(got); perr != nil {
					one.Status, one.Error = CallFailed, text.Printable(sessions.Clip(perr.Error(), 300))
					errs = append(errs, perr)
				} else {
					one.Proposed = c.replace(proposals, t.digest, s, cfg)
					call.Proposed += one.Proposed
				}
				call.Patterns[cfg.PatternID] = one
			}
			// An answer no pattern could read judged nothing, so it is a
			// failed call and moves no complete_at.
			if len(errs) == len(req.cfgs) {
				err = errors.Join(errs...)
			} else {
				call.Status = CallDone
				if keep == nil {
					call.CompleteAt = call.At
				}
				c.restoreUnread(earlier, t.digest, keep)
			}
		}
	case errors.As(err, &skip):
		call.Status, call.Input, call.Action, call.Budget = CallSkipped, "", skip.action, skip.budget
	case ctx.Err() != nil:
		call.Status, call.Input = CallSkipped, ""
	}
	if err != nil {
		call.Error = text.Printable(sessions.Clip(err.Error(), 300))
	}
	switch {
	case call.Status == CallFailed:
		who := call.AccountLabel
		if !req.cfgs.merged() {
			who += ": " + strings.Join(req.cfgs.ids(), ", ")
		}
		call.Problem = fmt.Sprintf("%s: the last refresh couldn't propose: %s", who, call.Error)
	case call.Action != "":
		call.Problem = fmt.Sprintf("%s: the last refresh didn't propose: %s. %s.", call.AccountLabel, call.Error, call.Action)
	case !call.allDone():
		failed := []string{}
		for _, id := range call.failed() {
			failed = append(failed, call.Patterns[id].Error)
		}
		call.Problem = fmt.Sprintf("%s: the last refresh couldn't read every pattern's answer: %s", call.AccountLabel, strings.Join(failed, "; "))
	}
	c.Calls[req.cfgs.callKey(t.digest.Account.Key)] = call
	p.outcomes.count(call, skip)
	return nil
}

// plan is the full request a call for t sends, the call it records and its
// estimates, unless the call would read what the last one read: then it
// records that call as unchanged, or leaves a failed one until failedRetry
// has passed, and returns false. A done call where one pattern's list failed
// waits the same way. The input is keyed on the full history, so a smaller
// sample of the same window is still unchanged, unless an unpaced call may
// read in full what the last one sampled.
func (p *Proposer) plan(c *Candidates, s status.Statuses, t proposeTarget, model string, now time.Time, g group, paced bool) (*planned, bool) {
	req, call, ok := p.planCall(c, s, t, model, now, g, paced)
	if !ok {
		return nil, false
	}
	pl := &planned{t: t, model: model, req: req, call: call, refused: p.refused(t, model)}
	schema := len(g.proposalSchema())
	pl.full, pl.priced = review.Estimate(t.agent, model, len(req.input())+schema, g.output())
	none := req
	none.history, _ = t.digest.FittedTo(map[*history.Session]bool{}, math.MaxInt)
	pl.fixedBytes = len(none.history)
	pl.fixed, _ = review.Estimate(t.agent, model, len(none.input())+schema, g.output())
	return pl, true
}

func (p *Proposer) planCall(c *Candidates, s status.Statuses, t proposeTarget, model string, now time.Time, g group, paced bool) (request, Call, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := t.digest.Account.Key
	verified := make([]store.Recommendation, 0, len(c.Items))
	for _, cfg := range g {
		verified = append(verified, c.Verified(cfg)...)
	}
	current := []Rec{}
	for _, v := range Listed(verified, s, c.RefreshedAt, now, g.configs()).Items {
		if v.AccountKey == key && g.owns(v.Recommendation) {
			current = append(current, v)
		}
	}
	req := newRequest(t, current, g)
	input := collected.Hash([]byte(req.inputKey() + "\x00" + model))
	callKey := g.callKey(key)
	last, called := c.Calls[callKey]
	if !called {
		// The patterns' own records from before they shared a call: their
		// last full read still says which sessions a sample reads first.
		for _, cfg := range g {
			if old, ok := c.Calls[cfg.callKey(key)]; ok && old.CompleteAt.After(last.CompleteAt) {
				last.CompleteAt = old.CompleteAt
			}
		}
		// The pack's calls from before its patterns moved between calls.
		for k, old := range c.Calls {
			if !g.merged() && strings.HasPrefix(k, g[0].PackID+"\x00\x00") && strings.HasSuffix(k, "\x00"+key) && old.CompleteAt.After(last.CompleteAt) &&
				slices.ContainsFunc(g, func(cfg Config) bool { _, ok := old.Patterns[cfg.PatternID]; return ok }) {
				last.CompleteAt = old.CompleteAt
			}
		}
	}
	same := called && last.Input == input
	upgrade := !paced && last.Read != nil && last.Read.Sampled
	switch {
	case same && (last.Status == CallDone || last.Status == CallUnchanged) && last.allDone() && !upgrade:
		read := last.Read
		if read == nil {
			read = &req.read
		}
		c.Calls[callKey] = Call{AccountLabel: t.digest.Account.Label, At: now.UTC(), Status: CallUnchanged, Model: model, Proposed: last.Proposed, Input: input, Read: read, CompleteAt: last.CompleteAt, Patterns: last.Patterns}
		return req, Call{}, false
	case same && (last.Status == CallFailed || last.Status == CallDone && !last.allDone()) && now.Sub(last.At) < failedRetry:
		return req, Call{}, false
	}
	return req, Call{AccountLabel: t.digest.Account.Label, At: now.UTC(), Status: CallFailed, Model: model, Input: input, Read: &req.read, CompleteAt: last.CompleteAt}, true
}

// paceDays is how many days' share of the 30-day budget a paced call may
// spend: one Opus read costs more than one day's share at the default.
const paceDays = 7

// allot sets what each planned call may spend: the 30-day budget's
// remainder, or when paced the 7-day pace's if that is less. Calls are
// funded cheapest full read first, each its full read or what is left; one
// whose fixed cost doesn't fit what is left takes none of it. It returns the
// pace's remainder and the 30-day budget's.
func (p *Proposer) allot(plans []*planned, paced bool, now time.Time) (decimal.Decimal, decimal.Decimal) {
	p.mu.Lock()
	defer p.mu.Unlock()
	limit, spent := p.Budget.Budget()
	budgetLeft := decimal.Max(limit.Sub(spent), decimal.Zero)
	pace := limit.Mul(decimal.NewFromInt(paceDays)).Div(decimal.NewFromInt(30))
	paceLeft := decimal.Max(pace.Sub(p.Budget.SpentSince(now.Add(-paceDays*24*time.Hour), string(agent.KindRecommend))), decimal.Zero)
	left, byPace := budgetLeft, false
	if paced && paceLeft.LessThan(budgetLeft) {
		left, byPace = paceLeft, true
	}
	order := slices.Clone(plans)
	slices.SortStableFunc(order, func(a, b *planned) int { return a.full.Cmp(b.full) })
	for _, pl := range order {
		pl.paced, pl.off = byPace, limit.IsZero()
		if pl.refused != nil {
			continue
		}
		if pl.fixed.GreaterThan(left) {
			pl.allot = left
			continue
		}
		pl.allot = decimal.Min(pl.full, left)
		left = left.Sub(pl.allot)
	}
	return paceLeft, budgetLeft
}

// sampled is the planned request, or one reading a sample of the sessions
// when the allotment can't cover them all. It is a skipError when the
// allotment can't cover the fixed cost and one session. Sessions are picked
// by the share of the full read the allotment buys, and the text is then
// fitted to the bytes it buys, shortening it as a full read is shortened.
func (p *Proposer) sampled(pl *planned) (request, map[*history.Session]bool, error) {
	if !pl.priced || !pl.allot.LessThan(pl.full) {
		return pl.req, nil, nil
	}
	d := pl.t.digest
	keep := map[*history.Session]bool{}
	room := pl.allot.Sub(pl.fixed)
	if room.IsPositive() {
		share, _ := room.Div(pl.full.Sub(pl.fixed)).Float64()
		keep = d.Sample(pl.call.CompleteAt, share, seedOf(d))
	}
	if keep != nil && len(keep) == 0 {
		return pl.req, nil, &skipError{
			reason: fmt.Sprintf("%s has $%s left, too little to read one session", budgetName(pl.paced), pl.allot.StringFixed(2)),
			action: budgetAction(pl.paced),
			kind:   skipBudget,
			budget: budgetKind(pl.paced, pl.off),
		}
	}
	req := pl.req
	req.history, req.read = d.FittedTo(keep, pl.fixedBytes+historyBytes(pl.t.agent, pl.model, room))
	if keep != nil {
		req.read.AllotmentUSD, req.read.FullReadUSD, req.read.Paced = pl.allot, pl.full, pl.paced
	}
	return req, keep, nil
}

// historyBytes is how many bytes of session text room buys on model, less
// a little for the estimate's rounding.
func historyBytes(agentName, model string, room decimal.Decimal) int {
	const probe = 3_000_000
	none, _ := review.Estimate(agentName, model, 0, 0)
	some, _ := review.Estimate(agentName, model, probe, 0)
	perProbe := some.Sub(none)
	if !perProbe.IsPositive() {
		return 0
	}
	return max(int(room.Mul(decimal.NewFromInt(probe)).Div(perProbe).IntPart())-64, 0)
}

// seedOf picks a sample that changes only when the account's sessions do.
func seedOf(d *history.Digest) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(d.Account.Key))
	for _, s := range d.Sessions {
		_, _ = h.Write([]byte("\x00" + s.SessionID))
	}
	return h.Sum64()
}

func budgetName(paced bool) string {
	if paced {
		return "the last 7 days' share of the AI budget"
	}
	return "the AI budget"
}

func budgetAction(paced bool) string {
	if paced {
		return config.CommandName + " recommendations refresh reads now, from the 30-day budget"
	}
	return config.CommandName + " config set budget.usd_30d <dollars> raises the budget"
}

// budgetKind is which budget stopped a call: off when the 30-day budget is
// $0, else the pace or the 30-day budget.
func budgetKind(paced, off bool) string {
	switch {
	case off:
		return budgetOff
	case paced:
		return budgetPace
	}
	return budgetTotal
}

// errLedger wraps a failure to read or write the usage ledger.
var errLedger = errors.New("usage ledger")

// call makes the proposal call under the budget and its allotment, and
// returns its answer.
func (p *Proposer) call(ctx context.Context, t proposeTarget, req request, model string, allot decimal.Decimal, paced bool) ([]byte, error) {
	ledgerAccount := review.AccountID(t.agent, t.config)
	prompt, schema := req.input(), req.cfgs.proposalSchema()
	estimate, priced := review.Estimate(t.agent, model, len(prompt)+len(schema), req.cfgs.output())
	if !priced {
		return nil, &skipError{reason: fmt.Sprintf("the price catalog has no price for %s, so the call can't be budgeted", model)}
	}
	runner, closeRunner, err := p.Open(ctx, t.agent, t.config)
	if err != nil {
		return nil, &skipError{reason: err.Error(), kind: skipUnavailable}
	}
	defer closeRunner()
	rc := collected.ReviewCall{At: time.Now().UTC(), Kind: string(agent.KindRecommend), Agent: t.agent, Account: ledgerAccount, Model: model, PackTrust: req.cfgs[0].PackTrust, Priced: collected.PricedExact, EstimateUSD: estimate, ChargedUSD: estimate, Status: collected.CallPending}
	// A shared call names no one pattern; the built-in patterns all share it,
	// and an added pack's patterns share the pack's.
	if !req.cfgs.merged() {
		rc.PackID = req.cfgs[0].PackID
		if len(req.cfgs) == 1 {
			rc.PatternID = req.cfgs[0].PatternID
		}
	}
	id, err := p.reserve(rc, allot, paced)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, proposeTimeout)
	resp, runErr := runner.Run(callCtx, agent.Request{Kind: agent.KindRecommend, Model: model, Effort: req.cfgs.effort(), Prompt: prompt, Schema: []byte(schema)})
	cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	settled, limit, err := review.Settle(p.Budget, id, rc, resp, runErr)
	p.usage.Add(settled)
	if p.byAgent == nil {
		p.byAgent = map[string]collected.RunUsage{}
	}
	u := p.byAgent[settled.Agent]
	u.Add(settled)
	p.byAgent[settled.Agent] = u
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: %w", errLedger, err)
	case limit != nil:
		return nil, &skipError{reason: limit.Error(), kind: skipLimit}
	}
	return resp.Output, runErr
}

// refused is a skipError when the account can't be called whatever the
// budget: no model, Copilot, paused, or past its Codex plan headroom.
func (p *Proposer) refused(t proposeTarget, model string) error {
	if model == "" {
		return &skipError{reason: "no model is set for " + t.agent}
	}
	if t.agent == config.Copilot {
		return &skipError{reason: "Copilot's usage has no prices yet, so nothing it proposed could be figured"}
	}
	if limit := review.Blocked(p.Budget, p.Headroom, t.agent, review.AccountID(t.agent, t.config), t.config); limit != nil {
		return &skipError{reason: limit.Error(), kind: skipLimit}
	}
	return nil
}

// reserve records rc at its estimate if the budget and the call's allotment
// cover it. The check and the reservation are one step, so calls running at
// once can't both spend what is left.
func (p *Proposer) reserve(rc collected.ReviewCall, allot decimal.Decimal, paced bool) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	limit, spent := p.Budget.Budget()
	if limit.Sub(spent).LessThan(rc.EstimateUSD) {
		return "", &skipError{
			reason: fmt.Sprintf("the AI budget has $%s left of $%s, and this call is estimated at $%s", decimal.Max(limit.Sub(spent), decimal.Zero).StringFixed(2), limit.StringFixed(2), rc.EstimateUSD.StringFixed(2)),
			action: budgetAction(false),
			kind:   skipBudget,
			budget: budgetKind(false, limit.IsZero()),
		}
	}
	if allot.LessThan(rc.EstimateUSD) {
		return "", &skipError{
			reason: fmt.Sprintf("%s has $%s left for this call, and it is estimated at $%s", budgetName(paced), allot.StringFixed(2), rc.EstimateUSD.StringFixed(2)),
			action: budgetAction(paced),
			kind:   skipBudget,
			budget: budgetKind(paced, false),
		}
	}
	if err := p.reserveAdded(rc, limit); err != nil {
		return "", err
	}
	id, err := p.Budget.Reserve(rc)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errLedger, err)
	}
	return id, nil
}

// reserveAdded holds added packs to their share of the budget, so they
// cannot drain the rolling window the next run's built-in calls need.
func (p *Proposer) reserveAdded(rc collected.ReviewCall, limit decimal.Decimal) error {
	// Only 100 lifts the cap. 0 means none, which is what someone setting it
	// to stop added packs spending expects.
	if p.AddedPercent >= 100 || !added(rc.PackTrust) {
		return nil
	}
	share := limit.Mul(decimal.NewFromInt(int64(p.AddedPercent))).Div(decimal.NewFromInt(100))
	spent := p.Budget.AddedSpent()
	if spent.Add(rc.EstimateUSD).LessThanOrEqual(share) {
		return nil
	}
	return &skipError{
		reason: fmt.Sprintf("packs that are not built in may spend $%s of the $%s budget, and %s has spent $%s", share.StringFixed(2), limit.StringFixed(2), rc.PackID, spent.StringFixed(2)),
		action: config.CommandName + " config set budget.added_percent <percent> changes their share",
		kind:   skipBudget,
		budget: budgetAdded,
	}
}

// added reports whether a call belongs to a pack that is not built in. The
// id is not enough: an allowed repository may also ship an infracost/ id.
func added(trust string) bool {
	return trust != "" && trust != string(pack.TrustBuiltin)
}
