package propose

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/shopspring/decimal"
)

// month is what savings figures are scaled to.
const month = 30 * 24 * time.Hour

// figure computes an item's savings by its effect, or says in its basis
// why there is no figure.
func figure(x *Candidate, d *history.Digest, signal Signal, matched []history.Occurrence, c cited) Savings {
	switch x.Item.Effect {
	case effectRemovesTurns, effectReducesWork:
		return figureTurns(d, x, signal, matched, c)
	case effectReprices:
		return reprice(d, signal, matched, x.Proposal.FromModel, x.Proposal.ToModel)
	case effectShrinksContext:
		return shrink(d, signal, matched)
	case effectAvoidsRebuilds:
		return avoidRebuilds(d, signal, matched)
	}
	return Savings{}
}

// avoidRebuilds is what the matched cache rebuilds cost above reading the
// cache.
func avoidRebuilds(d *history.Digest, signal Signal, matched []history.Occurrence) Savings {
	if signal.Type != signalCacheRebuild {
		return Savings{Basis: "No saving: avoiding rebuilds needs a cache-rebuild signal."}
	}
	saving, n, resent := decimal.Zero, 0, int64(0)
	for _, o := range matched {
		if t, ok := d.Turn(o.Ref); ok {
			for _, rb := range t.Rebuilds(signal.Value) {
				if rb.ExtraUSD != nil {
					saving, n, resent = saving.Add(*rb.ExtraUSD), n+1, resent+rb.Tokens
				}
			}
		}
	}
	if n == 0 {
		return Savings{Basis: "No saving: the matched cache rebuilds have no price."}
	}
	bound := map[string]string{
		collected.RebuildIdle:        " An upper bound: a fresh session or compaction still sends a smaller context once.",
		collected.RebuildModelSwitch: " An upper bound: work moved to a subagent still sends that subagent's own context.",
		"":                           " An upper bound: a fresh session or compaction still sends a smaller context once, and work moved to a subagent still sends its own.",
	}[signal.Value]
	out := monthly(d, saving, func(s history.Speed) float64 { return (s.Uncached - s.Cached) * float64(resent) }, fmt.Sprintf("What %s %s cost above reading the cache", text.Plural(n, "priced cache rebuild"), windowText(d)))
	out.Basis += bound
	return out
}

// figureTurns figures removes-turns and reduces-work from the cited prompts
// and job runs. A redo signal counts every prompt it matched instead of the
// cited ones.
func figureTurns(d *history.Digest, x *Candidate, signal Signal, matched []history.Occurrence, c cited) Savings {
	removes := x.Item.Effect == effectRemovesTurns
	redo := removes && signal.Type == signalRedo
	if redo {
		c.turns = c.turns[:0:0]
		for _, o := range matched {
			if t, ok := d.Turn(o.Ref); ok {
				c.turns = append(c.turns, t)
			}
		}
	}
	if len(c.turns)+len(c.runs) == 0 {
		return Savings{Basis: "The cited sessions made no model calls and had no prompts, so there is nothing to figure."}
	}
	one, share := decimal.NewFromInt(1), decimal.NewFromInt(int64(x.Proposal.Share)).Div(decimal.NewFromInt(100))
	if share.IsZero() && !removes {
		return Savings{Basis: "No saving: the proposal estimates the change removes none of the cited work."}
	}
	seconds, spend, unpriced := decimal.Zero, decimal.Zero, 0
	add := func(c turnCost, part decimal.Decimal) {
		seconds = seconds.Add(decimal.NewFromInt(int64(c.wait / time.Second)).Mul(part))
		spend, unpriced = spend.Add(c.spend.Mul(part)), unpriced+c.unpriced
	}
	whole, extra, shared := 0, 0, 0
	for _, t := range c.turns {
		all := costOfTurn(d, t, false)
		switch {
		case redo || removes && !doesWork(t):
			all.wait += replyTime(t)
			add(all, one)
			whole++
		case removes:
			if first := costOfTurn(d, t, true); first.spend.GreaterThanOrEqual(all.spend.Mul(share)) {
				add(first, one)
				extra++
			} else {
				add(all, share)
				shared++
			}
		default:
			add(all, share)
			shared++
		}
	}
	runShare := share
	if removes {
		runShare = one
	}
	for _, r := range c.runs {
		add(turnCost{spend: r.Spend, unpriced: boolCount(!r.Priced)}, runShare)
	}
	pct := fmt.Sprintf("%d%%", x.Proposal.Share)
	parts, replying := []string{}, "and your time replying before each (at most "+text.Plural(int(maxReply.Minutes()), "minute")+")"
	switch {
	case redo:
		parts = append(parts, fmt.Sprintf("all the wait and spend of %s whose answer redid %s from a recent prompt, %s", text.Plural(whole, "prompt"), signal.Value, replying))
	case whole > 0:
		parts = append(parts, fmt.Sprintf("all the wait and spend of %s whose answer did no work, %s", text.Plural(whole, "cited prompt"), replying))
	}
	if extra > 0 {
		parts = append(parts, "the first model call of "+text.Plural(extra, "cited prompt")+" whose work would move rather than stop: the turn the change saves")
	}
	if shared > 0 {
		parts = append(parts, pct+" of the wait and spend of "+text.Plural(shared, "cited prompt"))
	}
	if n := len(c.runs); n > 0 {
		parts = append(parts, map[bool]string{true: "all", false: pct}[removes]+" of the spend of "+text.Plural(n, "job run"))
	}
	scale := monthScale(d)
	basis := fmt.Sprintf("Counted %s, %s, scaled to a month.", strings.Join(parts, "; "), windowText(d))
	if shared > 0 || len(c.runs) > 0 && !removes {
		basis += " " + pct + " is the proposal's estimate of how much of that work the change removes."
	}
	basis += " An upper bound: the change may not remove every one."
	minutes := int(seconds.Mul(scale).Div(decimal.NewFromInt(60)).Round(0).IntPart())
	var usd *decimal.Decimal
	if unpriced == 0 {
		v := spend.Mul(scale)
		usd = &v
	} else {
		basis += fmt.Sprintf(" No spend is shown: %s had no price.", text.Plural(unpriced, "call"))
	}
	return Savings{MinutesPerMonth: &minutes, USDPerMonth: usd, Basis: basis}
}

