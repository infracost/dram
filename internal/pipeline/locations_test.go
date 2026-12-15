package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/sessions"
)

func TestSavedLocationsAreTheOnlyOnesRead(t *testing.T) {
	base := fsutil.Absolute(t.TempDir())
	home := filepath.Join(base, "sandbox-home")
	custom := filepath.Join(base, "custom-codex")
	for _, path := range []string{filepath.Join(home, ".claude", "projects", "a.jsonl"), filepath.Join(home, ".claude-work", "projects", "b.jsonl"), filepath.Join(custom, "sessions", "c.jsonl")} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(base, "excluded-claude"))
	t.Setenv("CODEX_HOME", filepath.Join(base, "excluded-codex"))
	inventory, files := sessions.Discover(map[string][]string{"claude": {filepath.Join(home, ".claude"), filepath.Join(home, ".claude-work")}, "codex": {custom}})
	if len(files) != 3 {
		t.Fatal(files)
	}
	for _, r := range inventory {
		if root := r.Root; !fsutil.Inside(root, home) && root != custom {
			t.Fatal("an unsaved location was read", r)
		}
	}
}
