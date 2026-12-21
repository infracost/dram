package cmds

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/setuplog"
	"github.com/infracost/dram/internal/store"
)

// applyHistory is one recent codex session that applies terraform with no
// plan before it, so plan-before-apply counts it.
func applyHistory(t *testing.T, dir string) string {
	t.Helper()
	history := filepath.Join(dir, "history")
	require.NoError(t, os.MkdirAll(filepath.Join(history, "sessions"), 0o700))
	at := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	lines := []string{
		fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":"replay","timestamp":%q,"cwd":%q}}`, at, at, dir),
		fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"turn_id":"t1","cwd":%q}}`, at, dir),
		fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Ship the bucket."}]}}`, at),
		fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{\"command\": \"terraform apply\"}","call_id":"c1"}}`, at),
		fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"Apply complete!"}}`, at),
	}
	require.NoError(t, os.WriteFile(filepath.Join(history, "sessions", "replay.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	return history
}

// workingIaC is a copy of the built-in iac pack with one line of one pattern
// changed, as an author would edit it.
func workingIaC(t *testing.T, replace, with string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "iac")
	require.NoError(t, os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "packs", "iac"))))
	path := filepath.Join(dir, "patterns", "plan-before-apply", "pattern.yaml")
	b, err := os.ReadFile(path) // #nosec G304 -- test copy
	require.NoError(t, err)
	require.Contains(t, string(b), replace)
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(b), replace, with, 1)), 0o600))
	return dir
}

func replayState(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	t.Setenv("PATH", t.TempDir())
	mustExecute(t, state, "config", "set", "agents.codex.locations", applyHistory(t, dir))
	return state
}

// The done-when check: one edited line shows as that pattern's change, and
// every other pattern says the same as the installed packs.
func TestReplayShowsOnlyTheWorkingPacksEdit(t *testing.T) {
	state := replayState(t)
	dir := workingIaC(t, `command_matches: '^(terraform|tofu)\s+apply'`, `command_matches: '^(terraform|tofu)\s+destroy'`)

	var v replayView
	require.NoError(t, json.Unmarshal([]byte(mustExecute(t, state, "pack", "replay", dir, "--since", "30d", "--json")), &v))
	assert.Equal(t, "infracost/iac", v.Pack)
	assert.Equal(t, 1, v.Sessions)
	require.Len(t, v.Changes, 1)
	assert.Equal(t, "infracost/plan-before-apply", v.Changes[0].Pattern)
	assert.NotEqual(t, v.Changes[0].Was, v.Changes[0].Now)
	assert.Equal(t, "opportunity 1", v.Changes[0].Was)
	_, err := os.Stat(filepath.Join(state, setuplog.Name))
	assert.ErrorIs(t, err, os.ErrNotExist, "replay records no setup history")
}

func TestReplayOfAnUnchangedPackSaysNothingChanged(t *testing.T) {
	state := replayState(t)
	dir := workingIaC(t, "within_turns: 30", "within_turns: 30")
	t.Chdir(dir)
	out := mustExecute(t, state, "pack", "replay", "--since", "30d")
	assert.Contains(t, out, "infracost/iac over 1 session since")
	assert.Contains(t, out, "Nothing changed")
	assert.Contains(t, out, "It re-detects; it does not re-judge")
}

func TestReplayRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no since", []string{"."}, "needs --since"},
		{"unreadable since", []string{".", "--since", "last tuesday"}, "--since"},
		{"no pack here", []string{"--since", "30d"}, "no pack.yaml here"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			_, err := execute(t, filepath.Join(t.TempDir(), "state"), append([]string{"pack", "replay"}, tc.args...)...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			var exit *ExitError
			assert.False(t, errors.As(err, &exit), "a usage mistake is not a replay that could not run")
		})
	}
}

