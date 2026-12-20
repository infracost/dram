package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/detection"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/setuplog"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/packs"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tempDir is t.TempDir with symlinks resolved, as run resolves a workspace:
// on macOS the temp folder is under /var, a link to /private/var.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// fixtureStateDir writes one Codex session that commits with no branch of
// its own, which the fixture pack's pattern is about.
func fixtureStateDir(t *testing.T) (*StateDir, string) {
	t.Helper()
	base := tempDir(t)
	work := filepath.Join(base, "work")
	root := filepath.Join(base, "history")
	for _, dir := range []string{work, filepath.Join(root, "sessions")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	rows := []map[string]any{
		{"type": "session_meta", "payload": map[string]any{"id": "workflow-fixture", "cwd": work}},
		{"type": "response_item", "timestamp": "2026-09-01T00:00:00Z", "payload": map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"text": "Commit the change I just made to the parser."}}}},
		{"type": "response_item", "timestamp": "2026-09-01T00:00:01Z", "payload": map[string]any{"type": "function_call", "name": "shell", "call_id": "c1", "arguments": `{"command":["bash","-lc","git commit -m fix"]}`}},
		{"type": "token_usage_record", "timestamp": "2026-09-01T00:00:02Z", "payload": map[string]any{"response_id": "workflow-request", "usage": map[string]any{"input_tokens": 100, "output_tokens": 10, "total_tokens": 110}}},
	}
	path := filepath.Join(root, "sessions", "fixture.jsonl")
	f, err := os.Create(path)
	require.NoError(t, err)
	for _, r := range rows {
		require.NoError(t, json.NewEncoder(f).Encode(r))
	}
	require.NoError(t, f.Close())
	state := filepath.Join(base, "state")
	catalogtest.Seed(t, state)
	return New(state), path
}

// testConfig is a run configuration that reads only locations.
func testConfig(locations map[string][]string) config.RunConfig {
	return config.RunConfig{Name: "Local engineer", Days: 7, Duration: time.Minute, Locations: locations}
}

// fixtureConfig is the run configuration of a fixtureStateDir: its codex
// history, under its work folder, for the last 30 days.
func fixtureConfig(w *StateDir) config.RunConfig {
	base := filepath.Dir(w.Path)
	c := testConfig(map[string][]string{"codex": {filepath.Join(base, "history")}})
	c.Name, c.Workspace, c.Days = "Fixture engineer", filepath.Join(base, "work"), 30
	return c
}

