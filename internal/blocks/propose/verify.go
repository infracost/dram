package propose

import (
	"fmt"
	"slices"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/shopspring/decimal"
)

// The smallest savings worth a figure. What a record needs to be shown
// comes from the pattern, as Config.
const (
	// Each figure under its own minimum is shown as -.
	minMinutes = 5
	minUSD     = 1
)

// verify checks this pattern's candidates for the digest's account against
// it, figuring their savings. Citations outside the window are dropped.
func (c *Candidates) verify(d *history.Digest, setup agentSetup, cfg Config) {
	for _, x := range c.Items {
		if x.Item.AccountKey != d.Account.Key || !cfg.owns(x.Item) {
			continue
		}
		x.Citations = slices.DeleteFunc(x.Citations, func(ref string) bool {
			_, ok := d.Ref(ref)
			return !ok
		})
		verify(x, d, setup, cfg)
	}
}

// cited is what a candidate's citations name in the digest.
type cited struct {
	turns []*history.Turn
	runs  []*history.JobRun
	jobs  []*history.Job
	// commands are cited sessions that only ran a built-in command.
	commands []*history.CommandGroup
	// refs are the occurrences cited: prompts' evidence IDs, job runs'
	// session IDs and command sessions' refs.
	refs     map[string]bool
	sessions map[string]bool
	spend    decimal.Decimal
	priced   bool
}

func cite(x *Candidate, d *history.Digest) cited {
	c := cited{refs: map[string]bool{}, sessions: map[string]bool{}, priced: true}
	seen := map[string]bool{}
	for _, ref := range x.Citations {
		if t, ok := d.Turn(ref); ok && !seen[t.Label] {
			seen[t.Label] = true
			c.turns = append(c.turns, t)
			c.sessions[t.Session.SessionID] = true
			c.refs[t.Parsed.Prompt.ID] = true
			c.spend, c.priced = c.spend.Add(t.Parsed.SpendHighUSD), c.priced && t.Parsed.Priced
		} else if j, ok := d.Job(ref); ok && !seen[j.Key] {
			seen[j.Key] = true
			c.jobs = append(c.jobs, j)
			for _, r := range j.Runs {
				c.runs = append(c.runs, r)
				c.refs[r.SessionID] = true
				c.sessions[r.SessionID] = true
				c.spend, c.priced = c.spend.Add(r.Spend), c.priced && r.Priced
			}
		} else if g, ok := d.Command(ref); ok && !seen[g.Key()] {
			seen[g.Key()] = true
			c.commands = append(c.commands, g)
			for _, o := range g.Occurrences(d.Since) {
				c.refs[o.Ref] = true
				c.sessions[o.SessionID] = true
			}
		}
	}
	return c
}

// verify rebuilds x's item from its proposal. It passes on enough cited
// occurrences and sessions, a skill that is set up, and a matching signal.
func verify(x *Candidate, d *history.Digest, setup agentSetup, cfg Config) {
	p := x.Proposal
	signal, signalErr := normalized(p.Signal, cfg.Thresholds)
	x.Verified, x.Rejection = false, ""
	x.Item = store.Recommendation{
		PackID: cfg.PackID, PackVersion: cfg.PackVersion,
		PatternID: cfg.PatternID, PatternVersion: cfg.PatternVersion,
		ItemID: x.Item.ItemID, AccountKey: x.Item.AccountKey,
		Name: p.Title, Status: store.Opportunity,
		Kind: p.Kind, Existing: p.Existing, Effect: p.Effect, Signal: &signal,
		Text: map[store.Slot]string{store.SlotReport: p.Problem, store.SlotNextStep: p.Change},
	}
	i := &x.Item
	for _, s := range []string{p.Title, p.Problem, p.Change, p.Unit} {
		if m := pack.GradeWord(s); m != "" {
			x.Rejection = fmt.Sprintf("it grades the person with %q", m)
			return
		}
	}
	c := cite(x, d)
	occurrences := len(c.refs)
	if occurrences < cfg.MinOccurrences || len(c.sessions) < cfg.MinSessions {
		x.Rejection = fmt.Sprintf("its evidence in the window is %s in %s; it needs %d in %d", text.Plural(occurrences, "occurrence"), text.Plural(len(c.sessions), "session"), cfg.MinOccurrences, cfg.MinSessions)
		return
	}
	if i.Existing != "" && !setup.has(i.Existing) {
		if i.Kind == kindSkillChange {
			x.Rejection = fmt.Sprintf("it changes %s, which is not set up", i.Existing)
			return
		}
		i.Existing = ""
	}
	i.Text[store.SlotFixPrompt] = store.WrapFix(fixPrompt(i), i.Existing)
	i.Checks = cases(c, d)
	if i.Kind == kindSkillChange && i.Existing == "" {
		x.Rejection = "it changes a skill without naming one"
		return
	}
	if signalErr != nil {
		x.Rejection = signalErr.Error()
		return
	}
	count, matched := occurrences, []history.Occurrence{}
	if signal.Type != SignalNone {
		matched = occurrencesOf(d, signal, cfg.Thresholds)
		if len(matched) < cfg.MinOccurrences {
			x.Rejection = fmt.Sprintf("its signal matched %s in the window; it needs %d", text.Plural(len(matched), "time"), cfg.MinOccurrences)
			return
		}
		// The signal must count the problem the citations show, not other
		// work it happens to match.
		if n := len(slices.DeleteFunc(slices.Clone(matched), func(o history.Occurrence) bool { return !c.refs[o.Ref] })); n < cfg.MinOccurrences {
			x.Rejection = fmt.Sprintf("its signal matched %d of the cited prompts or runs; it needs %d", n, cfg.MinOccurrences)
			return
		}
		count = len(matched)
		i.Rate = &store.Rate{Occurrences: len(matched), Sessions: sessionsFor(d, signal, d.Since.Add(-time.Nanosecond)), Since: d.Since}
	}
	i.Evidence = &store.Evidence{Count: occurrences, Sessions: len(c.sessions)}
	if p.Unit != "" {
		i.Text[store.SlotSummary] = fmt.Sprintf("%s %s", text.Grouped(count), p.Unit)
	}
	if c.priced {
		i.Evidence.SpendUSD = &c.spend
	}
	savings := figure(x, d, signal, matched, c)
	i.Savings = &savings
	if p.Forks != "" {
		if s, ok := forkSaving(d, p.Forks); ok {
			*i.Savings = plus(*i.Savings, s)
		}
	}
	showSavings(i)
	x.Verified = true
}

// subagentTools start a subagent: Claude Code's and Codex's.
var subagentTools = []string{"Agent", "Task", "spawn_agent"}

// doesWork reports whether the turn's answer did work a setup change would
// move rather than remove: files, a skill, a page or a subagent.
func doesWork(t *history.Turn) bool {
	return t.Changes || len(t.Invocations) > 0 || slices.ContainsFunc(subagentTools, func(name string) bool { return t.Tools[name] > 0 })
}

// maxReply caps the time counted for the person reading an answer and
// writing the next prompt, so a break is not counted as waiting.
const maxReply = 2 * time.Minute

// replyTime is how long the person took between the answer before this prompt
// and the prompt, capped at maxReply: zero for a session's first prompt.
func replyTime(t *history.Turn) time.Duration {
	i := slices.Index(t.Session.Turns, t)
	if i <= 0 {
		return 0
	}
	return min(max(t.Parsed.At.Sub(t.Session.Turns[i-1].Parsed.Ended), 0), maxReply)
}
