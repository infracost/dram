package tasks_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/tasks"
)

func TestGitRepoNamesWorktreesAndSubdirectoriesAsOneRepository(t *testing.T) {
	dir, run, _ := gitFixture(t)
	sub := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(t.TempDir(), "wt-feature")
	run("", "worktree", "add", "-q", "-b", "feature/x", tree)
	run("", "update-ref", "refs/remotes/origin/develop", "HEAD")
	run("", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
	resolve := tasks.GitRepo(context.Background())
	want := resolve(dir)
	for _, cwd := range []string{sub, tree} {
		if got := resolve(cwd); got != want {
			t.Fatalf("%s resolved to %+v, want %+v", cwd, got, want)
		}
	}
	if want.Name != filepath.Base(dir) || want.DefaultBranch != "develop" || !strings.HasPrefix(want.ID, "root:") || want.Origin != "" {
		t.Fatalf("repository = %+v", want)
	}
	outside := t.TempDir()
	if got := resolve(outside); got.ID != "path:"+outside || got.Name != filepath.Base(outside) {
		t.Fatalf("a directory outside git = %+v", got)
	}
}

func TestGitRepoIdentityIgnoresWhereTheCheckoutLives(t *testing.T) {
	dir, run, _ := gitFixture(t)
	run("", "remote", "add", "origin", "git@github.com:Acme/API.git")
	before := tasks.GitRepo(context.Background())(dir)
	moved := filepath.Join(t.TempDir(), "elsewhere", filepath.Base(dir))
	if err := os.MkdirAll(filepath.Dir(moved), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	after := tasks.GitRepo(context.Background())(moved)
	if before.ID != "github.com/acme/api" || after.ID != before.ID || after.Origin != before.Origin {
		t.Fatalf("before %+v, after moving %+v", before, after)
	}
	other, otherRun, write := gitFixture(t)
	write("other.txt", "unrelated")
	otherRun("2026-08-01T12:00:00Z", "add", ".")
	otherRun("2026-08-01T12:00:00Z", "commit", "-q", "--amend", "-m", "unrelated root")
	if got := tasks.GitRepo(context.Background())(other); got.ID == before.ID || !strings.HasPrefix(got.ID, "root:") {
		t.Fatalf("an unrelated checkout = %+v", got)
	}
}