// turnCost is what a prompt cost: how long it was waited for, its own
// calls' spend, and how many of them had no price.
type turnCost struct {
	wait     time.Duration
	spend    decimal.Decimal
	unpriced int
}

// turnCost is a prompt's cost, or with first only its first model call's:
// the turn itself, before any work.
func costOfTurn(d *history.Digest, t *history.Turn, first bool) turnCost {
	calls, out := t.Parsed.Usage, turnCost{wait: t.Parsed.Wait()}
	if first {
		if len(calls) == 0 {
			return turnCost{}
		}
		calls = calls[:1]
		out.wait = min(max(calls[0].Timestamp.Sub(t.Parsed.At), 0), out.wait)
	}
	for _, u := range calls {
		usd, ok := d.Priced(u)
		out.spend, out.unpriced = out.spend.Add(usd), out.unpriced+boolCount(!ok)
	}
	return out
}

// plus is s with another saving added, such as running a skill in a forked
// subagent on top of what the item's effect counts.
func plus(s, o Savings) Savings {
	if o.MinutesPerMonth != nil {
		m := *o.MinutesPerMonth
		if s.MinutesPerMonth != nil {
			m += *s.MinutesPerMonth
		}
		s.MinutesPerMonth = &m
	}
	if o.USDPerMonth != nil {
		v := *o.USDPerMonth
		if s.USDPerMonth != nil {
			v = v.Add(*s.USDPerMonth)
		}
		s.USDPerMonth = &v
	}
	s.Basis = strings.TrimSpace(s.Basis + " Also: " + o.Basis)
	return s
}

// showSavings drops each figure under its minimum, rounds dollars to the
// cent, and says in the basis when nothing is left.
func showSavings(i *store.Recommendation) {
	figured := i.Savings.MinutesPerMonth != nil || i.Savings.USDPerMonth != nil
	if m := i.Savings.MinutesPerMonth; m != nil && *m < minMinutes {
		i.Savings.MinutesPerMonth = nil
	}
	if v := i.Savings.USDPerMonth; v != nil {
		if v.LessThan(decimal.NewFromInt(minUSD)) {
			i.Savings.USDPerMonth = nil
		} else {
			r := v.Round(2)
			i.Savings.USDPerMonth = &r
		}
	}
	if figured && i.Savings.MinutesPerMonth == nil && i.Savings.USDPerMonth == nil {
		i.Savings.Basis += " Too small to show a figure."
	}
}

