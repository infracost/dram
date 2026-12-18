package cmds

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func showFixture() *store.Run {
	r := &store.Run{
		Packs: []store.Pack{{ID: "infracost/iac"}, {ID: "acme/iac"}},
		Recommendations: []store.Recommendation{
			{PackID: "infracost/iac", PatternID: "plan-before-apply", Name: "Plan before apply", Status: store.Opportunity},
			{PackID: "acme/iac", PatternID: "plan-before-apply", Name: "Plan first", Status: store.Opportunity},
			{PackID: "infracost/iac", PatternID: "tag-it", Name: "Tag it", Status: store.Opportunity},
			{PackID: "infracost/iac", PatternID: "met-one", Name: "Met", Status: store.Met},
		},
	}
	store.Number(r)
	return r
}

func TestResolveRec(t *testing.T) {
	r := showFixture()
	cases := []struct {
		name, ref, want, err string
	}{
		{name: "a number", ref: "2", want: "Tag it"},
		{name: "a pattern id", ref: "tag-it", want: "Tag it"},
		{name: "an unknown number", ref: "9", err: "no recommendation 9 in this run; dram recs lists them by id"},
		{name: "numbers start at 1", ref: "0", err: "no recommendation 0"},
		{name: "a met record is not listed", ref: "met-one", err: "no recommendation met-one"},
		{name: "a pattern id two packs share", ref: "plan-before-apply", err: "[1] infracost/iac:plan-before-apply  Plan before apply\n  [3] acme/iac:plan-before-apply  Plan first"},
		{name: "a shared id with its pack", ref: "acme/iac:plan-before-apply", want: "Plan first"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, _, err := resolveRec(r, runList(r, nil), tc.ref)
			if tc.err != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, v.Name)
		})
	}
}

func TestResolveRecAsksForANewRunWhenTheRunHasNoNumbers(t *testing.T) {
	r := showFixture()
	for i := range r.Recommendations {
		r.Recommendations[i].Number = 0
	}
	_, _, err := resolveRec(r, runList(r, nil), "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "run dram run")
	v, _, err := resolveRec(r, runList(r, nil), "tag-it")
	require.NoError(t, err, "a ref needs no number")
	assert.Equal(t, "Tag it", v.Name)
}

// A record carried from a pack the run did not load has no number, which is
// not a run saved before numbers.
func TestResolveRecByRefForARecordFromAPackNotLoaded(t *testing.T) {
	r := &store.Run{Recommendations: []store.Recommendation{{PackID: "acme/skipped", ItemID: "rec-a", Name: "A prs script", Status: store.Opportunity}}}
	store.Number(r)
	v, _, err := resolveRec(r, runList(r, nil), "rec-a")
	require.NoError(t, err)
	assert.Equal(t, "A prs script", v.Name)
	_, _, err = resolveRec(r, runList(r, nil), "1")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "saved before")
	_, _, err = resolveRec(r, runList(r, nil), "0")
	require.ErrorIs(t, err, errNoRec, "0 is no number, so it does not name the unnumbered record")
}

// Two status-only items keep numbers from an older run, which would open a
// different item in the latest one.
func TestResolveRecGivesNoOldNumberForStatusOnlyItems(t *testing.T) {
	l := propose.List{Items: []propose.Rec{
		{Recommendation: store.Recommendation{PackID: "a/x", PatternID: "p", ItemID: "rec-a", Name: "One", Number: 5}},
		{Recommendation: store.Recommendation{PackID: "b/y", PatternID: "p", ItemID: "rec-a", Name: "Two", Number: 6}},
	}}
	_, _, err := resolveRec(&store.Run{}, l, "rec-a")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "[-] a/x:rec-a  One\n  [-] b/y:rec-a  Two")
}

// A model item a stale list leaves out still shows, with a caution that the
// status commands cannot find it yet.
func TestRecsShowCautionsAboutAnItemTheListLeavesOut(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	run := &store.Run{SchemaVersion: store.SchemaVersion, ID: store.NewID(showAt), StartedAt: showAt, FinishedAt: showAt,
		Packs:           []store.Pack{{ID: "acme/iac"}},
		Recommendations: []store.Recommendation{{PackID: "acme/iac", PatternID: "propose", ItemID: "rec-a", Name: "A prs script", Status: store.Opportunity}},
	}
	store.Number(run)
	require.NoError(t, store.Save(state, run))
	c := Root()
	var out, errOut bytes.Buffer
	c.SetOut(&out)
	c.SetErr(&errOut)
	c.SetArgs([]string{"--state-dir", state, "recs", "show", "1"})
	require.NoError(t, c.Execute())
	assert.Contains(t, out.String(), "A prs script")
	assert.Contains(t, errOut.String(), "Not in the current list")
}

