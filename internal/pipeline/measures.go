package pipeline

import (
	"slices"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/tasks"
	"github.com/shopspring/decimal"
)

// measuresOf reads a report's plain measures from its usage, cost rows,
// tasks and workflows, leaving personal sessions out as tasks and workflows do.
func measuresOf(r *collected.Report) *collected.Measures {
	a := r.Activity
	m := &collected.Measures{TopTierSpend: topTierSpend(r)}
	var cached, input int64
	for _, u := range r.Usage {
		if a.IsPersonal(u.SessionID) {
			continue
		}
		if u.Tokens.CachedInputTokens != nil {
			cached += *u.Tokens.CachedInputTokens
		}
		if u.Tokens.InputTokens != nil {
			input += *u.Tokens.InputTokens
		}
	}
	m.CachedInput = collected.Share(cached, input)
	if a.Tasks != nil {
		peakTokens := []int64{}
		var edited, tested int64
		for _, t := range a.Tasks.Tasks {
			if t.Context.PeakTokens != nil {
				peakTokens = append(peakTokens, *t.Context.PeakTokens)
			}
			if t.Edits > 0 {
				edited++
				if t.TestRuns > 0 {
					tested++
				}
			}
		}
		m.PeakContextTokens = median(peakTokens)
		m.TestedTasks = collected.Share(tested, edited)
	}
	var byHand, runs int64
	if a.Workflows != nil {
		for _, w := range a.Workflows.Workflows {
			runs += int64(w.Runs)
			// Runs nobody was at the keyboard for weren't done by hand.
			if w.Kind == "prompt" {
				byHand += int64(w.Runs - w.UnattendedRuns)
			}
		}
	}
	m.RecurringByHand = collected.Share(byHand, runs)
	return m
}

// topTierSpend is the premium cohort's share of priced spend, with no share
// while any usage is unpriced.
func topTierSpend(r *collected.Report) collected.Measure {
	var premium, total decimal.Decimal
	for sessionID, c := range tasks.SessionCosts(r) {
		if r.Activity.IsPersonal(sessionID) {
			continue
		}
		if c.Unpriced > 0 {
			return collected.Measure{}
		}
		premium, total = premium.Add(c.TopTierHighUSD), total.Add(c.HighUSD)
	}
	return collected.Measure{Percent: collected.PercentOf(premium, total)}
}

func median[T int | int64](values []T) collected.Median {
	out := collected.Median{Count: len(values)}
	if len(values) == 0 {
		return out
	}
	s := slices.Sorted(slices.Values(values))
	n := len(s)
	v := float64(s[n/2])
	if n%2 == 0 {
		v = float64(s[n/2-1]+s[n/2]) / 2
	}
	out.Value = &v
	return out
}
