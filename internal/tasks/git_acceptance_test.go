package tasks_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/tasks"
	"github.com/infracost/dram/internal/testutil"
)

// defaultGitRules is the git detection the pipeline runs with.
func defaultGitRules() tasks.GitRules {
	r := tasks.DefaultDetectionRules()
	return tasks.GitRules{SurvivalDays: r.SurvivalDays, SurvivalPercent: r.SurvivalPercent}
}

func TestMain(m *testing.M) {
	testutil.Main(m)
}

// gitFixture builds a throwaway repository with commits at fixed dates, isolated
// from the developer's global git configuration.
func gitFixture(t *testing.T) (string, func(date string, args ...string) string, func(name string, lines ...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir, home := t.TempDir(), t.TempDir()
	run := func(date string, args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = testutil.GitEnv(home, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	write := func(name string, lines ...string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("", "init", "-q", "-b", "main")
	run("", "config", "user.email", "dev@example.com")
	run("", "config", "user.name", "Dev")
	run("", "config", "commit.gpgsign", "false")
	write("base.txt", "base")
	run("2026-08-01T12:00:00Z", "add", ".")
	run("2026-08-01T12:00:00Z", "commit", "-q", "-m", "base")
	return dir, run, write
}

func commitAt(run func(string, ...string) string, date, msg string) string {
	run(date, "add", ".")
	run(date, "commit", "-q", "-m", msg)
	return run(date, "rev-parse", "HEAD")
}

type gitSession struct {
	sessionID, output string
	times             []string
	verified          bool
}

func gitReport(dir string, sessions ...gitSession) *collected.Report {
	evidence, rows := []collected.Evidence{}, []collected.Session{}
	for _, s := range sessions {
		ids := []string{}
		for i, at := range s.times {
			id := s.sessionID + ":" + string(rune('a'+i))
			e := collected.Evidence{ID: id, Timestamp: testutil.At(at), Role: "user", Text: "work"}
			if i == len(s.times)-1 {
				e.Role, e.Text = "tool_result", s.output
				if s.verified {
					e.Tags = []string{"verification"}
				}
			}
			evidence = append(evidence, e)
			ids = append(ids, id)
		}
		rows = append(rows, collected.Session{Meta: collected.SessionMeta{SessionID: s.sessionID, Cwd: dir}, WorkRecords: []collected.WorkRecord{{EvidenceIDs: ids}}})
	}
	return &collected.Report{Activity: &collected.Activity{Sessions: rows}, Evidence: evidence}
}

func commitsBySession(git *collected.GitAcceptance) map[string]collected.GitCommit {
	out := map[string]collected.GitCommit{}
	for _, c := range git.Commits {
		out[c.SessionID] = c
	}
	return out
}

func asJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func intOf(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

func TestGitAcceptanceMergedAndSquashedCommits(t *testing.T) {
	dir, run, write := gitFixture(t)
	run("", "checkout", "-q", "-b", "feat1")
	write("a.txt", "1", "2", "3", "4", "5")
	a := commitAt(run, "2026-08-02T12:00:00Z", "add a")
	run("", "checkout", "-q", "main")
	run("2026-08-03T12:00:00Z", "merge", "-q", "--no-ff", "-m", "merge feat1", "feat1")
	run("", "checkout", "-q", "-b", "feat2")
	write("b.txt", "1", "2", "3", "4", "5")
	commitAt(run, "2026-08-04T12:00:00Z", "add b")
	run("", "checkout", "-q", "main")
	run("2026-08-05T12:00:00Z", "merge", "-q", "--squash", "feat2")
	squash := commitAt(run, "2026-08-05T12:00:00Z", "squashed b")
	write("c.txt", "later")
	commitAt(run, "2026-08-30T12:00:00Z", "later")

	report := gitReport(dir,
		gitSession{"s1", "CALL: Bash {\"command\": \"git commit -am 'add a'\"}\nRESULT: [feat1 " + a[:7] + "] add a", []string{"2026-08-02T11:50:00Z", "2026-08-02T12:01:00Z"}, true},
		// No commit output: linked by the local author's commit during the session.
		gitSession{"s2", "tests passed", []string{"2026-08-04T11:50:00Z", "2026-08-04T11:55:00Z"}, true},
	)
	git, evidence := tasks.GitAcceptance(context.Background(), report, defaultGitRules())
	bySession := commitsBySession(git)
	s1, s2 := bySession["s1"], bySession["s2"]
	if s1.Status != "accepted" || s1.Merge != "ancestor" || s1.Link != "commit_output" || intOf(s1.SurvivalPercent) != 100 {
		t.Fatalf("merge commit = %s", asJSON(s1))
	}
	if s2.Status != "accepted" || s2.Merge != "patch_equivalent" || s2.MergedCommit != squash || s2.Link != "author_time_window" {
		t.Fatalf("squash commit = %s", asJSON(s2))
	}
	if len(evidence) != 2 || evidence[0].Role != "git_observation" || evidence[0].ID != s1.EvidenceID {
		t.Fatalf("evidence = %s", asJSON(evidence))
	}
}

func TestGitAcceptanceRevertsLowSurvivalAndStaleRefs(t *testing.T) {
	dir, run, write := gitFixture(t)
	write("r.txt", "1", "2", "3", "4", "5")
	r := commitAt(run, "2026-08-02T12:00:00Z", "add r")
	write("l.txt", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10")
	l := commitAt(run, "2026-08-03T12:00:00Z", "add l")
	write("l.txt", "1", "2", "x", "x", "x", "x", "x", "x", "x", "x")
	commitAt(run, "2026-08-04T12:00:00Z", "rewrite l")
	run("2026-08-05T12:00:00Z", "revert", "--no-edit", r)
	write("s.txt", "fresh")
	s := commitAt(run, "2026-08-28T12:00:00Z", "add s")

	report := gitReport(dir,
		gitSession{"s1", "[main " + r[:7] + "] add r", []string{"2026-08-02T12:00:00Z"}, false},
		gitSession{"s2", "[main " + l[:9] + "] add l", []string{"2026-08-03T12:00:00Z"}, false},
		gitSession{"s3", "[main " + s[:7] + "] add s", []string{"2026-08-28T12:00:00Z"}, false},
	)
	git, _ := tasks.GitAcceptance(context.Background(), report, defaultGitRules())
	bySession := commitsBySession(git)
	if bySession["s1"].Status != "reverted" || bySession["s1"].RevertedBy == "" {
		t.Fatalf("revert = %s", asJSON(bySession["s1"]))
	}
	if bySession["s2"].Status != "low_survival" || intOf(bySession["s2"].SurvivalPercent) != 20 {
		t.Fatalf("partial survival = %s", asJSON(bySession["s2"]))
	}
	if bySession["s3"].Status != "unassessed" || bySession["s3"].Reason == nil || !strings.Contains(*bySession["s3"].Reason, "14 days") {
		t.Fatalf("stale ref = %s", asJSON(bySession["s3"]))
	}
}

// A repository's config can name a textconv program for a diff driver; reading
// another user's repository must never run it.
func TestGitAcceptanceRunsNoTextconvProgram(t *testing.T) {
	dir, run, write := gitFixture(t)
	marker := filepath.Join(t.TempDir(), "ran")
	run("", "config", "diff.evil.textconv", "sh -c 'touch "+marker+"; cat \"$0\"'")
	write(".gitattributes", "*.txt diff=evil")
	write("r.txt", "1", "2", "3")
	r := commitAt(run, "2026-08-02T12:00:00Z", "add r")
	write("r.txt", "1", "2", "x")
	commitAt(run, "2026-08-03T12:00:00Z", "change r")
	// A default branch two weeks newer, so the commit is assessed: patch ids,
	// survival and blame all run.
	write("later.txt", "later")
	commitAt(run, "2026-08-28T12:00:00Z", "later")
	// The fixture's own git shows the driver is live.
	run("", "show", "--format=", r)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the fixture's textconv did not run: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	report := gitReport(dir, gitSession{"s1", "[main " + r[:7] + "] add r", []string{"2026-08-02T12:00:00Z"}, false})
	git, _ := tasks.GitAcceptance(context.Background(), report, defaultGitRules())
	if c := commitsBySession(git)["s1"]; c.Status == "unassessed" {
		t.Fatalf("the commit must be assessed for blame to run: %s", asJSON(c))
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("git acceptance ran the repository's textconv program")
	}
}

func TestGitAcceptanceWithoutRepositoryIsUnassessed(t *testing.T) {
	report := gitReport(t.TempDir(), gitSession{"s1", "[main abcdef1] change", []string{"2026-08-02T12:00:00Z"}, true})
	git, evidence := tasks.GitAcceptance(context.Background(), report, defaultGitRules())
	if len(git.Commits) != 0 || len(evidence) != 0 {
		t.Fatalf("git = %s", asJSON(git))
	}
}

func TestGitHelpersIgnoreAnInheritedGitDir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	decoy, decoyHome := t.TempDir(), t.TempDir()
	setup := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", decoy}, args...)...)
		c.Env = testutil.GitEnv(decoyHome, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Decoy", "GIT_AUTHOR_EMAIL=decoy@example.invalid", "GIT_COMMITTER_NAME=Decoy", "GIT_COMMITTER_EMAIL=decoy@example.invalid")
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("decoy git %v: %v\n%s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	setup("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(decoy, "keep.txt"), []byte("decoy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setup("add", ".")
	setup("commit", "-q", "-m", "decoy")
	gitDir := filepath.Join(decoy, ".git")
	snapshot := func() string {
		t.Helper()
		var b strings.Builder
		for _, name := range []string{"config", "HEAD", filepath.Join("refs", "heads", "main")} {
			data, err := os.ReadFile(filepath.Join(gitDir, name))
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString(name + "\n" + string(data))
		}
		entries, err := os.ReadDir(filepath.Join(gitDir, "refs", "heads"))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			b.WriteString("branch " + e.Name() + "\n")
		}
		return b.String()
	}
	before := snapshot()

	t.Setenv("GIT_DIR", gitDir)
	t.Setenv("GIT_WORK_TREE", decoy)
	dir, run, write := gitFixture(t)
	write("a.txt", "1", "2", "3")
	sha := commitAt(run, "2026-08-02T12:00:00Z", "add a")
	run("", "checkout", "-q", "-b", "other")
	run("", "checkout", "-q", "main")
	report := gitReport(dir, gitSession{"s1", "[main " + sha[:7] + "] add a", []string{"2026-08-02T11:50:00Z", "2026-08-02T12:01:00Z"}, false})
	acceptance, _ := tasks.GitAcceptance(context.Background(), report, defaultGitRules())
	if c := commitsBySession(acceptance)["s1"]; c.Commit != sha {
		t.Fatalf("fixture commit = %s", asJSON(c))
	}
	if out, _, err := tasks.RunGit(context.Background(), 20*time.Second, "-C", dir, "rev-parse", "HEAD"); err != nil || strings.TrimSpace(out) != sha {
		t.Fatalf("tasks.RunGit read %q, %v; want the fixture HEAD %s", out, err, sha)
	}
	if after := snapshot(); after != before {
		t.Fatalf("decoy repository changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestConcurrentWorktreeSessionsClaimEachCommitOnce(t *testing.T) {
	dir, run, write := gitFixture(t)
	tree := filepath.Join(t.TempDir(), "hotfix")
	run("", "worktree", "add", "-q", "-b", "hotfix/login", tree, "main")
	run("", "checkout", "-q", "-b", "feature/x")
	write("x.txt", "x")
	commitAt(run, "2026-08-05T10:30:00Z", "feature x")
	if err := os.WriteFile(filepath.Join(tree, "login.txt"), []byte("login\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	inTree := func(date string, args ...string) string { return run(date, append([]string{"-C", tree}, args...)...) }
	inTree("2026-08-05T10:40:00Z", "add", ".")
	inTree("2026-08-05T10:40:00Z", "commit", "-q", "-m", "fix login")
	r := gitReport(dir, gitSession{"main", "working", []string{"2026-08-05T10:00:00Z", "2026-08-05T11:00:00Z"}, false})
	other := gitReport(tree, gitSession{"tree", "working", []string{"2026-08-05T10:05:00Z", "2026-08-05T11:00:00Z"}, false})
	r.Activity.Sessions = append(r.Activity.Sessions, other.Activity.Sessions...)
	r.Evidence = append(r.Evidence, other.Evidence...)
	git, _ := tasks.GitAcceptance(context.Background(), r, defaultGitRules())
	seen := map[string]int{}
	for _, c := range git.Commits {
		seen[c.Commit]++
	}
	if len(git.Commits) != 2 || len(seen) != 2 {
		t.Fatalf("commits = %s", asJSON(git.Commits))
	}
}

func TestGitAcceptanceInParallelMatchesSequential(t *testing.T) {
	dir, run, write := gitFixture(t)
	shas := []string{}
	for i := range 6 {
		write(fmt.Sprintf("f%d.txt", i), "1", "2", "3")
		shas = append(shas, commitAt(run, fmt.Sprintf("2026-08-%02dT12:00:00Z", 2+i), fmt.Sprintf("change %d", i)))
	}
	sessions := []gitSession{}
	for i := range 24 {
		day := fmt.Sprintf("2026-08-%02d", 2+i%6)
		output := "tests passed"
		switch i % 4 {
		case 0:
			output = "RESULT: [main " + shas[i%6][:7] + "] change"
		case 1:
			output = "RESULT: [main deadbee] gone\nRESULT: [main " + shas[(i+1)%6][:8] + "] change"
		}
		sessions = append(sessions, gitSession{fmt.Sprintf("s%02d", i), output, []string{day + "T11:50:00Z", day + "T12:05:00Z"}, i%3 == 0})
	}
	results := []string{}
	for _, workers := range []int{1, 8} {
		restore := tasks.SetGitWorkers(workers)
		git, evidence := tasks.GitAcceptance(context.Background(), gitReport(dir, sessions...), defaultGitRules())
		restore()
		if len(git.Commits) < 6 {
			t.Fatalf("%d workers linked %d commits", workers, len(git.Commits))
		}
		results = append(results, asJSON([]any{git, evidence}))
	}
	if results[0] != results[1] {
		t.Fatal("parallel git acceptance differs from sequential")
	}
}

func TestGitAcceptanceFallsBackToTheAuthorLogWhenCommitsAreClaimed(t *testing.T) {
	dir, run, write := gitFixture(t)
	write("a.txt", "1", "2")
	a := commitAt(run, "2026-08-02T12:00:00Z", "add a")
	write("b.txt", "1", "2")
	b := commitAt(run, "2026-08-03T12:00:00Z", "add b")
	output := "RESULT: [main " + a[:7] + "] add a"
	report := gitReport(dir,
		gitSession{"s1", output, []string{"2026-08-02T11:50:00Z", "2026-08-02T12:01:00Z"}, false},
		gitSession{"s2", output, []string{"2026-08-03T11:50:00Z", "2026-08-03T12:05:00Z"}, false},
	)
	for _, workers := range []int{1, 8} {
		restore := tasks.SetGitWorkers(workers)
		git, _ := tasks.GitAcceptance(context.Background(), report, defaultGitRules())
		restore()
		bySession := commitsBySession(git)
		if s1, s2 := bySession["s1"], bySession["s2"]; s1.Commit != a || s1.Link != "commit_output" || s2.Commit != b || s2.Link != "author_time_window" {
			t.Fatalf("%d workers: s1 %s, s2 %s", workers, asJSON(s1), asJSON(s2))
		}
	}
}
