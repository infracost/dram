package eval_test

import (
	"io/fs"
	gopath "path"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/eval"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/packs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTheBuiltInPacksAreEvaluated is the merge bar over the packs the
// binary ships: every declared case is named with an outcome, nothing is
// silently dropped, and no case gives the wrong answer.
func TestTheBuiltInPacksAreEvaluated(t *testing.T) {
	r, err := eval.Run(packs.FS(), packs.Roots)
	require.NoError(t, err)
	assert.Len(t, r.Results, 33, "every declared case is reported")
	assert.Empty(t, r.Failed(), "a built-in case gave the wrong answer")
	assert.Empty(t, r.Errors(), "a built-in case could not be run")
	for _, one := range r.Results {
		assert.NotEmpty(t, one.Outcome, "%s %s", one.Pattern, one.CaseID)
		assert.NotEmpty(t, one.Why, "%s %s has no why line", one.Pattern, one.CaseID)
	}
}

// TestOnlyTheImplementedBlocksHoldAPatternToAnything records what this
// build can hold a pack to. The other patterns gate on blocks it does not
// run, so their cases are unevaluable rather than passing on a gate that
// narrowed to nothing.
func TestOnlyTheImplementedBlocksHoldAPatternToAnything(t *testing.T) {
	r, err := eval.Run(packs.FS(), packs.Roots)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"infracost/dont-drift",
		"infracost/dont-widen-access",
		"infracost/price-before-apply",
		"infracost/right-size-it",
		"infracost/tag-what-it-creates",
	}, r.Unheld(), "every pattern gated on repo_file_matches, and only those")
	assert.Equal(t, 7, r.Passed(), "plan-before-apply's five cases and recommend's two")
	assert.Equal(t, eval.Red, r.Verdict(), "patterns gated on an unrun block are held to nothing")

	for _, one := range r.Unjudged() {
		assert.NotEqual(t, "infracost/plan-before-apply", one.Pattern, "every plan-before-apply case is judged, %s included", one.CaseID)
	}
}

// TestAContinuousCaseSaysWhatHeldIt is plan-before-apply's deny-rule case:
// the apply slipped through once, but a deny rule is in place now.
func TestAContinuousCaseSaysWhatHeldIt(t *testing.T) {
	r, err := eval.Run(packs.FS(), packs.Roots)
	require.NoError(t, err)
	for _, one := range r.Results {
		if one.Pattern == "infracost/plan-before-apply" && one.CaseID == "pos-2" {
			assert.Equal(t, eval.Pass, one.Outcome)
			assert.Equal(t, []string{"deny-auto-approve"}, one.HeldBy)
			assert.Equal(t, "2026-10-12", one.SetupReadAt.Format("2006-01-02"))
			return
		}
	}
	t.Fatal("no plan-before-apply pos-2")
}

// TestEveryCheckBlockTheBuiltInPacksNameRuns holds the block library to the
// packs: each check a pattern names runs in the slot it is named in, unless
// it is one this build has not reached yet.
func TestEveryCheckBlockTheBuiltInPacksNameRuns(t *testing.T) {
	pending := map[string]bool{
		"repo_file_matches": true,
		"price_lookup":      true,
		"ci_runs":           true, // runs as a mechanism; not yet as detection.code
	}
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)
	for _, p := range set.Packs() {
		for _, pat := range p.Patterns {
			for _, ref := range pat.Blocks() {
				var runs bool
				switch {
				case ref.Field == "applies_to":
					runs = checks.GateImplemented(ref.Name)
				case strings.HasPrefix(ref.Field, "detection.code["):
					runs = checks.Implemented(ref.Name)
				case strings.HasPrefix(ref.Field, "continuous.mechanisms["):
					runs = checks.MechanismImplemented(ref.Name)
				default:
					continue
				}
				assert.True(t, runs || pending[ref.Name], "%s %s names %s, which does not run there", pat.Manifest.ID, ref.Field, ref.Name)
			}
		}
	}
}

// TestAModelCaseIsJudgedFromItsRecordedResponse is the model-detected pack:
// its cases are judged with no model call, no key and no price catalog.
func TestAModelCaseIsJudgedFromItsRecordedResponse(t *testing.T) {
	r, err := eval.Run(packs.FS(), packs.Roots)
	require.NoError(t, err)
	byCase := map[string]eval.Result{}
	for _, one := range r.Results {
		if one.Pattern == "infracost/recommend" {
			byCase[one.CaseID] = one
		}
	}
	require.Len(t, byCase, 3)
	assert.Equal(t, eval.Pass, byCase["pos-1"].Outcome)
	assert.Equal(t, "proposes script/redo", byCase["pos-1"].Got)
	assert.Equal(t, eval.Pass, byCase["neg-1"].Outcome)
	assert.Equal(t, "proposes nothing", byCase["neg-1"].Got)
	// The author declared this one unjudgeable; it is reported, not passed.
	assert.Equal(t, eval.Unevaluable, byCase["neg-2"].Outcome)
	assert.Contains(t, byCase["neg-2"].Reason, "agent setup directory")
}

// TestEveryCheckedInFixtureParses reads the fixture behind every declared
// case, including the cases this build cannot judge yet. Those are never
// loaded by a run, so without this a misspelled field would sit unnoticed
// until the block that needs it lands.
func TestEveryCheckedInFixtureParses(t *testing.T) {
	fsys := packs.FS()
	found := 0
	require.NoError(t, fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "cases.jsonl") {
			return err
		}
		cases, err := eval.LoadCases(fsys, path)
		require.NoError(t, err, path)
		for _, c := range cases {
			fixture := gopath.Join(gopath.Dir(path), c.Packet)
			r, err := eval.LoadFixture(fsys, fixture)
			require.NoError(t, err, "%s %s", path, c.ID)
			require.NotNil(t, r.Activity, "%s: no activity", fixture)
			assert.NotEmpty(t, r.Activity.Sessions, "%s: no sessions", fixture)
			found++
		}
		return nil
	}))
	assert.Equal(t, 33, found, "every declared case has a fixture that reads")
}
