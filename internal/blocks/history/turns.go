package history

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/tasks"
	"github.com/shopspring/decimal"
)

// MaxWait caps one turn's wait when waits are summed, so a turn left
// running while the person was away cannot dominate a figure.
const MaxWait = 5 * time.Minute

// maxSubagentDepth bounds the walk from a subagent up to the session that
// started it.
const maxSubagentDepth = 8

// ParsedTurn is one prompt and what the agent did before the next prompt or
// background task notification.
type ParsedTurn struct {
	SessionRef *collected.Session
	Prompt     *collected.Evidence
	// Events are the turn's records in time order, the prompt first.
	Events []*collected.Evidence
	At     time.Time
	// Ended is when the turn's last record was written: the end of the
	// answer. Without an answer it is at.
	Ended time.Time
	// next is when the next turn or notification started, zero for the
	// session's last turn.
	next time.Time
	// Usage are the turn's own billed model calls and Sub its subagents',
	// each in time order.
	Usage, Sub []*collected.Usage
	// SpendHighUSD is the priced high estimate of all of them. priced is
	// false when any has no price, and then it is not a figure to show.
	SpendHighUSD decimal.Decimal
	Priced       bool
}

// Wait is how long the person waited for the answer, capped at maxWait.
func (t *ParsedTurn) Wait() time.Duration { return min(t.Ended.Sub(t.At), MaxWait) }

// Calls are the turn's own Calls and its subagents'.
func (t *ParsedTurn) Calls() []*collected.Usage { return append(slices.Clone(t.Usage), t.Sub...) }

// Index is what every account's digest reads from a report, built
// once so a refresh passes over the report once whatever its accounts.
type Index struct {
	report *collected.Report
	turns  map[string][]*ParsedTurn
	events []tasks.SessionEvidence
	rows   map[string]*collected.CostRow
	// rates are the published rates each model was priced at.
	rates map[string]*collected.Rate
	// owned are the calls by the session that made them or, for a
	// subagent's, the session that ran it.
	owned map[string][]*collected.Usage
}

// IndexReport indexes r for its digests.
func IndexReport(r *collected.Report) *Index {
	x := &Index{report: r, turns: map[string][]*ParsedTurn{}, rows: map[string]*collected.CostRow{}, rates: map[string]*collected.Rate{}, owned: map[string][]*collected.Usage{}}
	if r == nil || r.Activity == nil {
		return x
	}
	if c := r.Activity.APICost; c != nil {
		for i := range c.Rows {
			x.rows[c.Rows[i].UsageID] = &c.Rows[i]
		}
		for _, k := range slices.Sorted(maps.Keys(c.Models)) {
			if m := c.Models[k]; m.Rate != nil && x.rates[m.Model] == nil {
				x.rates[m.Model] = m.Rate
			}
		}
	}
	metas := map[string]collected.SessionMeta{}
	for _, s := range r.Activity.Sessions {
		metas[s.Meta.SessionID] = s.Meta
	}
	own := map[string][]*collected.Usage{}
	for i := range r.Usage {
		u := &r.Usage[i]
		if u.Synthetic() {
			continue
		}
		own[u.SessionID] = append(own[u.SessionID], u)
		owner := u.SessionID
		if meta, ok := metas[owner]; ok && meta.Subagent {
			owner = root(meta, metas)
		}
		x.owned[owner] = append(x.owned[owner], u)
	}
	for _, calls := range own {
		slices.SortStableFunc(calls, byTime)
	}
	x.events = tasks.SessionEvents(r, false)
	x.turns = turns(r, x.events, metas, own, x.rows)
	return x
}

// turns are each attended session's turns, by session ID. A subagent's
// calls go to the turn of its root session that was running when they were
// made. Calls between a task notification and the next prompt are in no turn.
func turns(r *collected.Report, events []tasks.SessionEvidence, metas map[string]collected.SessionMeta, usage map[string][]*collected.Usage, rows map[string]*collected.CostRow) map[string][]*ParsedTurn {
	out := map[string][]*ParsedTurn{}
	subagents := []collected.SessionMeta{}
	for i, s := range events {
		meta := s.Session.Meta
		switch {
		case meta.Subagent:
			subagents = append(subagents, meta)
			continue
		case tasks.Headless(meta) || out[meta.SessionID] != nil:
			continue
		}
		turns := buildTurns(&r.Activity.Sessions[i], s.Events, usage[meta.SessionID])
		if len(turns) > 0 {
			attribute(turns, usage[meta.SessionID])
			out[meta.SessionID] = turns
		}
	}
	for _, meta := range subagents {
		parent := root(meta, metas)
		for _, u := range usage[meta.SessionID] {
			if t := turnAt(out[parent], u.Timestamp); t != nil {
				t.Sub = append(t.Sub, u)
			}
		}
	}
	for _, turns := range out {
		for _, t := range turns {
			slices.SortStableFunc(t.Sub, byTime)
			t.SpendHighUSD, t.Priced = decimal.Zero, true
			for _, u := range t.Calls() {
				usd, ok := price(rows, u)
				t.SpendHighUSD, t.Priced = t.SpendHighUSD.Add(usd), t.Priced && ok
			}
		}
	}
	return out
}

