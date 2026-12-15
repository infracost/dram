package cmds

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunThenReportReadsOnlyTheSavedRun(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "personal report")
	history := codexFixture(t, dir)
	t.Setenv("PATH", t.TempDir())
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	if _, err := execute(t, state, "report"); err == nil || !strings.Contains(err.Error(), "run dram run") {
		t.Fatalf("report before any run: %v", err)
	}
	var ran store.Run
	require.NoError(t, json.Unmarshal([]byte(mustExecute(t, state, "run", "--json", "--workspace", dir, "--days", "30")), &ran))
	require.NoError(t, os.RemoveAll(history))
	var saved store.Run
	require.NoError(t, json.Unmarshal([]byte(mustExecute(t, state, "report", "--json")), &saved))
	assert.Equal(t, ran.ID, saved.ID, "report read the logs again instead of the saved run")
	assert.Equal(t, 1, saved.Sessions)
}

func TestRunReadsSourceLocationSettings(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "sandbox-home")
	codex := filepath.Join(base, "custom-codex")
	_ = os.MkdirAll(filepath.Join(home, ".claude", "projects"), 0o700)
	_ = os.MkdirAll(filepath.Join(codex, "sessions"), 0o700)
	row := map[string]any{"type": "session_meta", "payload": map[string]any{"id": "sandbox-session", "cwd": base}}
	raw, _ := json.Marshal(row)
	raw = append(raw, '\n')
	raw = append(raw, []byte(`{"type":"response_item","timestamp":"2026-09-01T00:00:00Z","payload":{"type":"message","role":"user","content":[{"text":"check the plan"}]}}`+"\n")...)
	_ = os.WriteFile(filepath.Join(codex, "sessions", "s.jsonl"), raw, 0o600)
	claude := map[string]any{"type": "assistant", "timestamp": "2026-09-01T00:00:00Z", "cwd": base, "sessionId": "claude-sandbox", "message": map[string]any{"role": "assistant", "id": "c", "usage": map[string]any{"input_tokens": 10, "output_tokens": 1}, "content": []any{map[string]any{"type": "text", "text": "fixture check"}}}}
	raw, _ = json.Marshal(claude)
	_ = os.WriteFile(filepath.Join(home, ".claude", "projects", "s.jsonl"), append(raw, '\n'), 0o600)
	state := filepath.Join(base, "state")
	mustExecute(t, state, "config", "set", "agents.claude.locations", filepath.Join(home, ".claude"))
	mustExecute(t, state, "config", "set", "agents.codex.locations", codex)
	var ran store.Run
	out := mustExecute(t, state, "run", "--json", "--workspace", base, "--since", "2026-08-25")
	require.NoError(t, json.Unmarshal([]byte(out), &ran))
	assert.Equal(t, 2, ran.Sessions, "a run reads every configured location")
}

func TestRunPreviewCallsNoModelAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	catalogtest.Seed(t, state)
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	before, _ := os.ReadFile(filepath.Join(state, config.SettingsFile))
	entries := func() int { e, _ := os.ReadDir(state); return len(e) }
	n := entries()
	t.Setenv("PATH", t.TempDir())
	out := mustExecute(t, state, "run", "--preview", "--json", "--days", "30")
	var plan preview
	require.NoError(t, json.Unmarshal([]byte(out), &plan), out)
	assert.Equal(t, 1, plan.Sessions)
	assert.NotEmpty(t, plan.Packs, "a preview lists the installed packs")
	after, _ := os.ReadFile(filepath.Join(state, config.SettingsFile))
	if !bytes.Equal(before, after) || entries() != n {
		t.Fatal("preview wrote state")
	}
}

func TestRunPreviewSaysWhenItReadsOneFolder(t *testing.T) {
	dir := t.TempDir()
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	t.Setenv("PATH", t.TempDir())
	// A long temp path wraps mid-path in the card, so compare without spaces.
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	out := squash(mustExecute(t, state, "run", "--preview", "--days", "30", "--workspace", dir))
	if !strings.Contains(out, squash("Only sessions under "+fsutil.Absolute(dir)+" are reviewed")) || !strings.Contains(out, squash("run without --workspace")) {
		t.Fatal(out)
	}
}