// monthly scales a saving over the window to a month, with basis saying
// what it counts. With seconds, it adds the wait those seconds take at the
// speed the person's own calls show, when they show one.
func monthly(d *history.Digest, usd decimal.Decimal, seconds func(history.Speed) float64, basis string) Savings {
	scale := monthScale(d)
	v := usd.Mul(scale)
	out := Savings{USDPerMonth: &v, Basis: basis + ", scaled to a month."}
	if seconds == nil || d.Fit.Calls == 0 {
		return out
	}
	secs := seconds(d.Fit)
	if secs <= 0 {
		return out
	}
	m := int(decimal.NewFromFloat(secs).Mul(scale).Div(decimal.NewFromInt(60)).Round(0).IntPart())
	out.MinutesPerMonth = &m
	out.Basis += fmt.Sprintf(" The time is the wait those tokens add at the speed your own %s show (%.1fs per 100k tokens sent uncached, %.1fs per 100k read from the cache).", text.Plural(d.Fit.Calls, "timed call"), d.Fit.Uncached*100_000, d.Fit.Cached*100_000)
	return out
}

// windowText names the digest's window in a basis.
func windowText(d *history.Digest) string {
	return "between " + text.Bound(d.Since) + " and " + text.Bound(d.Until)
}

// monthScale turns the digest window's figures into a month's.
func monthScale(d *history.Digest) decimal.Decimal {
	span := d.Until.Sub(d.Since)
	if span <= 0 {
		return decimal.NewFromInt(1)
	}
	return decimal.NewFromInt(int64(month/time.Second)).DivRound(decimal.NewFromInt(int64(span/time.Second)), collected.QuotientPlaces)
}

// occurrenceCalls are the calls of a prompt's own answer or a job run's own
// session, without their subagents': a subagent keeps its own model.
func occurrenceCalls(d *history.Digest, o history.Occurrence) []*collected.Usage {
	if t, ok := d.Turn(o.Ref); ok {
		return t.Parsed.Usage
	}
	if r, ok := d.Run(o.Ref); ok {
		return slices.DeleteFunc(slices.Clone(r.Usage), func(u *collected.Usage) bool { return u.SessionID != r.SessionID })
	}
	return nil
}

// reprice is what the calls on from in the matched occurrences would have
// cost less at to's rates. Every such call must be priced at both. A model
// signal names from when the proposal doesn't.
func reprice(d *history.Digest, signal Signal, matched []history.Occurrence, from, to string) Savings {
	if signal.Type == SignalNone {
		return Savings{Basis: "No saving: a model change needs a signal that matches the work it moves."}
	}
	if from == "" && signal.Type == signalModel {
		from = signal.Value
	}
	if from == "" || to == "" {
		return Savings{Basis: "No saving: a model change needs the model it moves from and to."}
	}
	cat := catalog.Active()
	source, ok := cat.Lookup(from)
	if !ok {
		return Savings{Basis: fmt.Sprintf("No saving: %s is not in the price catalog.", from)}
	}
	target, ok := cat.Lookup(to)
	if !ok {
		return Savings{Basis: fmt.Sprintf("No saving: %s is not in the price catalog.", to)}
	}
	// Both sides at today's catalog, so the difference is the models'.
	price := func(u *collected.Usage, m catalog.Model) (decimal.Decimal, string) {
		row := catalog.EstimateRecord(*u, catalog.Rate(m, cat.Source))
		if row.Status != collected.CostEstimated || row.HighUSD == nil {
			return decimal.Zero, fmt.Sprintf("No saving: a call on %s can't be priced at %s's rates: %s.", from, m.ID, row.Reason)
		}
		return *row.HighUSD, ""
	}
	saving, calls := decimal.Zero, 0
	for _, o := range matched {
		for _, u := range occurrenceCalls(d, o) {
			if u.Model != from {
				continue
			}
			was, why := price(u, source)
			if why != "" {
				return Savings{Basis: why}
			}
			now, why := price(u, target)
			if why != "" {
				return Savings{Basis: why}
			}
			saving, calls = saving.Add(was.Sub(now)), calls+1
		}
	}
	if calls == 0 || !saving.IsPositive() {
		return Savings{Basis: fmt.Sprintf("No saving: the matched work has no calls on %s that %s would make cheaper.", from, to)}
	}
	matchedText := text.Grouped(len(matched)) + " prompts or runs"
	if len(matched) == 1 {
		matchedText = "1 prompt or run"
	}
	out := monthly(d, saving, nil, fmt.Sprintf("%s on %s in the %s the signal matched %s, repriced at %s's rates", text.Plural(calls, "call"), from, matchedText, windowText(d), to))
	out.Basis += " A prompt's subagents keep their own model."
	return out
}