// stamp parses an RFC 3339 timestamp.
func stamp(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// fixturePack is the second pack under testdata, loaded on its own: no Go
// code names it, and nothing about it is built in.
func fixturePack(t *testing.T) *pack.Set {
	t.Helper()
	set, err := pack.LoadSetDir(map[string]string{"fixture/checks": "testdata/fixture"})
	require.NoError(t, err)
	return set
}

// checked runs the pack set over cfg's history and returns the saved run.
func checked(t *testing.T, w *StateDir, cfg config.RunConfig, set *pack.Set) (*store.Run, error) {
	t.Helper()
	p, err := w.Begin(context.Background(), RunOptions{Config: cfg, Packs: set})
	if err != nil {
		return nil, err
	}
	defer p.Close()
	return p.Check(context.Background())
}

func TestASecondPackRunsThroughTheSameRunner(t *testing.T) {
	w, _ := fixtureStateDir(t)
	run, err := checked(t, w, fixtureConfig(w), fixturePack(t))
	require.NoError(t, err)
	require.Len(t, run.Recommendations, 1)
	f := run.Recommendations[0]
	assert.Equal(t, "fixture/checks", f.PackID)
	assert.Equal(t, "1.2.3", f.PackVersion)
	assert.Equal(t, "fixture/branch-before-edit", f.PatternID)
	assert.Equal(t, 7, f.PatternVersion)
	assert.Equal(t, store.Opportunity, f.Status)
	assert.Equal(t, "Branch before you edit", f.Name)
	assert.Equal(t, "1 commits landed on whatever branch was checked out.", f.Text[store.SlotReport])
	assert.Equal(t, "Make the branch as soon as the work has a name.", f.Text[store.SlotNextStep])
	assert.Equal(t, "This commit has no branch of its own.", f.Text[store.SlotInterrupt])
	require.Len(t, f.Checks, 1)
	assert.Equal(t, "commit-without-branch", f.Checks[0].ID)
	require.Len(t, f.Checks[0].Occurrences, 1)
	assert.Equal(t, "git commit -m fix", f.Checks[0].Occurrences[0].Detail)
}

func TestNoGoCodeNamesAPack(t *testing.T) {
	run := detection.Checked(fixturePack(t), nil, nil, time.Now())
	require.Len(t, run.Packs, 1)
	assert.Equal(t, "fixture/checks", run.Packs[0].ID)
	assert.Empty(t, run.Recommendations, "no history, so nothing was counted")
}

func TestASavedRunIsReadBackAsTheLatest(t *testing.T) {
	w, _ := fixtureStateDir(t)
	first, err := checked(t, w, fixtureConfig(w), fixturePack(t))
	require.NoError(t, err)
	second, err := checked(t, w, fixtureConfig(w), fixturePack(t))
	require.NoError(t, err)
	require.NotEqual(t, first.ID, second.ID, "runs are append-only")
	latest, err := store.LoadLatest(w.Path)
	require.NoError(t, err)
	assert.Equal(t, second.ID, latest.ID)
	ids, err := store.IDs(w.Path)
	require.NoError(t, err)
	assert.Len(t, ids, 2)
	// The store resolves pack text at run time, so a reader needs no pack.
	assert.Equal(t, second.Recommendations[0].Text, latest.Recommendations[0].Text)
	require.Len(t, second.Packs, 1)
	assert.Equal(t, "local", second.Packs[0].Kind, "the run checked returns names where the pack came from")
	require.Len(t, latest.Packs, 1)
	assert.Equal(t, "local", latest.Packs[0].Kind, "where the pack came from survives the save")
}

func TestARunWithNoPacksFindsNothingAndStillSaves(t *testing.T) {
	w, _ := fixtureStateDir(t)
	run, err := checked(t, w, fixtureConfig(w), nil)
	require.NoError(t, err)
	assert.Empty(t, run.Recommendations)
	assert.Empty(t, run.Packs)
	_, err = store.LoadLatest(w.Path)
	require.NoError(t, err)
}

func TestARunRemovesTheEarlierParseCache(t *testing.T) {
	w, _ := fixtureStateDir(t)
	dir := filepath.Join(w.Path, "cache")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	earlier := filepath.Join(dir, strings.Repeat("ab", 32)+".json")
	orgs := filepath.Join(dir, "work-orgs.json")
	for _, path := range []string{earlier, orgs} {
		require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	}
	_, err := checked(t, w, fixtureConfig(w), fixturePack(t))
	require.NoError(t, err)
	_, err = os.Stat(earlier)
	assert.True(t, os.IsNotExist(err), "earlier parse cache kept: %v", err)
	_, err = os.Stat(orgs)
	assert.NoError(t, err, "work-orgs.json removed")
}

func TestRunsLeaveTheSourceAloneAndReuseTheParseCache(t *testing.T) {
	w, source := fixtureStateDir(t)
	before, _ := os.ReadFile(source)
	_, err := checked(t, w, fixtureConfig(w), fixturePack(t))
	require.NoError(t, err)
	p, err := w.Begin(context.Background(), RunOptions{Config: fixtureConfig(w)})
	require.NoError(t, err)
	defer p.Close()
	assert.Equal(t, 1, p.Input.Activity.Diagnostics.CacheHits)
	after, _ := os.ReadFile(source)
	assert.Equal(t, string(before), string(after), "source mutated")
}

func TestOneRunAtATime(t *testing.T) {
	w, _ := fixtureStateDir(t)
	release, err := fsutil.LockState(w.Path, "run")
	require.NoError(t, err)
	_, err = checked(t, w, fixtureConfig(w), fixturePack(t))
	require.Error(t, err, "a second run was allowed")
	release()
	_, err = checked(t, w, fixtureConfig(w), fixturePack(t))
	require.NoError(t, err)
}

func TestALeftoverReservationStaysChargedAndOldCallsExpire(t *testing.T) {
	state := t.TempDir()
	u := mustBudget(t, state, decimal.NewFromInt(20))
	_, err := u.Reserve(collected.ReviewCall{At: time.Now().UTC(), Status: collected.CallPending, ChargedUSD: decimal.NewFromInt(2)})
	require.NoError(t, err)
	old := collected.ReviewCall{At: time.Now().Add(-31 * 24 * time.Hour).UTC(), ChargedUSD: decimal.NewFromInt(5)}
	u.file.Calls = append(u.file.Calls, old)
	require.NoError(t, u.save())
	_, spent := mustBudget(t, state, decimal.NewFromInt(20)).Budget()
	assert.True(t, spent.Equal(decimal.NewFromInt(2)), "spent %s", spent)
	require.NoError(t, u.Pause("acct", &agent.LimitError{Agent: "codex"}))
	p := mustBudget(t, state, decimal.Zero).Paused("acct")
	require.NotNil(t, p)
	assert.True(t, p.ResetsAt.After(time.Now()), "a pause without a reset time still lasts a while")
}

func mustBudget(t *testing.T, state string, limit decimal.Decimal) *Budget {
	t.Helper()
	b, err := LoadBudget(state, limit)
	require.NoError(t, err)
	return b
}

func TestSpentSinceCountsOneKindFromATime(t *testing.T) {
	b := mustBudget(t, t.TempDir(), decimal.NewFromInt(20))
	cut := time.Now().Add(-7 * 24 * time.Hour).Truncate(time.Second)
	for _, c := range []collected.ReviewCall{
		{At: cut.Add(-time.Second), Kind: "recommend", ChargedUSD: decimal.NewFromInt(1)},
		{At: cut, Kind: "recommend", ChargedUSD: decimal.NewFromInt(2)},
		{At: cut.Add(time.Hour), Kind: "recommend", ChargedUSD: decimal.NewFromInt(4)},
		{At: cut.Add(time.Hour), Kind: "review", ChargedUSD: decimal.NewFromInt(8)},
	} {
		_, err := b.Reserve(c)
		require.NoError(t, err)
	}
	tests := []struct {
		name string
		from time.Time
		kind string
		want int64
	}{
		{"from the cut, the call at it included", cut, "recommend", 6},
		{"from before the cut", cut.Add(-time.Minute), "recommend", 7},
		{"another kind", cut, "review", 8},
		{"nothing after", time.Now().Add(time.Hour), "recommend", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.True(t, b.SpentSince(tt.from, tt.kind).Equal(decimal.NewFromInt(tt.want)), "got %s", b.SpentSince(tt.from, tt.kind))
		})
	}
}

