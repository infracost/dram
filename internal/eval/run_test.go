package eval

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func report(t *testing.T) *Report {
	t.Helper()
	r, err := Dir("testdata/fixture")
	require.NoError(t, err)
	return r
}

func outcome(t *testing.T, r *Report, pattern, id string) Result {
	t.Helper()
	for _, one := range r.Results {
		if one.Pattern == pattern && one.CaseID == id {
			return one
		}
	}
	t.Fatalf("no case %s/%s in %v", pattern, id, r.Results)
	return Result{}
}

func TestEveryDeclaredCaseIsReported(t *testing.T) {
	r := report(t)
	assert.Len(t, r.Results, 5)
	assert.Equal(t, []string{"fixture/branch-before-edit", "fixture/tag-everything"}, r.Patterns())
}

func TestACaseThatMatchesItsExpectPasses(t *testing.T) {
	r := report(t)
	for _, id := range []string{"pos-1", "neg-1", "neg-2"} {
		one := outcome(t, r, "fixture/branch-before-edit", id)
		assert.Equal(t, Pass, one.Outcome, "%s: expected %s, got %s", id, one.Expected, one.Got)
	}
	assert.Equal(t, 3, r.Passed())
	assert.Empty(t, r.Failed())
}

func TestTheGotStageIsRecordedOnEveryJudgedCase(t *testing.T) {
	r := report(t)
	assert.Equal(t, "seen", outcome(t, r, "fixture/branch-before-edit", "pos-1").Got)
	assert.Equal(t, "opportunity", outcome(t, r, "fixture/branch-before-edit", "neg-1").Got)
	assert.Equal(t, "none", outcome(t, r, "fixture/branch-before-edit", "neg-2").Got)
}

func TestAPatternGatedOnAnUnrunBlockIsUnevaluable(t *testing.T) {
	r := report(t)
	for _, id := range []string{"pos-1", "pos-2"} {
		one := outcome(t, r, "fixture/tag-everything", id)
		assert.Equal(t, Unevaluable, one.Outcome)
		assert.Contains(t, one.Reason, "repo_file_matches")
		assert.Empty(t, one.Got, "an unevaluable case was not judged, so it reached no stage")
	}
	assert.Len(t, r.Unjudged(), 2)
	assert.False(t, r.Evaluable("fixture/tag-everything"))
	assert.True(t, r.Evaluable("fixture/branch-before-edit"))
}

func TestACaseCarriesItsOwnWhyLine(t *testing.T) {
	one := outcome(t, report(t), "fixture/branch-before-edit", "neg-1")
	assert.Equal(t, "the commit landed on whatever was checked out", one.Why)
	assert.Equal(t, "opportunity", one.Expected)
}

func TestAPatternHeldToNothingMakesTheReportRed(t *testing.T) {
	r := report(t)
	assert.Equal(t, []string{"fixture/tag-everything"}, r.Unheld())
	assert.Equal(t, Red, r.Verdict(), "one pattern ran none of its cases")
}

// A pack that reuses a built-in pattern passes validate, so eval loads it the
// same way and judges its case through the reused detection.
func TestDirEvaluatesAPackThatReusesABuiltInPattern(t *testing.T) {
	r, err := Dir("testdata/reuser-iac")
	require.NoError(t, err)
	require.Len(t, r.Results, 2, "only the directory's own cases are judged")
	guard := outcome(t, r, "example/guard", "neg-1")
	assert.Equal(t, Pass, guard.Outcome, guard.Reason)
	// The reused pattern's gate is one this build does not run, so its case is
	// not judged, and an expected none must not pass.
	tagged := outcome(t, r, "example/tagged", "neg-1")
	assert.Equal(t, Unevaluable, tagged.Outcome)
	assert.Contains(t, tagged.Reason, "repo_file_matches")
}
