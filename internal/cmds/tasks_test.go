package cmds_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/infracost/dram/internal/testutil"
)

func (ws *workspace) buildTaskRepos(t *testing.T) {
	t.Helper()
	for _, dir := range []string{ws.repoA, ws.repoB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		ws.git(t, dir, "2026-09-01T09:00:00Z", "init", "-q", "-b", "main")
		ws.git(t, dir, "2026-09-01T09:00:00Z", "config", "user.email", "fixture@example.invalid")
		ws.git(t, dir, "2026-09-01T09:00:00Z", "config", "user.name", "Fixture Author")
	}
	ws.commit(t, ws.repoA, "2026-09-01T09:00:00Z", "uploader.go", "package export\n", "Initial uploader")
	ws.git(t, ws.repoA, "2026-09-01T09:00:00Z", "remote", "add", "origin", "https://github.com/acme/repo-a.git")
	ws.git(t, ws.repoA, "2026-09-07T09:00:00Z", "checkout", "-q", "-b", "feature/export-retry")
	ws.shas["SHA_R1"] = ws.commit(t, ws.repoA, "2026-09-07T09:05:00Z", "retry.go", "package export\n\nconst retries = 3\n\nfunc backoff(n int) int { return 1 << n }\n", "Add export retry")
	ws.git(t, ws.repoA, "2026-09-07T09:05:00Z", "branch", "backup/export-retry")
	ws.git(t, ws.repoA, "2026-09-08T10:00:00Z", "checkout", "-q", "main")
	ws.commit(t, ws.repoA, "2026-09-08T10:00:00Z", "other.go", "package export\n\nconst region = \"eu\"\n", "Unrelated change")
	ws.git(t, ws.repoA, "2026-09-09T14:05:00Z", "checkout", "-q", "feature/export-retry")
	ws.git(t, ws.repoA, "2026-09-09T14:05:00Z", "rebase", "-q", "main")
	ws.shas["SHA_R2"] = ws.git(t, ws.repoA, "2026-09-09T14:05:00Z", "rev-parse", "HEAD")
	ws.git(t, ws.repoA, "2026-09-09T15:00:00Z", "checkout", "-q", "main")
	ws.git(t, ws.repoA, "2026-09-09T15:00:00Z", "merge", "-q", "--squash", "feature/export-retry")
	ws.git(t, ws.repoA, "2026-09-09T15:00:00Z", "commit", "-q", "-m", "Export retry (#7)")
	ws.commit(t, ws.repoA, "2026-09-30T09:00:00Z", "later.go", "package export\n", "Later work")
	ws.commit(t, ws.repoB, "2026-09-01T09:00:00Z", "alerts.go", "package alerts\n", "Initial alerts")
}

func TestTasksGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixtures use unix paths and a shell git wrapper")
	}
	ws := newWorkspaceFor(t, filepath.Join("testdata", "tasks"), (*workspace).buildTaskRepos)
	time.Local = time.FixedZone("UTC+2", 2*3600)
	window := []string{"--since", "2026-09-01T00:00:00Z", "--until", "2026-09-14T00:00:00Z"}
	out := ws.run(t, append([]string{"run", "--json"}, window...)...)
	testutil.Golden(t, filepath.Join("testdata", "tasks.json"), ws.scrub(out))
	if _, err := os.Stat(ws.marker); err == nil {
		b, _ := os.ReadFile(ws.marker)
		t.Fatalf("an agent binary was executed: %s", b)
	}
}