func TestAnUnreadableLedgerStopsTheRunInsteadOfResettingTheBudget(t *testing.T) {
	state := t.TempDir()
	bad := `{"version":1,"calls":[{"charged_usd":"not a number"}]}`
	require.NoError(t, os.WriteFile(filepath.Join(state, "usage.json"), []byte(bad), 0o600))
	_, err := LoadBudget(state, decimal.NewFromInt(20))
	require.ErrorContains(t, err, "usage ledger")
	b, _ := os.ReadFile(filepath.Join(state, "usage.json"))
	assert.Equal(t, bad, string(b), "the ledger is left as it was")
}

// proposes is a Model that answers with fixed records, counting its calls.
type proposes struct {
	calls int
	items []store.Recommendation
	usage collected.RunUsage
	err   error
}

func (m *proposes) Usage() collected.RunUsage { return m.usage }

func (m *proposes) ProposeAll(_ context.Context, in []detection.Included) (map[string][]store.Recommendation, error) {
	m.calls++
	out := map[string][]store.Recommendation{}
	for _, one := range in {
		out[one.Pattern.Manifest.ID] = m.items
	}
	return out, m.err
}

// A run records what its model calls used: a call with no token counts adds
// its estimate and is counted as estimated, and a second refresh adds on.
func TestARunRecordsWhatItsModelCallsUsed(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)

	first, err := checked(t, w, cfg, set)
	require.NoError(t, err)
	require.NotNil(t, first.Usage, "a run with no model call says so")
	assert.Zero(t, first.Usage.Calls)

	var u collected.RunUsage
	u.Add(collected.ReviewCall{ChargedUSD: decimal.RequireFromString("0.03"), Tokens: collected.CallTokens{Known: true, Input: 1000, CachedInput: 600, CacheWrite: 100, Output: 50}})
	u.Add(collected.ReviewCall{ChargedUSD: decimal.RequireFromString("0.02")})
	_, err = w.Amend(t.Context(), set, &proposes{usage: u})
	require.NoError(t, err)
	_, err = w.Amend(t.Context(), set, &proposes{usage: u})
	require.NoError(t, err)

	saved, err := store.LoadLatest(w.Path)
	require.NoError(t, err)
	require.NotNil(t, saved.Usage)
	assert.Equal(t, 4, saved.Usage.Calls)
	assert.Equal(t, 2, saved.Usage.EstimatedCalls)
	assert.Equal(t, int64(2000), saved.Usage.Input)
	assert.Equal(t, int64(1200), saved.Usage.CachedInput)
	assert.Equal(t, int64(200), saved.Usage.CacheWrite)
	assert.Equal(t, int64(100), saved.Usage.Output)
	assert.Equal(t, "0.1", saved.Usage.ChargedUSD.String())

	// The next run made no call of its own, so it starts again at nothing.
	next, err := checked(t, w, cfg, set)
	require.NoError(t, err)
	assert.Zero(t, next.Usage.Calls)
}

