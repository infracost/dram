package tasks_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/tasks"
	"github.com/infracost/dram/internal/testutil"
)

func TestReadsIgnoreOwnershipAndRepositoryPrograms(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir, home := t.TempDir(), t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = testutil.GitEnv(home, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	run("init", "-q", "-b", "main")
	marker := filepath.Join(t.TempDir(), "ran")
	run("config", "core.fsmonitor", "touch "+marker)
	if out, _, err := tasks.RunGit(context.Background(), 20*time.Second, "-C", dir, "config", "safe.directory"); err != nil || strings.TrimSpace(out) != "*" {
		t.Fatalf("safe.directory override = %q, %v", out, err)
	}
	if _, _, err := tasks.RunGit(context.Background(), 20*time.Second, "-C", dir, "status", "--porcelain"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("repository fsmonitor program ran")
	}
}

func TestNormalizeRemote(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:Acme/api.git":             "github.com/acme/api",
		"https://github.com/acme/api":             "github.com/acme/api",
		"https://user:tok@github.com/acme/api/":   "github.com/acme/api",
		"ssh://git@gitlab.example.com:2222/g/s/p": "gitlab.example.com/g/s/p",
		"/srv/git/api.git":                        "",
		"file:///srv/git/api.git":                 "",
		"../api.git":                              "",
	} {
		if got := tasks.NormalizeRemote(in); got != want {
			t.Errorf("%s = %q, want %q", in, got, want)
		}
	}
}