// price is a call's priced high estimate, and false when it has none.
func price(rows map[string]*collected.CostRow, u *collected.Usage) (decimal.Decimal, bool) {
	row := rows[u.ID]
	if row == nil || row.Status != collected.CostEstimated || row.HighUSD == nil {
		return decimal.Zero, false
	}
	return *row.HighUSD, true
}

func byTime(a, b *collected.Usage) int {
	if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// root is the attended session a subagent was run from, walking up through
// subagents that ran it, or "" when the chain leaves the collected.
func root(meta collected.SessionMeta, metas map[string]collected.SessionMeta) string {
	for range maxSubagentDepth {
		id := parentSession(meta)
		parent, ok := metas[id]
		if !ok || !parent.Subagent {
			return id
		}
		meta = parent
	}
	return ""
}

// parentSession is the session a subagent's session was run from.
func parentSession(meta collected.SessionMeta) string {
	if meta.Source == "codex" {
		if parent := tasks.CodexParent(meta); parent != "" {
			return meta.Source + ":" + parent
		}
		return ""
	}
	// Claude Code names a subagent's session after its parent's.
	if i := strings.LastIndex(meta.SessionID, ":"); i > strings.Index(meta.SessionID, ":") {
		return meta.SessionID[:i]
	}
	return ""
}

// buildTurns splits a session's records into turns. A forked Codex session
// replays its parent's prompts when it starts; those carry turn IDs no call
// of its own does, and start no turn.
func buildTurns(session *collected.Session, events []*collected.Evidence, usage []*collected.Usage) []*ParsedTurn {
	codex := session.Meta.Source == "codex"
	ownTurns := map[string]bool{}
	for _, u := range usage {
		ownTurns[collected.RawText(u.Turn)] = true
	}
	replayed := func(e *collected.Evidence) bool {
		id := collected.RawText(e.Turn)
		return codex && len(session.Meta.ForkedFromID) > 0 && id != "" && !ownTurns[id]
	}
	turns := []*ParsedTurn{}
	var current *ParsedTurn
	end := func(at time.Time) {
		if current != nil && current.next.IsZero() {
			current.next = at
		}
	}
	for _, e := range events {
		switch {
		case e.Prompt && replayed(e):
			current = nil
		case e.Prompt:
			// A Codex prompt typed into a running turn steers that turn.
			if id := collected.RawText(e.Turn); codex && current != nil && id != "" && id == collected.RawText(current.Prompt.Turn) {
				current.Events = append(current.Events, e)
				current.Ended = later(current.Ended, e.Timestamp)
				continue
			}
			end(e.Timestamp)
			current = &ParsedTurn{SessionRef: session, Prompt: e, Events: []*collected.Evidence{e}, At: e.Timestamp, Ended: e.Timestamp}
			turns = append(turns, current)
		case e.Role == "user" && e.Task != nil:
			end(e.Timestamp)
			current = nil
		case current != nil:
			current.Events = append(current.Events, e)
			current.Ended = later(current.Ended, e.Timestamp)
		}
	}
	return turns
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// attribute matches each turn's model calls: by turn ID where the prompt
// and some calls carry one, else by time between the prompt and the next
// turn or notification, leaving out calls a turn ID already gave to a turn.
func attribute(turns []*ParsedTurn, usage []*collected.Usage) {
	byID := map[string][]*collected.Usage{}
	for _, u := range usage {
		if id := collected.RawText(u.Turn); id != "" {
			byID[id] = append(byID[id], u)
		}
	}
	claimed := map[*collected.Usage]bool{}
	serial := []*ParsedTurn{}
	for _, t := range turns {
		if calls := byID[collected.RawText(t.Prompt.Turn)]; collected.RawText(t.Prompt.Turn) != "" && len(calls) > 0 {
			t.Usage = calls
			for _, u := range calls {
				claimed[u] = true
			}
		} else {
			serial = append(serial, t)
		}
	}
	for _, u := range usage {
		if t := turnAt(serial, u.Timestamp); t != nil && !claimed[u] {
			t.Usage = append(t.Usage, u)
		}
	}
}

func within(t *ParsedTurn, at time.Time) bool {
	return !at.Before(t.At) && (t.next.IsZero() || at.Before(t.next))
}

// turnAt is the turn running at a moment, if any. Turns are in time order.
func turnAt(turns []*ParsedTurn, at time.Time) *ParsedTurn {
	// Equal counts as before, so i is the first turn after at.
	i, _ := slices.BinarySearchFunc(turns, at, func(t *ParsedTurn, at time.Time) int { return cmp.Or(t.At.Compare(at), -1) })
	i--
	if i < 0 || !within(turns[i], at) {
		return nil
	}
	return turns[i]
}