// The same status and count over different cases, or with different copy, is
// still a change; a pattern that matched nothing on either side is not
// counted as unchanged.
func TestDiffRunsSeesMoreThanTheCount(t *testing.T) {
	working, err := loadWithLocal(t.TempDir(), "")
	require.NoError(t, err)
	finding := func(id, session, summary string) store.Recommendation {
		return store.Recommendation{
			PatternID: id, Status: store.Opportunity,
			Checks: []store.Check{{ID: "a", Applicable: 1, Occurrences: []store.Occurrence{{SessionID: session}}}},
			Text:   map[store.Slot]string{store.SlotSummary: summary},
		}
	}
	before := &store.Run{Recommendations: []store.Recommendation{
		finding("infracost/plan-before-apply", "s1", "x"), finding("infracost/other", "s1", "old"),
	}}
	after := &store.Run{Recommendations: []store.Recommendation{
		finding("infracost/plan-before-apply", "s2", "x"), finding("infracost/other", "s1", "new"),
	}}
	v := diffRuns(working, working, before, after, "", time.Now())
	require.Len(t, v.Changes, 2)
	assert.Equal(t, "infracost/other", v.Changes[0].Pattern)
	assert.Contains(t, v.Changes[0].Now, "different copy")
	assert.Equal(t, "infracost/plan-before-apply", v.Changes[1].Pattern)
	assert.Contains(t, v.Changes[1].Now, "different cases")
	assert.Zero(t, v.Unchanged)
	codeChecked := 0
	for _, pat := range working.Patterns() {
		if len(pat.CodeChecks()) > 0 {
			codeChecked++
		}
	}
	assert.Equal(t, codeChecked-1, v.Silent, "every code-checked built-in pattern but the one that matched is silent")
}

// A pattern the working pack adds or removes shows against none, the pack is
// named by its directory, a model-only pattern is never counted as silent, and
// the count shown is the distinct one, not the cases a run keeps.
func TestDiffRunsCountsAddedRemovedAndModelOnlyPatterns(t *testing.T) {
	state := t.TempDir()
	dir, err := filepath.Abs(filepath.Join("..", "eval", "testdata", "fixture"))
	require.NoError(t, err)
	builtins, err := loadWithLocal(state, "")
	require.NoError(t, err)
	withFixture, err := loadWithLocal(state, dir)
	require.NoError(t, err)
	found := store.Recommendation{
		PatternID: "fixture/branch-before-edit", Status: store.Opportunity,
		Figures: map[string]string{"count": "25"},
	}
	codeChecked := 0
	for _, pat := range withFixture.Patterns() {
		if len(pat.CodeChecks()) > 0 {
			codeChecked++
		}
	}

	added := diffRuns(builtins, withFixture, &store.Run{}, &store.Run{Recommendations: []store.Recommendation{found}}, dir, time.Now())
	assert.Equal(t, "fixture/checks", added.Pack)
	require.Len(t, added.Changes, 1)
	assert.Equal(t, replayChange{Pattern: "fixture/branch-before-edit", Was: "none", Now: "opportunity 25"}, added.Changes[0])
	assert.Equal(t, codeChecked-1, added.Silent, "only code-checked patterns are counted")

	removed := diffRuns(withFixture, builtins, &store.Run{Recommendations: []store.Recommendation{found}}, &store.Run{}, "", time.Now())
	require.Len(t, removed.Changes, 1)
	assert.Equal(t, replayChange{Pattern: "fixture/branch-before-edit", Was: "opportunity 25", Now: "none"}, removed.Changes[0])
	assert.Equal(t, codeChecked-1, removed.Silent, "a removed pattern that matched nothing still counts")
}

// Findings list every case the working pack's checks fired on, with its unit,
// and leave out other packs' patterns.
func TestReplayListsTheWorkingPacksFindings(t *testing.T) {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	run := &store.Run{Recommendations: []store.Recommendation{
		{PackID: "fixture/checks", PatternID: "fixture/b", Checks: []store.Check{{ID: "rebuilds", Block: "cache_rebuilds", Occurrences: []store.Occurrence{{SessionID: "s2", EvidenceID: "s2", At: at, Unit: "session"}}}}},
		{PackID: "fixture/checks", PatternID: "fixture/a", Checks: []store.Check{{Block: "tool_call_sequence", Occurrences: []store.Occurrence{{SessionID: "s1", EvidenceID: "e1", Index: 2, At: at, Detail: "rm -rf build"}}}}},
		{PackID: "infracost/iac", PatternID: "infracost/plan-before-apply", Checks: []store.Check{{ID: "x", Occurrences: []store.Occurrence{{SessionID: "s3"}}}}},
	}}
	assert.Equal(t, []replayFinding{
		{Pattern: "fixture/a", Check: "tool_call_sequence", Unit: "call", SessionID: "s1", EvidenceID: "e1", Index: 2, At: at, Detail: "rm -rf build"},
		{Pattern: "fixture/b", Check: "rebuilds", Unit: "session", SessionID: "s2", EvidenceID: "s2", At: at},
	}, findingsOf(run, "fixture/checks"))
	assert.Empty(t, findingsOf(&store.Run{}, "fixture/checks"))
}
