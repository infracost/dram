package collected

// MeasuresVersion changes whenever a measure's definition does, so weeks
// measured differently are not compared.
const MeasuresVersion = "2"

// Measure is a share as a percent, nil when there is nothing to divide by.
// A share of a count also gives the Count of Of it divides.
type Measure struct {
	Count   int64    `json:"count,omitzero"`
	Of      int64    `json:"of,omitzero"`
	Percent *float64 `json:"percent"`
}

// Median is the median over the Count items that have a value. Value is nil
// when none do.
type Median struct {
	Count int      `json:"count"`
	Value *float64 `json:"value"`
}

// Measures are plain facts about how a window's sessions went outside
// personal sessions, comparable from week to week.
type Measures struct {
	// CachedInput is cached input tokens of all input tokens, across sources.
	CachedInput Measure `json:"cached_input"`
	// PeakContextTokens is the median task peak context in tokens.
	PeakContextTokens Median `json:"peak_context_tokens"`
	// RecurringByHand is recurring workflow runs started by a typed prompt
	// someone was there for, of all recurring workflow runs.
	RecurringByHand Measure `json:"recurring_by_hand"`
	// TestedTasks is tasks with edits that also recorded a test run, of tasks
	// with edits.
	TestedTasks Measure `json:"tested_tasks"`
	// TopTierSpend is the catalog's premium cohort's share of priced spend.
	TopTierSpend Measure `json:"top_tier_spend"`
}

// Share is count of of as a measure.
func Share(count, of int64) Measure {
	m := Measure{Count: count, Of: of}
	if of > 0 {
		p := 100 * float64(count) / float64(of)
		m.Percent = &p
	}
	return m
}