// A refresh that fails after a call was charged keeps that call's usage, and
// leaves the run's items as they were.
func TestAFailedRefreshKeepsWhatItsCallsUsed(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	first, err := checked(t, w, cfg, set)
	require.NoError(t, err)

	_, err = w.Amend(t.Context(), set, &proposes{
		items: []store.Recommendation{{ItemID: "rec-a"}},
		usage: collected.RunUsage{Calls: 1, ChargedUSD: decimal.RequireFromString("0.04")},
		err:   errors.New("ledger write failed"),
	})
	require.Error(t, err)

	saved, err := store.LoadLatest(w.Path)
	require.NoError(t, err)
	require.NotNil(t, saved.Usage)
	assert.Equal(t, 1, saved.Usage.Calls)
	assert.Equal(t, "0.04", saved.Usage.ChargedUSD.String())
	assert.Len(t, saved.Recommendations, len(first.Recommendations))
}

// A run saved before usage was recorded has none, and an amend starts it.
func TestAnAmendOnARunWithNoUsageStartsIt(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	r, err := checked(t, w, cfg, set)
	require.NoError(t, err)
	r.Usage = nil
	require.NoError(t, store.Save(w.Path, r))

	amended, err := w.Amend(t.Context(), set, &proposes{usage: collected.RunUsage{Calls: 1, ChargedUSD: decimal.RequireFromString("0.01")}})
	require.NoError(t, err)
	require.NotNil(t, amended.Usage)
	assert.Equal(t, 1, amended.Usage.Calls)
}

// A model call does not run every time, so a run between calls carries the
// last one's items rather than reporting the pack as having found nothing.
func TestARunBetweenModelCallsCarriesTheLastOnesItems(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)

	first, err := checked(t, w, cfg, set)
	require.NoError(t, err)
	require.Len(t, first.Recommendations, 1, "the code check only")

	// A refresh amends that run with what a model proposed.
	m := &proposes{items: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script"}}}
	amended, err := w.Amend(t.Context(), set, m)
	require.NoError(t, err)
	assert.Equal(t, first.ID, amended.ID, "the amend keeps the run id")
	require.Len(t, amended.Recommendations, 2)
	assert.Equal(t, 1, m.calls)

	// The next run makes no call, so it carries the item forward, stamped
	// with the run that produced it.
	second, err := checked(t, w, cfg, set)
	require.NoError(t, err)
	require.Len(t, second.Recommendations, 2)
	var carried *store.Recommendation
	for i := range second.Recommendations {
		if second.Recommendations[i].ItemID == "rec-a" {
			carried = &second.Recommendations[i]
		}
	}
	require.NotNil(t, carried, "the proposed item survives a run with no model")
	assert.Equal(t, first.ID, carried.OriginRunID)
	assert.NotEqual(t, second.ID, carried.OriginRunID)

	// A third run keeps the original origin, not the run it came through.
	third, err := checked(t, w, cfg, set)
	require.NoError(t, err)
	for _, r := range third.Recommendations {
		if r.ItemID == "rec-a" {
			assert.Equal(t, first.ID, r.OriginRunID, "the origin is the call, not the hop")
		}
	}
}

