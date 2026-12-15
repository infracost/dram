package tasks

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

func TestRemoteOrgReadsHostAndOrg(t *testing.T) {
	for remote, want := range map[string]string{
		"https://github.com/infracost/dram.git":          "github.com/infracost",
		"https://user:token@GitHub.com/Infracost/cli-ai": "github.com/infracost",
		"http://github.example.com:8080/team/repo.git":   "github.example.com/team",
		"ssh://git@github.com/infracost/dram.git":        "github.com/infracost",
		"ssh://git@git.corp.example:2222/platform/tools": "git.corp.example/platform",
		"git@github.com:alistair/dotfiles.git":           "github.com/alistair",
		"git@gitlab.example.com:group/sub/repo.git":      "gitlab.example.com/group",
		"github.example.com:team/repo":                   "github.example.com/team",
		"https://dev.azure.com/acme/project/_git/repo\n": "dev.azure.com/acme",
		"/srv/git/repo.git":                              "",
		"../other-repo":                                  "",
		"file:///srv/git/repo.git":                       "",
		"":                                               "",
		"https://github.com/":                            "",
	} {
		if got := remoteOrg(remote); got != want {
			t.Errorf("%q: got %q, want %q", remote, got, want)
		}
	}
}

func TestPersonalPrefersFoldersThenOrgsThenNoRepo(t *testing.T) {
	r := WorkRules{Orgs: []string{"github.com/infracost", "acme"}, ExcludePaths: []string{"/home/me/code/infracost/side"}}
	for _, c := range []struct {
		cwd, org string
		want     bool
	}{
		{"/home/me/code/infracost/side/app", "github.com/infracost", true},
		{"/home/me/code/infracost/sidecar", "github.com/infracost", false},
		{"/home/me/code/cli", "github.com/infracost", false},
		{"/home/me/code/acme", "gitlab.example.com/acme", false},
		{"/home/me/code/dotfiles", "github.com/alistair", true},
		{"/tmp/scratch", "", false},
	} {
		if got := r.Personal(c.cwd, c.org); got != c.want {
			t.Errorf("%s %s: got %v", c.cwd, c.org, got)
		}
	}
	if !(WorkRules{NoRepoPersonal: true}).Personal("/tmp/scratch", "") {
		t.Fatal("sessions outside a repo stay work when set to personal")
	}
	if (WorkRules{}).Active() || (WorkRules{}).Personal("/anywhere", "github.com/alistair") {
		t.Fatal("empty rules exclude work")
	}
}

func TestWorkOrgsTakeAHostOnItsOwn(t *testing.T) {
	r := WorkRules{Orgs: []string{"gitlab.corp.example.com"}}
	if !r.WorkOrg("gitlab.corp.example.com/platform") || !r.WorkOrg("gitlab.corp.example.com/infra") {
		t.Fatal("a work host does not cover its orgs")
	}
	if r.WorkOrg("github.com/platform") || r.WorkOrg("gitlab.corp.example.com.evil/platform") {
		t.Fatal("a work host matched another host")
	}
}

func TestPersonalFoldersIgnoreCaseOnMacOSAndWindows(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("file systems here are case-sensitive")
	}
	root := t.TempDir()
	if !(WorkRules{ExcludePaths: []string{filepath.Join(root, "personal")}}).Personal(filepath.Join(root, "Personal", "blog"), "") {
		t.Fatal("an excluded folder written in another case is not excluded")
	}
}

func TestPersonalFoldersMatchThroughSymlinks(t *testing.T) {
	root := t.TempDir()
	side := filepath.Join(root, "side")
	if err := os.MkdirAll(filepath.Join(side, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(side, link); err != nil {
		t.Skip(err)
	}
	if !(WorkRules{ExcludePaths: []string{side}}).Personal(filepath.Join(link, "app"), "") {
		t.Fatal("a folder reached through a symlink is not excluded")
	}
	if !(WorkRules{ExcludePaths: []string{link}}).Personal(filepath.Join(side, "app"), "") {
		t.Fatal("an excluded symlink does not cover its target")
	}
}

func TestResolverReadsTheOriginOfTheEnclosingRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(repo, "none"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:Infracost/cli-ai.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	sub := filepath.Join(repo, "internal", "work")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	var r OrgResolver
	if got := r.Org(context.Background(), sub); got != "github.com/infracost" {
		t.Fatal(got)
	}
	if got := r.Org(context.Background(), t.TempDir()); got != "" {
		t.Fatal(got)
	}
	// A folder removed since the session, such as a worktree, belongs to
	// the repository it was in.
	if got := r.Org(context.Background(), filepath.Join(repo, ".claude", "worktrees", "gone")); got != "github.com/infracost" {
		t.Fatal(got)
	}
	if OrgLabel("github.com/infracost") != "infracost" || OrgLabel("gitlab.example.com/acme") != "gitlab.example.com/acme" || OrgLabel("") != NoRepo {
		t.Fatal("labels")
	}
}

func TestResolverIgnoresAnInheritedGitDir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := func(origin string) string {
		dir := t.TempDir()
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", origin}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatal(string(out))
			}
		}
		return dir
	}
	work := repo("https://github.com/infracost/x.git")
	personal := repo("https://github.com/personal/y.git")
	t.Setenv("GIT_DIR", filepath.Join(personal, ".git"))
	var r OrgResolver
	if got := r.Org(context.Background(), work); got != "github.com/infracost" {
		t.Fatal(got)
	}
}

func TestResolverKeepsTheOrgOfADeletedRepoBetweenRuns(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := filepath.Join(t.TempDir(), "repo")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "git@github.com:infracost/cli-ai.git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	file := filepath.Join(t.TempDir(), "work-orgs.json")
	first := OrgResolver{File: file}
	first.Resolve(context.Background(), []string{repo, repo, ""})
	if err := first.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	later := OrgResolver{File: file}
	if got := later.Org(context.Background(), repo); got != "github.com/infracost" {
		t.Fatal("a deleted repo lost its org:", got)
	}
}

func TestResolverAsksGitAgainAfterADay(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(t.TempDir(), "work-orgs.json")
	write := func(checked time.Time) {
		if err := fsutil.AtomicJSON(file, map[string]seenOrg{dir: {Org: "github.com/infracost", Checked: checked}}); err != nil {
			t.Fatal(err)
		}
	}
	write(time.Now().Add(-time.Hour))
	if got := (&OrgResolver{File: file}).Org(context.Background(), dir); got != "github.com/infracost" {
		t.Fatal("a fresh saved org was asked again:", got)
	}
	write(time.Now().Add(-2 * orgFresh))
	if got := (&OrgResolver{File: file}).Org(context.Background(), dir); got != "" {
		t.Fatal("a stale saved org was trusted for a folder outside any repo:", got)
	}
}

func TestResolverDoesNotSaveAnOrgGitGaveNoAnswerFor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	file := filepath.Join(t.TempDir(), "work-orgs.json")
	r := OrgResolver{File: file}
	r.Resolve(ctx, []string{t.TempDir()})
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("an unanswered lookup was saved")
	}
}
