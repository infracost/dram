package pipeline

import (
	"cmp"
	"encoding/json"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/shopspring/decimal"
)

func i64(n int64) *int64 { return &n }

func percentOf(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestMeasuresOf(t *testing.T) {
	usage := func(id, sessionID string, input, cached int64) collected.Usage {
		return collected.Usage{ID: id, SessionID: sessionID, Tokens: collected.Tokens{InputTokens: i64(input), CachedInputTokens: i64(cached)}}
	}
	row := func(id, model, usd, status string) collected.CostRow {
		high := decimal.RequireFromString(cmp.Or(usd, "0"))
		return collected.CostRow{UsageID: id, Model: model, LowUSD: &high, HighUSD: &high, Status: status}
	}
	r := &collected.Report{
		Usage: []collected.Usage{usage("u1", "claude", 800, 600), usage("u2", "codex", 200, 100), usage("u3", "mine", 1000, 0)},
		Activity: &collected.Activity{
			// Personal sessions are left out, priced or not.
			APICost:  &collected.APICost{Rows: []collected.CostRow{row("u1", "big", "3", collected.CostEstimated), row("u2", "small", "1", collected.CostEstimated), row("u3", "small", "", "unpriced")}},
			Catalog:  &collected.CatalogRecord{PremiumModels: []string{"big"}},
			Personal: &collected.Personal{Sessions: 1, SessionIDs: []string{"mine"}},
			Tasks: &collected.Tasks{Tasks: []collected.Task{
				{Edits: 3, TestRuns: 1, Context: collected.TaskContext{PeakTokens: i64(80_000)}},
				{Edits: 1, Context: collected.TaskContext{}},
				{Edits: 2, TestRuns: 2, Context: collected.TaskContext{PeakTokens: i64(120_000)}},
				{TestRuns: 4, Context: collected.TaskContext{}},
				{},
			}},
			// Prompt runs nobody was at the keyboard for weren't by hand, but a
			// one-prompt interactive run was.
			Workflows: &collected.Workflows{Workflows: []collected.Workflow{{Kind: "prompt", Runs: 3, UnattendedRuns: 1}, {Kind: "skill", Runs: 4}, {Kind: "command", Runs: 1}}},
		},
	}
	m := measuresOf(r)
	for name, tc := range map[string]struct {
		got       collected.Measure
		percent   any
		count, of int64
	}{
		"top_tier_spend":    {m.TopTierSpend, 75.0, 0, 0},
		"cached_input":      {m.CachedInput, 70.0, 700, 1000},
		"tested_tasks":      {m.TestedTasks, 100 * 2 / 3.0, 2, 3},
		"recurring_by_hand": {m.RecurringByHand, 25.0, 2, 8},
	} {
		if percentOf(tc.got.Percent) != tc.percent || tc.got.Count != tc.count || tc.got.Of != tc.of {
			t.Errorf("%s = %v %d/%d; want %v %d/%d", name, percentOf(tc.got.Percent), tc.got.Count, tc.got.Of, tc.percent, tc.count, tc.of)
		}
	}
	if percentOf(m.PeakContextTokens.Value) != 100_000.0 || m.PeakContextTokens.Count != 2 {
		t.Errorf("peak context tokens %+v", m.PeakContextTokens)
	}
}

func TestMeasuresOfAnEmptyActivityHaveNoValues(t *testing.T) {
	m := measuresOf(&collected.Report{Activity: &collected.Activity{APICost: &collected.APICost{}, Tasks: &collected.Tasks{Tasks: []collected.Task{{}}}}})
	b, _ := json.Marshal(m)
	if want := `{"cached_input":{"percent":null},"peak_context_tokens":{"count":0,"value":null},"recurring_by_hand":{"percent":null},"tested_tasks":{"percent":null},"top_tier_spend":{"percent":null}}`; string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

func TestMeasuresOfMedianPeakOfAnOddCount(t *testing.T) {
	m := measuresOf(&collected.Report{Activity: &collected.Activity{Tasks: &collected.Tasks{Tasks: []collected.Task{{Context: collected.TaskContext{PeakTokens: i64(10)}}, {Context: collected.TaskContext{PeakTokens: i64(30)}}, {Context: collected.TaskContext{PeakTokens: i64(90)}}}}}})
	if percentOf(m.PeakContextTokens.Value) != 30.0 {
		t.Fatalf("median %v", percentOf(m.PeakContextTokens.Value))
	}
}