// A fix prompt is wrapped where it is made, so neither an amend nor a run
// that carries it forward wraps it again.
func TestAFixPromptIsWrappedOnceThroughAmendAndCarryForward(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	_, err := checked(t, w, cfg, set)
	require.NoError(t, err)

	wrapped := store.WrapFix("Write ~/bin/prs.", "")
	m := &proposes{items: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script", Status: store.Opportunity,
		Text: map[store.Slot]string{store.SlotFixPrompt: wrapped}}}}
	amended, err := w.Amend(t.Context(), set, m)
	require.NoError(t, err)
	carried, err := checked(t, w, cfg, set)
	require.NoError(t, err)

	for name, run := range map[string]*store.Run{"amended": amended, "carried": carried} {
		found := false
		for _, r := range run.Recommendations {
			if r.ItemID == "rec-a" {
				found = true
				assert.Equal(t, wrapped, r.Text[store.SlotFixPrompt], name)
			}
		}
		assert.True(t, found, name)
	}
}

// An amend that adds and drops items leaves the run numbered with no gaps.
func TestAnAmendRenumbersTheRun(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	_, err := checked(t, w, cfg, set)
	require.NoError(t, err)
	item := func(id string) store.Recommendation {
		return store.Recommendation{ItemID: id, Name: id, Status: store.Opportunity}
	}
	_, err = w.Amend(t.Context(), set, &proposes{items: []store.Recommendation{item("a"), item("b"), item("c")}})
	require.NoError(t, err)
	again, err := w.Amend(t.Context(), set, &proposes{items: []store.Recommendation{item("a"), item("c"), item("d")}})
	require.NoError(t, err)

	var got []int
	for _, r := range again.Opportunities() {
		got = append(got, r.Number)
	}
	want := make([]int, len(got))
	for i := range want {
		want[i] = i + 1
	}
	assert.Equal(t, want, got)
	saved, err := store.LoadLatest(w.Path)
	require.NoError(t, err)
	assert.Equal(t, again.Recommendations, saved.Recommendations, "what Amend returns is what it saved")
}

// An amend replaces what a model proposed and leaves the code checks alone.
func TestAnAmendReplacesOnlyWhatAModelProposed(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	_, err := checked(t, w, cfg, set)
	require.NoError(t, err)

	_, err = w.Amend(t.Context(), set, &proposes{items: []store.Recommendation{{ItemID: "old", Name: "Old"}}})
	require.NoError(t, err)
	again, err := w.Amend(t.Context(), set, &proposes{items: []store.Recommendation{{ItemID: "new", Name: "New"}}})
	require.NoError(t, err)

	ids := []string{}
	for _, r := range again.Recommendations {
		ids = append(ids, r.Ref())
	}
	assert.ElementsMatch(t, []string{"fixture/branch-before-edit", "new"}, ids, "the stale proposal is gone, the code check stays")
}

// An item is carried forward only while its pattern is installed, so
// removing a pack clears what it proposed instead of copying it forever.
func TestAnUninstalledPatternsItemsAreNotCarriedForward(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	if _, err := checked(t, w, cfg, set); err != nil {
		t.Fatal(err)
	}
	m := &proposes{items: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script"}}}
	if _, err := w.Amend(t.Context(), set, m); err != nil {
		t.Fatal(err)
	}
	// The pack is removed, so the next run loads a set without its pattern.
	empty, err := pack.LoadSetDir(map[string]string{})
	require.NoError(t, err)
	next, err := checked(t, w, cfg, empty)
	require.NoError(t, err)
	for _, r := range next.Recommendations {
		assert.NotEqual(t, "rec-a", r.ItemID, "the pattern is gone, so its item is not carried")
	}
}

func TestAPatternMissingFromAPartialSetKeepsItsItems(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	if _, err := checked(t, w, cfg, set); err != nil {
		t.Fatal(err)
	}
	m := &proposes{items: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script"}}}
	if _, err := w.Amend(t.Context(), set, m); err != nil {
		t.Fatal(err)
	}
	// A pack that could not be read this time is not an uninstall, so the
	// set is short of a pattern it still has records for.
	dir := filepath.Join(t.TempDir(), "broken")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte("id: broken/pack\nname:"), 0o600))
	partial, err := pack.LoadAll(nil, nil, []pack.Source{{ID: "broken/pack", Dir: dir, Kind: pack.KindLocal}}, pack.Policy{})
	require.NoError(t, err)
	require.NotEmpty(t, partial.Skipped())
	next, err := checked(t, w, cfg, partial)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(next.Recommendations, func(r store.Recommendation) bool { return r.ItemID == "rec-a" }),
		"a set that left a pack out must not drop another pattern's items")
}

