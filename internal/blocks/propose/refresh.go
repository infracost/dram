package propose

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/status"
	"github.com/shopspring/decimal"
)

// RefreshOptions say how a refresh proposes. AgentFor returns the account
// and model for a history's source and root; Progress hears each account.
type RefreshOptions struct {
	Proposer *Proposer
	// Configs are the patterns one call per account judges: the built-in
	// patterns together, or up to 8 of one added pack's patterns.
	Configs  []Config
	AgentFor func(source, root string) (agent.Config, string)
	Progress func(label string)
	Now      time.Time
	// Paced holds the calls to the 7-day pace, as an automatic refresh is.
	Paced bool
	// Measured is told the count of each applied fix's signal after
	// confirming.
	Measured func(Measurement)
}

// Refresh proposes for every account with history in the window, verifies
// and confirms, and saves both files. The caller holds the run lock.
func Refresh(ctx context.Context, dir string, r *collected.Report, o RefreshOptions) (*Candidates, error) {
	g, err := newGroup(o.Configs)
	if err != nil {
		return nil, err
	}
	c, err := LoadCandidates(dir)
	if err != nil {
		return nil, err
	}
	s, err := status.Load(dir)
	if err != nil {
		return nil, err
	}
	read := map[string]bool{}
	all := targets(r, g, o)
	// Every call is planned and allotted before any is sent, so the budget
	// is split once. The calls then run at once, taking turns on the
	// candidates and the ledger. A ledger that cannot be written fails the
	// refresh; proposals are kept.
	plans := o.Proposer.planAll(c, s, all, g, o)
	o.Proposer.allot(plans, o.Paced, o.Now)
	errs := make([]error, len(plans))
	var wg sync.WaitGroup
	for i, pl := range plans {
		wg.Go(func() { errs[i] = o.Proposer.send(ctx, c, s, pl) })
	}
	wg.Wait()
	proposeErr := errors.Join(errs...)
	for _, t := range all {
		for _, cfg := range g {
			c.verify(t.window(cfg), t.setup, cfg)
		}
		read[t.digest.Account.Key] = true
	}
	// Only these patterns' records are swept: the file holds every model
	// pattern's candidates and calls.
	maps.DeleteFunc(c.Items, func(_ string, x *Candidate) bool {
		return g.owns(x.Item) && !read[x.Item.AccountKey]
	})
	maps.DeleteFunc(c.Calls, func(key string, _ Call) bool {
		// The shared call's records, and the records its patterns kept of
		// their own calls before they shared one. An old record goes once the
		// shared one holds its complete_at, or its account is gone.
		if !g.merged() {
			if account, ours := strings.CutPrefix(key, g.callKey("")); ours {
				return !read[account]
			}
		} else if !strings.Contains(key, "\x00") {
			return !read[key]
		}
		account := key[strings.LastIndex(key, "\x00")+1:]
		_, shared := c.Calls[g.callKey(account)]
		return slices.ContainsFunc(g, func(cfg Config) bool { return strings.HasPrefix(key, cfg.callKey("")) }) && (shared || !read[account])
	})
	now := o.Now.UTC()
	c.RefreshedAt = &now
	if err := SaveCandidates(dir, c); err != nil {
		return nil, err
	}
	if proposeErr != nil {
		return c, proposeErr
	}
	var measured []Measurement
	err = status.Update(dir, func(s status.Statuses) error {
		changed := false
		measured = measured[:0]
		for _, t := range all {
			for _, cfg := range g {
				changed = confirm(s, t.window(cfg), o.Now, cfg) || changed
				measured = append(measured, Measure(s, t.window(cfg), o.Now, cfg)...)
			}
		}
		if !changed {
			return status.ErrUnchanged
		}
		return nil
	})
	if err == nil && o.Measured != nil {
		for _, m := range measured {
			o.Measured(m)
		}
	}
	return c, err
}

// targets are the report's accounts as calls would read them: the widest
// window any pattern reads, and each narrower one for its own verify.
func targets(r *collected.Report, g group, o RefreshOptions) []proposeTarget {
	end, widest := r.Activity.Window.End, g.windowDays()
	x := history.IndexReport(r)
	accts := accounts(r)
	all := make([]proposeTarget, 0, len(accts))
	for _, a := range accts {
		if o.Progress != nil {
			o.Progress(a.account.Label)
		}
		d := history.NewDigest(x, a.account, end.AddDate(0, 0, -widest))
		windows := map[string]*history.Digest{}
		for _, cfg := range g {
			if cfg.WindowDays < widest {
				// A UTC day start, so the prompt line naming it changes once a day.
				windows[cfg.PatternID] = history.NewDigest(x, a.account, end.AddDate(0, 0, -cfg.WindowDays).UTC().Truncate(24*time.Hour))
			}
		}
		cfg, model := o.AgentFor(a.source, a.root)
		all = append(all, proposeTarget{agent: a.source, config: cfg, modelChoice: model, digest: d, windows: windows, setup: setupOf(a.root, d)})
	}
	return all
}