// shrink is what the input above the context signal's token count cost in
// the matched prompts' calls, at each call's cache-read price: the oldest
// context, which a compaction or a fresh session would not send.
func shrink(d *history.Digest, s Signal, matched []history.Occurrence) Savings {
	if s.Type != signalContext {
		return Savings{Basis: "No saving: a smaller context needs a context signal, which counts the requests above a token count."}
	}
	limit := signalCount(s)
	saving, calls, above := decimal.Zero, 0, int64(0)
	for _, o := range matched {
		for _, u := range occurrenceCalls(d, o) {
			n := u.Tokens.InputTokens
			if n == nil || *n <= limit {
				continue
			}
			read, ok := readPrice(d, u.Model, *n)
			if !ok {
				return Savings{Basis: fmt.Sprintf("No saving: %s has no cache-read price.", u.Model)}
			}
			saving = saving.Add(read.Mul(decimal.NewFromInt(*n - limit)).Shift(-6))
			calls, above = calls+1, above+*n-limit
		}
	}
	if calls == 0 {
		return Savings{Basis: fmt.Sprintf("No saving: no call sent more than %s tokens.", s.Value)}
	}
	out := monthly(d, saving, func(sp history.Speed) float64 { return sp.Cached * float64(above) }, fmt.Sprintf("The input above %s tokens in %s %s, at each call's cache-read price", s.Value, text.Plural(calls, "call"), windowText(d)))
	out.Basis += " An upper bound: compacting costs a call of its own, and some of that context was needed."
	return out
}

// readPrice is a model's cache-read price per million tokens for a call of
// this input size.
func readPrice(d *history.Digest, model string, input int64) (decimal.Decimal, bool) {
	rate := d.Rates[model]
	if rate == nil || rate.InputTiersUnknown {
		return decimal.Zero, false
	}
	prices := rate.USDPerMillion
	for _, tier := range rate.InputTiers {
		if input > tier.AboveInputTokens {
			prices = tier.USDPerMillion
		}
	}
	if prices.CacheRead == nil {
		return decimal.Zero, false
	}
	return *prices.CacheRead, true
}

// defaultForkContext is the context a forked subagent starts with when the
// window has no subagent to measure it from.
const defaultForkContext = 30_000

// forkContext is the context a fresh subagent starts with: the median input
// of the first call of each subagent in the window, and whether it was
// measured.
func forkContext(d *history.Digest) (int64, bool) {
	firsts := []int64{}
	for _, s := range d.Sessions {
		for _, t := range s.Turns {
			seen := map[string]bool{}
			for _, u := range t.Parsed.Sub {
				if !seen[u.SessionID] && u.Tokens.InputTokens != nil {
					seen[u.SessionID] = true
					firsts = append(firsts, *u.Tokens.InputTokens)
				}
			}
		}
	}
	if len(firsts) == 0 {
		return defaultForkContext, false
	}
	slices.Sort(firsts)
	return firsts[len(firsts)/2], true
}

// forkSaving is what running a skill in a forked subagent saves: each of its
// calls in the window no longer reads the session's context from the cache,
// only what a fresh subagent starts with. The session's context is the
// turn's first call's input.
func forkSaving(d *history.Digest, skill string) (Savings, bool) {
	skill = strings.TrimPrefix(skill, "/")
	base, measured := forkContext(d)
	spend, tokens, calls, runs := decimal.Zero, int64(0), 0, 0
	for _, s := range d.Sessions {
		for _, t := range s.Turns {
			if !slices.ContainsFunc(t.Skills(), func(inv string) bool { return sameSkill(inv, skill) }) || len(t.Parsed.Usage) == 0 || t.Parsed.Usage[0].Tokens.InputTokens == nil {
				continue
			}
			inherited := *t.Parsed.Usage[0].Tokens.InputTokens - base
			if inherited <= 0 {
				continue
			}
			runs++
			for _, u := range t.Parsed.Usage {
				read, ok := readPrice(d, u.Model, deref(u.Tokens.InputTokens))
				if !ok {
					return Savings{}, false
				}
				spend, tokens, calls = spend.Add(read.Mul(decimal.NewFromInt(inherited)).Shift(-6)), tokens+inherited, calls+1
			}
		}
	}
	if calls == 0 {
		return Savings{}, false
	}
	start := fmt.Sprintf("%s tokens, the median first call of your subagents", text.Grouped(base))
	if !measured {
		start = fmt.Sprintf("%s tokens, as no subagent in the window shows it", text.Grouped(base))
	}
	return monthly(d, spend, func(s history.Speed) float64 { return s.Cached * float64(tokens) }, fmt.Sprintf("Forking /%s: its %s in %s %s would read a fresh subagent's context (%s) instead of your session's, at each call's cache-read price", skill, text.Plural(calls, "call"), text.Plural(runs, "run"), windowText(d), start)), true
}

// boolCount is 1 when b, else 0.
func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}

// deref is n's value, or 0 when it is nil.
func deref(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}
