package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func numbers(r *Run) map[string]int {
	out := map[string]int{}
	for _, f := range r.Recommendations {
		out[f.Ref()] = f.Number
	}
	return out
}

func TestNumberOrdersAndNumbersOpportunities(t *testing.T) {
	r := &Run{
		Packs: []Pack{{ID: "b"}, {ID: "a"}},
		Recommendations: []Recommendation{
			{PackID: "a", PatternID: "a-met", Status: Met},
			{PackID: "a", PatternID: "a-opp", Status: Opportunity},
			{PackID: "gone", PatternID: "gone-opp", Status: Opportunity},
			{PackID: "b", PatternID: "b-met", Status: Met},
			{PackID: "b", PatternID: "b-opp", Status: Opportunity},
		},
	}
	Number(r)
	var order []string
	for _, f := range r.Recommendations {
		order = append(order, f.PatternID)
	}
	assert.Equal(t, []string{"b-opp", "b-met", "a-opp", "a-met", "gone-opp"}, order)
	assert.Equal(t, map[string]int{"b-opp": 1, "b-met": 0, "a-opp": 2, "a-met": 0, "gone-opp": 0}, numbers(r),
		"met records and a record from a pack not loaded get no number")
}

func TestNumberAfterARefreshHasNoGaps(t *testing.T) {
	r := &Run{
		Packs: []Pack{{ID: "p"}},
		Recommendations: []Recommendation{
			{PackID: "p", ItemID: "one", Status: Opportunity},
			{PackID: "p", ItemID: "two", Status: Opportunity},
			{PackID: "p", ItemID: "three", Status: Opportunity},
		},
	}
	Number(r)
	// A refresh drops one item and adds another, as Amend does.
	r.Recommendations = append(r.Recommendations[:1:1], r.Recommendations[2], Recommendation{PackID: "p", ItemID: "four", Status: Opportunity})
	Number(r)
	assert.Equal(t, map[string]int{"one": 1, "three": 2, "four": 3}, numbers(r))

	again := numbers(r)
	Number(r)
	assert.Equal(t, again, numbers(r), "numbering a numbered run changes nothing")
}

func TestSaveNumbersTheRun(t *testing.T) {
	state := t.TempDir()
	r := &Run{SchemaVersion: SchemaVersion, ID: "r1", Packs: []Pack{{ID: "p"}},
		Recommendations: []Recommendation{{PackID: "p", PatternID: "x", Status: Opportunity}}}
	require.NoError(t, Save(state, r))
	got, err := Load(state, "r1")
	require.NoError(t, err)
	assert.Equal(t, 1, got.Recommendations[0].Number)
}

func TestWrapFix(t *testing.T) {
	assert.Empty(t, WrapFix("", "CLAUDE.md"), "no fix prompt, nothing to wrap")
	assert.Equal(t, "Do it.\n\nThis edits CLAUDE.md. Read it first and keep everything else it says.\n\nShow me the exact change before you save it.",
		WrapFix("Do it.", "CLAUDE.md"))
	assert.Contains(t, WrapFix("Do it.", ""), "Read any file before you change it")
}