// run with no window flag reads the days setting: plain run and --days 7
// cover the same seven days, and changing the setting changes the window.
func TestRunWindowComesFromTheDaysSetting(t *testing.T) {
	dir := t.TempDir()
	history := filepath.Join(dir, "history", "sessions")
	if err := os.MkdirAll(history, 0o700); err != nil {
		t.Fatal(err)
	}
	for day := 1; day <= 20; day++ {
		at := fmt.Sprintf("2026-09-%02dT10:00:00Z", day)
		row := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"d-%d","cwd":%q}}
{"type":"response_item","timestamp":%q,"payload":{"type":"message","role":"user","content":[{"text":"day %d"}]}}
`, day, dir, at, day)
		if err := os.WriteFile(filepath.Join(history, fmt.Sprintf("d-%d.jsonl", day)), []byte(row), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(dir, "state")
	mustExecute(t, state, "config", "set", "agents.codex.locations", filepath.Dir(history))
	window := func(args ...string) collectedWindow {
		var p preview
		if err := json.Unmarshal([]byte(mustExecute(t, state, append([]string{"run", "--preview", "--json"}, args...)...)), &p); err != nil {
			t.Fatal(err)
		}
		return collectedWindow{p.Window.Start, p.Window.End}
	}
	plain, seven := window(), window("--days", "7")
	if plain != seven {
		t.Fatalf("run %v and run --days 7 %v differ", plain, seven)
	}
	if !plain.Start.Equal(plain.End.Add(-7*24*time.Hour).Truncate(24*time.Hour)) || plain.End.UTC().Format(time.DateOnly) != "2026-09-20" {
		t.Fatalf("default window %v does not start at the UTC midnight seven days before the newest activity", plain)
	}
	var ran store.Run
	if err := json.Unmarshal([]byte(mustExecute(t, state, "run", "--json")), &ran); err != nil {
		t.Fatal(err)
	}
	if !ran.Window.Start.Equal(plain.Start) {
		t.Fatalf("run window %v, run --preview %v", ran.Window, plain)
	}
	mustExecute(t, state, "config", "set", "days", "3")
	if w := window(); !w.Start.Equal(w.End.Add(-3 * 24 * time.Hour).Truncate(24 * time.Hour)) {
		t.Fatalf("days 3 gave %v", w)
	}
}

// collectedWindow is a comparable window, for comparing two previews.
type collectedWindow struct{ Start, End time.Time }

// A working pack is loaded beside the installed ones, stamped local with its
// directory, and a --no-save run leaves nothing for report to read.
func TestRunWithALocalPackAndNoSave(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	history := codexFixture(t, dir)
	t.Setenv("PATH", t.TempDir())
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	local, err := filepath.Abs(filepath.Join("..", "eval", "testdata", "fixture"))
	require.NoError(t, err)

	var got store.Run
	require.NoError(t, json.Unmarshal([]byte(mustExecute(t, state, "run", "--json", "--days", "30", "--local-pack", local, "--no-save")), &got))
	origins := map[string]store.Pack{}
	for _, p := range got.Packs {
		origins[p.ID] = p
	}
	require.Contains(t, origins, "fixture/checks")
	assert.Equal(t, "local", origins["fixture/checks"].Kind)
	assert.Equal(t, local, origins["fixture/checks"].Source)
	assert.Equal(t, "builtin", origins["infracost/iac"].Kind)

	_, err = execute(t, state, "report", "--json")
	assert.ErrorIs(t, err, errNoReport, "a --no-save run is never the latest")
}

// A saved run from a working pack becomes the latest, and the card names the
// pack as local.
func TestASavedLocalPackRunIsLabeledLocal(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	history := codexFixture(t, dir)
	t.Setenv("PATH", t.TempDir())
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	local := filepath.Join("..", "eval", "testdata", "fixture")

	mustExecute(t, state, "run", "--plain", "--days", "30", "--local-pack", local)
	out := mustExecute(t, state, "report")
	assert.Contains(t, out, "Local pack: fixture/checks (")
}

func TestRunRefusesALocalPackThatDoesNotLoad(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte("id: broken\n"), 0o600))
	_, err := execute(t, filepath.Join(t.TempDir(), "state"), "run", "--days", "30", "--local-pack", dir, "--no-save")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not match")
}

// The preview names a working pack as local, as the run's card does.
func TestPreviewLabelsALocalPack(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	history := codexFixture(t, dir)
	t.Setenv("PATH", t.TempDir())
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	out := mustExecute(t, state, "run", "--preview", "--no-color", "--days", "30", "--local-pack", filepath.Join("..", "eval", "testdata", "fixture"))
	assert.Contains(t, out, "fixture/checks 1.2.3 (local)")
	assert.Equal(t, 1, strings.Count(out, "(local)"), "built-in packs carry no label")
}

// A saved working-pack run becomes the latest; the next normal run replaces it
// with one from the installed packs alone.
func TestANormalRunAfterALocalPackRunRestoresTheInstalledPacks(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	history := codexFixture(t, dir)
	t.Setenv("PATH", t.TempDir())
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	mustExecute(t, state, "run", "--plain", "--days", "30", "--local-pack", filepath.Join("..", "eval", "testdata", "fixture"))
	mustExecute(t, state, "run", "--plain", "--days", "30")
	var got store.Run
	require.NoError(t, json.Unmarshal([]byte(mustExecute(t, state, "report", "--json")), &got))
	for _, p := range got.Packs {
		assert.NotEqual(t, "fixture/checks", p.ID)
		assert.Empty(t, p.Source)
	}
}