func TestAmendKeepsAPatternMissingFromAPartialSet(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	if _, err := checked(t, w, cfg, set); err != nil {
		t.Fatal(err)
	}
	m := &proposes{items: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script"}}}
	if _, err := w.Amend(t.Context(), set, m); err != nil {
		t.Fatal(err)
	}
	// The refresh after a partial load proposes nothing for the pattern the
	// set is missing, so its items must survive the replace.
	dir := filepath.Join(t.TempDir(), "broken")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte("id: broken/pack\nname:"), 0o600))
	partial, err := pack.LoadAll(nil, nil, []pack.Source{{ID: "broken/pack", Dir: dir, Kind: pack.KindLocal}}, pack.Policy{})
	require.NoError(t, err)
	require.NotEmpty(t, partial.Skipped())

	next, err := w.Amend(t.Context(), partial, &proposes{})
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(next.Recommendations, func(r store.Recommendation) bool { return r.ItemID == "rec-a" }),
		"a partial set must not erase the items of the pattern it left out")
}

// A third-party pack that grades the person is skipped, not uninstalled, so
// the items it proposed before are carried forward.
func TestAPackSkippedForGradeWordsKeepsItsCarriedItems(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	_, err := checked(t, w, cfg, set)
	require.NoError(t, err)
	_, err = w.Amend(t.Context(), set, &proposes{items: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script"}}})
	require.NoError(t, err)

	// The pack's next release grades the person, so this load refuses it.
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS("testdata/fixture")))
	text := filepath.Join(dir, "patterns", "propose-setup", "text.yaml")
	require.NoError(t, os.WriteFile(text, []byte("name: Setup changes\nsummary: Your setup score, from your own history.\n"), 0o600))
	partial, err := pack.LoadAll(nil, nil,
		[]pack.Source{{ID: "fixture/checks", Dir: dir, Repo: "github.com/acme/fixture", Kind: pack.KindInstalled}},
		pack.Policy{OptedIn: []string{"github.com/acme/fixture"}})
	require.NoError(t, err)
	require.Len(t, partial.Skipped(), 1)
	assert.Contains(t, partial.Skipped()[0].Reason, "grades the person")

	next, err := checked(t, w, cfg, partial)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(next.Recommendations, func(r store.Recommendation) bool { return r.ItemID == "rec-a" }),
		"a pack skipped for its words keeps the items it proposed")
}

// A throwaway run returns what it found and leaves the store as it was, so
// the plugin never reads it as the latest run.
func TestARunWithNoSaveLeavesTheStoreAlone(t *testing.T) {
	w, _ := fixtureStateDir(t)
	kept, err := checked(t, w, fixtureConfig(w), fixturePack(t))
	require.NoError(t, err)
	before, err := os.ReadDir(filepath.Join(w.Path, "runs"))
	require.NoError(t, err)

	p, err := w.Begin(context.Background(), RunOptions{Config: fixtureConfig(w), Packs: fixturePack(t), NoSave: true})
	require.NoError(t, err)
	defer p.Close()
	thrown, err := p.Check(context.Background())
	require.NoError(t, err)
	require.Len(t, thrown.Recommendations, 1, "the run still reports what it found")
	assert.Zero(t, thrown.Recommendations[0].Number, "a run nobody can open with evidence has no numbers")

	after, err := os.ReadDir(filepath.Join(w.Path, "runs"))
	require.NoError(t, err)
	assert.Equal(t, len(before), len(after), "nothing is written under runs/")
	latest, err := store.LoadLatest(w.Path)
	require.NoError(t, err)
	assert.Equal(t, kept.ID, latest.ID)
}

// A working pack mid-edit is not an uninstall: a run with one keeps the items
// of a pattern it no longer defines.
func TestALocalPackRunKeepsItemsOfPatternsItDropped(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	if _, err := checked(t, w, cfg, set); err != nil {
		t.Fatal(err)
	}
	m := &proposes{items: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script"}}}
	if _, err := w.Amend(t.Context(), set, m); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("..", "eval", "testdata", "fixture")
	local, err := pack.LoadAll(nil, nil, []pack.Source{{ID: dir, Dir: dir, Kind: pack.KindLocal}}, pack.Policy{})
	require.NoError(t, err)
	require.Empty(t, local.Skipped())
	next, err := checked(t, w, cfg, local)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(next.Recommendations, func(r store.Recommendation) bool { return r.ItemID == "rec-a" }))
}