// A pattern id can be all digits; a number no record has is tried as an id.
func TestResolveRecByAnIDOfDigits(t *testing.T) {
	r := &store.Run{Packs: []store.Pack{{ID: "acme/iac"}}, Recommendations: []store.Recommendation{{PackID: "acme/iac", PatternID: "2024", Name: "Year end", Status: store.Opportunity}}}
	store.Number(r)
	v, _, err := resolveRec(r, runList(r, nil), "2024")
	require.NoError(t, err)
	assert.Equal(t, "Year end", v.Name)
}

func TestLoadRefusesAnIDThatIsAPath(t *testing.T) {
	for _, id := range []string{"../../secret/leak", "a/b", "..", ""} {
		_, err := store.Load(t.TempDir(), id)
		require.Error(t, err, id)
		assert.Contains(t, err.Error(), "is not a run id", id)
	}
}

var showAt = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

// seedShow saves a run with one code pattern that cites a quoted prompt, and
// returns its id.
func seedShow(t *testing.T, state string, at time.Time, name string) string {
	t.Helper()
	run := &store.Run{SchemaVersion: store.SchemaVersion, ID: store.NewID(at), StartedAt: at, FinishedAt: at,
		Packs: []store.Pack{{ID: "infracost/iac"}},
		Recommendations: []store.Recommendation{{
			PackID: "infracost/iac", PatternID: "plan-before-apply", Name: name, Status: store.Opportunity,
			Checks: []store.Check{{ID: "apply", Occurrences: []store.Occurrence{
				{SessionID: "s1", At: at, EvidenceID: "e1", Asked: "ship the secret vpc change", Detail: "terraform apply", Ended: "failed"},
			}}},
			Figures: map[string]string{store.FigureSessions: "3"},
			Text: map[store.Slot]string{
				store.SlotReport:    "Applies ran without a plan.",
				store.SlotNextStep:  "Run terraform plan first.",
				store.SlotAdvice:    "Stop and ask for the plan.",
				store.SlotFixPrompt: "Add a rule.",
			},
		}},
	}
	store.Number(run)
	require.NoError(t, store.Save(state, run))
	return run.ID
}

func TestRecsShowByNumberOrIDPrintsTheSessions(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	seedShow(t, state, showAt, "Plan before apply")
	byNumber := mustExecute(t, state, "recs", "show", "1")
	assert.Equal(t, byNumber, mustExecute(t, state, "recs", "show", "plan-before-apply"))
	for _, want := range []string{"sessions", "“ship the secret vpc change”", "and 2 more sessions", "for that moment", "Stop and ask for the plan."} {
		assert.Contains(t, byNumber, want)
	}
	assert.Less(t, strings.Index(byNumber, "sessions"), strings.Index(byNumber, "prompt\n"), "the prompt stays last")
	assert.Contains(t, mustExecute(t, state, "recs", "--full", "--plain"), "“ship the secret vpc change”")
	assert.Equal(t, byNumber, mustExecute(t, state, "evidence", "1"), "the old name prints the same")
}

// The cases quote the person's prompts, and the plugin reads --json.
func TestRecsJSONHasNoCases(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	seedShow(t, state, showAt, "Plan before apply")
	for _, args := range [][]string{{"recs", "--json"}, {"recs", "--full", "--json"}, {"recs", "show", "1", "--json"}} {
		out := mustExecute(t, state, args...)
		assert.NotContains(t, out, "occurrences", args)
		assert.NotContains(t, out, "secret vpc", args)
	}
}

func TestRecsShowRunReadsAnOlderRun(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	old := seedShow(t, state, showAt, "Plan before apply, as it was")
	seedShow(t, state, showAt.Add(time.Hour), "Plan before apply")
	mustExecute(t, state, "recs", "dismiss", "plan-before-apply")
	got := mustExecute(t, state, "recs", "show", "1", "--run", old)
	assert.Contains(t, got, "Plan before apply, as it was")
	assert.Contains(t, got, status.Dismissed, "today's status joins by key")
	_, err := execute(t, state, "recs", "show", "1", "--run", "20200101T000000Z-none")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no saved run")
}

func TestStatusCommandsTakeAnIDOnly(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	old := seedShow(t, state, showAt, "Plan before apply")
	_, err := execute(t, state, "recs", "done", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "take the id, not the number; dram recs show 1 prints it")
	_, err = execute(t, state, "recs", "done", "plan-before-apply", "--run", old)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown flag: --run")
}

