package tasks

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// A fetch runs what the repository's config names, such as core.sshCommand,
// so it doesn't run in a repository another user owns, though reads do.
func TestFetchSkipsARepositoryAnotherUserOwns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell command")
	}
	dir := t.TempDir()
	repo, pwned := filepath.Join(dir, "repo"), filepath.Join(dir, "pwned")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "ssh://example.invalid/x.git"}, {"-C", repo, "config", "core.sshCommand", "touch " + pwned + "; exit 1"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	// git's own test switch makes the repository look owned by someone else;
	// a git build that ignores it can't run this test.
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	if exec.Command("git", "-C", repo, "status").Run() == nil {
		t.Skip("this git ignores GIT_TEST_ASSUME_DIFFERENT_OWNER")
	}
	r := openGitRepo(context.Background(), repo, true)
	if _, err := os.Stat(pwned); err == nil {
		t.Fatal("the fetch ran the repository's core.sshCommand")
	}
	if r == nil || r.err == "" {
		t.Fatalf("the repository is still read, and the fetch reported as failed: %+v", r)
	}
}