// A pack installed from a registry added as a path is local too, but it is
// not a working copy: a run with it drops the items of a pattern it lacks.
func TestAPathRegistryPackIsNotAWorkingPack(t *testing.T) {
	w, _ := fixtureStateDir(t)
	cfg, set := fixtureConfig(w), fixturePack(t)
	if _, err := checked(t, w, cfg, set); err != nil {
		t.Fatal(err)
	}
	m := &proposes{items: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script"}}}
	if _, err := w.Amend(t.Context(), set, m); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("..", "eval", "testdata", "fixture")
	installed, err := pack.LoadAll(nil, nil, []pack.Source{{ID: "fixture/checks", Dir: dir, Repo: "/abs/registry", Kind: pack.KindLocal}}, pack.Policy{})
	require.NoError(t, err)
	require.Empty(t, installed.Skipped())
	next, err := checked(t, w, cfg, installed)
	require.NoError(t, err)
	assert.False(t, slices.ContainsFunc(next.Recommendations, func(r store.Recommendation) bool { return r.ItemID == "rec-a" }))
	for _, p := range next.Packs {
		assert.Empty(t, p.Source, "only a working pack records its directory")
	}
}

// builtinPacks is the embedded packs, whose patterns name mechanisms.
func builtinPacks(t *testing.T) *pack.Set {
	t.Helper()
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)
	return set
}

func setupHistory(t *testing.T, w *StateDir) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(w.Path, setuplog.Name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	return b
}

func TestASavedRunRecordsTheSetupItObserved(t *testing.T) {
	w, _ := fixtureStateDir(t)
	_, err := checked(t, w, fixtureConfig(w), builtinPacks(t))
	require.NoError(t, err)
	h := setuplog.Load(w.Path, time.Now())
	require.Len(t, h.Observations, 1, "one observation for the one scope, though nothing was counted")
	assert.NotEmpty(t, h.Observations[0].Mechanisms)
	assert.NotContains(t, string(setupHistory(t, w)), filepath.Dir(w.Path), "no raw path is stored")
}

func TestARunWithNoSaveRecordsNoSetup(t *testing.T) {
	w, _ := fixtureStateDir(t)
	p, err := w.Begin(context.Background(), RunOptions{Config: fixtureConfig(w), Packs: builtinPacks(t), NoSave: true})
	require.NoError(t, err)
	defer p.Close()
	_, err = p.Check(context.Background())
	require.NoError(t, err)
	assert.Nil(t, setupHistory(t, w))
}

// A saved run with a working pack reads the history but leaves what the
// installed packs recorded as it was.
func TestASavedLocalPackRunLeavesTheHistoryAlone(t *testing.T) {
	w, _ := fixtureStateDir(t)
	_, err := checked(t, w, fixtureConfig(w), builtinPacks(t))
	require.NoError(t, err)
	before := setupHistory(t, w)
	require.NotNil(t, before)

	dir := filepath.Join("..", "eval", "testdata", "fixture")
	local, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{{ID: dir, Dir: dir, Kind: pack.KindLocal}}, pack.Policy{})
	require.NoError(t, err)
	_, err = checked(t, w, fixtureConfig(w), local)
	require.NoError(t, err)
	assert.Equal(t, before, setupHistory(t, w))
}

// A history that cannot be read costs the credit it held, never the run.
func TestACorruptHistoryKeepsTheRunsFindings(t *testing.T) {
	w, _ := fixtureStateDir(t)
	require.NoError(t, os.MkdirAll(w.Path, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(w.Path, setuplog.Name), []byte("{not json"), 0o600))
	run, err := checked(t, w, fixtureConfig(w), fixturePack(t))
	require.NoError(t, err)
	assert.Len(t, run.Recommendations, 1)
	_, err = checked(t, w, fixtureConfig(w), builtinPacks(t))
	require.NoError(t, err)
	assert.Len(t, setuplog.Load(w.Path, time.Now()).Observations, 1, "the next eligible run starts the history again")
}
