package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/testutil"
)

// scopeFixture writes three Claude sessions: two in unrelated project
// directories and one that records no cwd at all.
func scopeFixture(t *testing.T) (base, projectA, projectB string, cfg config.RunConfig) {
	t.Helper()
	base = fsutil.Absolute(t.TempDir())
	projectA, projectB = filepath.Join(base, "work", "api"), filepath.Join(base, "personal", "game")
	history := filepath.Join(base, "claude")
	sessions := map[string]string{
		"a.jsonl":     `{"type":"user","uuid":"a1","sessionId":"a","cwd":"` + projectA + `","timestamp":"2026-09-02T00:00:00Z","message":{"role":"user","content":"Fix the API"}}`,
		"b.jsonl":     `{"type":"user","uuid":"b1","sessionId":"b","cwd":"` + projectB + `","timestamp":"2026-09-02T00:00:00Z","message":{"role":"user","content":"Add a level"}}`,
		"nocwd.jsonl": `{"type":"user","uuid":"c1","sessionId":"c","timestamp":"2026-09-02T00:00:00Z","message":{"role":"user","content":"Explain closures"}}`,
	}
	for _, dir := range []string{projectA, projectB, filepath.Join(history, "projects", "p")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, line := range sessions {
		if err := os.WriteFile(filepath.Join(history, "projects", "p", name), []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg = testConfig(map[string][]string{"claude": {history}})
	cfg.Start, cfg.End = stamp("2026-09-01T00:00:00Z"), stamp("2026-09-08T00:00:00Z")
	return
}

func TestSystemScopeIncludesEverySession(t *testing.T) {
	_, _, _, config := scopeFixture(t)
	c, err := collect(context.Background(), config, parseCache{})
	if err != nil {
		t.Fatal(err)
	}
	a := testutil.ToMap(c.report().Activity)
	if n := len(c.report().Activity.Sessions); n != 3 {
		t.Fatalf("sessions = %d, want 3 (two projects plus one without cwd)", n)
	}
	if _, ok := a["scope"]; ok || a["workspace"] != nil {
		t.Fatal(a["scope"], a["workspace"])
	}
	if _, ok := a["artifacts"]; ok {
		t.Fatal("unused git inventory still emitted")
	}
}

func TestWorkspaceFilterStillFilters(t *testing.T) {
	_, projectA, _, config := scopeFixture(t)
	config.Workspace = projectA
	c, err := collect(context.Background(), config, parseCache{})
	if err != nil {
		t.Fatal(err)
	}
	a := c.report().Activity
	if n := len(a.Sessions); n != 1 {
		t.Fatalf("sessions = %d, want 1", n)
	}
	if a.Workspace != projectA || a.Diagnostics.OutOfScopeFiles != 2 {
		t.Fatal(a.Workspace, a.Diagnostics.OutOfScopeFiles)
	}
}