// An id 2 packs share is refused, not applied to the first; the id with its
// pack names one.
func TestStatusCommandsTakeThePackWhereAnIDIsShared(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	run := showFixture()
	acme := slices.IndexFunc(run.Recommendations, func(f store.Recommendation) bool { return f.PackID == "acme/iac" })
	run.Recommendations[acme].Name = "Plan first\n  Safe choice (infracost/iac)"
	run.SchemaVersion, run.ID, run.StartedAt, run.FinishedAt = store.SchemaVersion, store.NewID(showAt), showAt, showAt
	require.NoError(t, store.Save(state, run))
	_, err := execute(t, state, "recs", "done", "plan-before-apply")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "  infracost/iac:plan-before-apply  Plan before apply, open\n  acme/iac:plan-before-apply  Plan first Safe choice (infracost/iac), open")

	// A dismissed item still shares the id, and the pack still names the open one.
	mustExecute(t, state, "recs", "dismiss", "acme/iac:plan-before-apply")
	_, err = execute(t, state, "recs", "done", "plan-before-apply")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "acme/iac:plan-before-apply  Plan first Safe choice (infracost/iac), dismissed")
	assert.Contains(t, mustExecute(t, state, "recs", "show", "acme/iac:plan-before-apply"), "Plan first")
	mustExecute(t, state, "recs", "done", "infracost/iac:plan-before-apply")
	all := mustExecute(t, state, "recs", "--all", "--json")
	assert.Contains(t, all, `"pattern_id":"plan-before-apply","pattern_version":0,"number":1,"name":"Plan before apply","checks":[],"tag":"","status":"fixed"`)
	assert.Contains(t, all, `"counts":{"dismissed":1,"fixed":1,`)
}

// The browser holds the item, so a shared id does not stop it.
func TestTheBrowserMarksOneOfASharedID(t *testing.T) {
	isolateHome(t)
	state := filepath.Join(t.TempDir(), "state")
	run := showFixture()
	run.SchemaVersion, run.ID, run.StartedAt, run.FinishedAt = store.SchemaVersion, store.NewID(showAt), showAt, showAt
	require.NoError(t, store.Save(state, run))
	g := &globals{state: state}
	v, err := findRec(g, "acme/iac:plan-before-apply")
	require.NoError(t, err)
	_, err = markRec(g, v, status.Dismissed)
	require.NoError(t, err)
	acme, err := findRec(g, "acme/iac:plan-before-apply")
	require.NoError(t, err)
	other, err := findRec(g, "infracost/iac:plan-before-apply")
	require.NoError(t, err)
	assert.Equal(t, status.Dismissed, acme.Status)
	assert.Equal(t, status.Open, other.Status)
}

func TestEvidenceAndReportAreHidden(t *testing.T) {
	help := mustExecute(t, t.TempDir(), "--help")
	assert.NotContains(t, help, "evidence")
	assert.NotContains(t, help, "  report")
	assert.Contains(t, help, "recommendations")
}

func TestRecsShowSendsEvidenceViewed(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	seedShow(t, state, showAt, "Plan before apply")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	mustExecute(t, state, "recs", "show", "1")
	mustExecute(t, state, "evidence", "1")
	assert.Equal(t, []string{"dram-evidence-viewed", "dram-evidence-viewed"}, sink.names())
}

func TestRecsShowRunSaysASnoozedItemIsSnoozed(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	old := seedShow(t, state, showAt, "Plan before apply")
	seedShow(t, state, showAt.Add(time.Hour), "Plan before apply")
	mustExecute(t, state, "recs", "snooze", "plan-before-apply")
	assert.Contains(t, mustExecute(t, state, "recs", "show", "1", "--run", old), "snoozed, back in")
}

func TestRecsShowWithNoSavedRunSaysSo(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	_, err := execute(t, state, "recs", "show", "1")
	require.ErrorIs(t, err, errNoReport)
	assert.Empty(t, sink.names(), "no run to read is not a failed lookup")
}

// With no saved run but a status-only item, a wrong id is not a missing report.
func TestRecsShowAMistypedIDWithOnlyStatusesSaysSo(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	item := store.Recommendation{PackID: "acme/iac", PatternID: "propose", ItemID: "rec-a", Name: "A", Status: store.Opportunity}
	require.NoError(t, status.Set(state, item, status.Fixed, "", showAt))
	_, err := execute(t, state, "recs", "show", "rec-b")
	require.ErrorIs(t, err, errNoRec)
}

// A stale list leaves a model item out; its id still names it, as its number does.
func TestResolveRecByIDForAnItemTheListLeavesOut(t *testing.T) {
	r := &store.Run{Packs: []store.Pack{{ID: "acme/iac"}}, Recommendations: []store.Recommendation{{PackID: "acme/iac", PatternID: "propose", ItemID: "rec-a", Name: "A prs script", Status: store.Opportunity}}}
	store.Number(r)
	v, _, err := resolveRec(r, propose.List{}, "rec-a")
	require.NoError(t, err)
	assert.Equal(t, "A prs script", v.Name)
}