// planAll plans a call for each target with history whose input changed.
func (p *Proposer) planAll(c *Candidates, s status.Statuses, all []proposeTarget, g group, o RefreshOptions) []*planned {
	plans := []*planned{}
	for _, t := range all {
		if len(t.digest.Sessions)+len(t.digest.JobList) == 0 {
			continue
		}
		if pl, ok := p.plan(c, s, t, t.model(), o.Now, g, o.Paced); ok {
			plans = append(plans, pl)
		}
	}
	return plans
}

// AccountEstimate is what a refresh would read and spend for one account's
// call, worked out without calling a model or writing the ledger.
type AccountEstimate struct {
	Account string `json:"account"`
	// PatternIDs are the patterns the call judges.
	PatternIDs []string `json:"pattern_ids"`
	Model      string   `json:"model,omitempty"`
	// Unchanged is set when the history is what the last call read, so no
	// call would be made.
	Unchanged   bool `json:"unchanged,omitempty"`
	Sessions    int  `json:"sessions"`
	NewSessions int  `json:"new_sessions"`
	// SessionsRead is how many sessions the call would read: all of them
	// when the allotment covers a full read, fewer when it samples.
	SessionsRead  int             `json:"sessions_read"`
	FixedUSD      decimal.Decimal `json:"fixed_usd"`
	FullReadUSD   decimal.Decimal `json:"full_read_usd"`
	AllotmentUSD  decimal.Decimal `json:"allotment_usd"`
	PaceLeftUSD   decimal.Decimal `json:"pace_left_usd"`
	BudgetLeftUSD decimal.Decimal `json:"budget_left_usd"`
	// Skip is why no call would be made, when one wouldn't.
	Skip string `json:"skip,omitempty"`
}

// Estimate is what an automatic, paced refresh would read and spend for
// each account. It saves nothing, opens no agent and reserves nothing.
func Estimate(dir string, r *collected.Report, o RefreshOptions) ([]AccountEstimate, error) {
	c, err := LoadCandidates(dir)
	if err != nil {
		return nil, err
	}
	s, err := status.Load(dir)
	if err != nil {
		return nil, err
	}
	g, err := newGroup(o.Configs)
	if err != nil {
		return nil, err
	}
	out := []AccountEstimate{}
	plans := []*planned{}
	for _, t := range targets(r, g, o) {
		if len(t.digest.Sessions)+len(t.digest.JobList) == 0 {
			continue
		}
		pl, ok := o.Proposer.plan(c, s, t, t.model(), o.Now, g, true)
		if !ok {
			e := AccountEstimate{Account: t.digest.Account.Label, PatternIDs: g.ids(), Model: t.model(), Unchanged: true, Sessions: len(t.digest.Sessions)}
			switch last := c.Calls[g.callKey(t.digest.Account.Key)]; {
			case last.Status == CallFailed:
				e.Unchanged, e.Skip = false, "the last call on this input failed, and it is tried again a day later"
			case !last.allDone():
				e.Unchanged, e.Skip = false, "the last call couldn't read the list for "+strings.Join(last.failed(), ", ")+", and it is tried again a day later"
			}
			out = append(out, e)
			continue
		}
		plans = append(plans, pl)
	}
	paceLeft, budgetLeft := o.Proposer.allot(plans, true, o.Now)
	for _, pl := range plans {
		d := pl.t.digest
		e := AccountEstimate{
			Account: d.Account.Label, PatternIDs: g.ids(), Model: pl.model,
			Sessions: len(d.Sessions), NewSessions: len(d.NewSince(pl.call.CompleteAt)),
			FixedUSD: pl.fixed, FullReadUSD: pl.full, AllotmentUSD: pl.allot,
			PaceLeftUSD: paceLeft, BudgetLeftUSD: budgetLeft,
		}
		switch req, _, err := o.Proposer.sampled(pl); {
		case pl.refused != nil:
			e.Skip = pl.refused.Error()
		case !pl.priced:
			e.Skip = "the price catalog has no price for " + pl.model
		case err != nil:
			e.Skip = err.Error()
		default:
			e.SessionsRead = req.read.SessionsShown
		}
		out = append(out, e)
	}
	return out, nil
}

// historyAccount is an account, the agent whose history it is, and where.
type historyAccount struct {
	account      history.Account
	source, root string
}

// accounts are the accounts the report's sessions belong to, in key order.
func accounts(r *collected.Report) []historyAccount {
	byKey := map[string]historyAccount{}
	for _, sess := range r.Activity.Sessions {
		m := sess.Meta
		if m.Subagent {
			continue
		}
		a := history.AccountOf(m)
		if _, ok := byKey[a.Key]; !ok {
			byKey[a.Key] = historyAccount{account: a, source: m.Source, root: m.Root}
		}
	}
	out := make([]historyAccount, 0, len(byKey))
	for _, k := range slices.Sorted(maps.Keys(byKey)) {
		out = append(out, byKey[k])
	}
	return out
}
