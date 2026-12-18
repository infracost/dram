package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

func TestScanLocationsCountsRecentSessions(t *testing.T) {
	home := fsutil.Absolute(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("COPILOT_HOME", "")
	envRoot := filepath.Join(home, "elsewhere", "claude-x")
	t.Setenv("CLAUDE_CONFIG_DIR", envRoot)
	old := time.Now().Add(-40 * 24 * time.Hour)
	for path, stale := range map[string]bool{
		filepath.Join(home, ".claude", "projects", "p", "new.jsonl"):       false,
		filepath.Join(home, ".claude", "projects", "p", "old.jsonl"):       true,
		filepath.Join(home, ".claude-work", "projects", "p", "old.jsonl"):  true,
		filepath.Join(envRoot, "projects", "p", "new.jsonl"):               false,
		filepath.Join(home, ".codex", "sessions", "2026", "rollout.jsonl"): false,
	} {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, []byte("{}\n"), 0o600)
		if stale {
			_ = os.Chtimes(path, old, old)
		}
	}
	got := map[string]LocationActivity{}
	for _, l := range ScanLocations(nil) {
		got[l.Source+":"+l.Root] = l
	}
	if l := got["claude:"+filepath.Join(home, ".claude")]; l.Files != 2 || l.Recent != 1 || !l.Active() || l.EnvOnly {
		t.Fatalf("%+v", l)
	}
	if l := got["claude:"+filepath.Join(home, ".claude-work")]; l.Files != 1 || l.Active() {
		t.Fatalf("%+v", l)
	}
	if l := got["claude:"+envRoot]; !l.EnvOnly || l.Recent != 1 {
		t.Fatalf("env-only root: %+v", l)
	}
	if l := got["codex:"+filepath.Join(home, ".codex")]; l.Recent != 1 {
		t.Fatalf("%+v", l)
	}
	saved := ScanLocations(map[string][]string{"claude": {envRoot}})
	for _, l := range saved {
		if l.Root == envRoot && l.EnvOnly {
			t.Fatal("saved root still reported as env-only")
		}
	}
}
