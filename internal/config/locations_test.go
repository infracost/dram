package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/fsutil"
)

func TestSavedLocationsReplaceFoundOnesAndDeduplicate(t *testing.T) {
	home := fsutil.Absolute(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "env-codex"))
	if err := os.MkdirAll(filepath.Join(home, ".claude-work"), 0o700); err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, r := range HistoryRoots(nil) {
		found[r.Source+":"+r.Root] = r.Kind
	}
	if found["claude:"+filepath.Join(home, ".claude-work")] != "default" || found["codex:"+filepath.Join(home, "env-codex")] != "env" {
		t.Fatal(found)
	}
	work := filepath.Join(home, "work")
	roots := HistoryRoots(map[string][]string{"claude": {work, work}})
	if len(roots) != 1 || roots[0] != (HistoryRoot{"claude", work, "config"}) {
		t.Fatal(roots)
	}
}

func TestRunConfigRejectsAStateDirectoryInsideHistory(t *testing.T) {
	base := fsutil.Absolute(t.TempDir())
	history := filepath.Join(base, "history")
	c := RunConfig{Days: 7, Locations: map[string][]string{"codex": {history}}}
	if err := c.Validate(filepath.Join(base, "state")); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{history, filepath.Join(history, "state"), base} {
		if err := c.Validate(state); err == nil {
			t.Fatalf("state %s overlapping %s accepted", state, history)
		}
	}
	c.Workspace = filepath.Join(base, "absent")
	if err := c.Validate(filepath.Join(base, "state")); err == nil {
		t.Fatal("a missing workspace was accepted")
	}
}
