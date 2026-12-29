package cmds

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
)

func TestStatsPrintsJSONAndSavesOnlyItsCache(t *testing.T) {
	dir := t.TempDir()
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	before, _ := os.ReadDir(state)
	var s collected.Stats
	if err := json.Unmarshal([]byte(mustExecute(t, state, "stats", "--json", "--since", "2026-08-01")), &s); err != nil {
		t.Fatal(err)
	}
	if s.BySource["codex"].Sessions != 1 || s.Sessions != 1 {
		t.Fatalf("stats = %+v", s)
	}
	if after, _ := os.ReadDir(state); len(after) != len(before)+1 || !slices.ContainsFunc(after, func(e os.DirEntry) bool { return e.Name() == "cache" }) {
		t.Fatalf("stats changed the state directory: %v then %v", before, after)
	}
	if err := json.Unmarshal([]byte(mustExecute(t, state, "stats", "--json", "--since", "2026-08-01", "--until", "2026-08-31T23:59:59Z")), &s); err != nil || s.Sessions != 0 {
		t.Fatalf("usage after --until still counted: %v %+v", err, s)
	}
	for _, args := range [][]string{{"--until", "soon"}, {"--until", "2026-07-01"}} {
		if _, err := execute(t, state, append([]string{"stats", "--since", "2026-08-01"}, args...)...); err == nil || !strings.Contains(err.Error(), "--until") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, since := range []string{"last week", "2999-01-01"} {
		if _, err := execute(t, state, "stats", "--since", since); err == nil || !strings.Contains(err.Error(), "--since") {
			t.Fatalf("%s: %v", since, err)
		}
	}
}

func TestReportSummaryKeepsOnlyThePluginKeys(t *testing.T) {
	dir := t.TempDir()
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	mustExecute(t, state, "run", "--days", "30")
	var got map[string]any
	if err := json.Unmarshal([]byte(mustExecute(t, state, "report", "--json", "--summary")), &got); err != nil {
		t.Fatal(err)
	}
	keys := slices.Sorted(maps.Keys(got))
	if want := []string{"findings", "finished_at", "packs", "schema_version", "sessions", "window"}; !slices.Equal(keys, want) {
		t.Fatalf("summary keys %v, want %v", keys, want)
	}
}
