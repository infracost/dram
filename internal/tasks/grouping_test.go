package tasks

import (
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
)

func at(day, hour int) time.Time { return time.Date(2026, 9, day, hour, 0, 0, 0, time.UTC) }

func sess(id string, start time.Time, prompts ...string) session {
	return withRefs(session{SessionID: id, SourceSessionID: "claude:" + id, Repo: "github.com/acme/repo-a", Origin: "github.com/acme/repo-a", RepoName: "repo-a", Start: start, End: start.Add(30 * time.Minute), Prompts: prompts})
}

func with(s session, change func(*session)) session {
	change(&s)
	return withRefs(s)
}

func withRefs(s session) session {
	events := make([]*collected.Evidence, len(s.Prompts))
	for i, p := range s.Prompts {
		events[i] = &collected.Evidence{Role: "user", Text: p, Timestamp: s.Start}
	}
	s.Refs = scanRefs(s, events)
	return s
}

func onBranch(b ...string) func(*session) { return func(s *session) { s.Branches = b } }

func inRepo(name string) func(*session) {
	return func(s *session) {
		s.Repo, s.Origin, s.RepoName = "github.com/acme/"+name, "github.com/acme/"+name, name
	}
}

func lasting(d time.Duration) func(*session) { return func(s *session) { s.End = s.Start.Add(d) } }

func automated(s *session) { s.Unattended = true }

func partition(in []session, groups []grouping) []string {
	out := []string{}
	for _, g := range groups {
		ids := []string{}
		for _, m := range g.Members {
			ids = append(ids, in[m.Index].SessionID)
		}
		slices.Sort(ids)
		out = append(out, g.Signal+":"+strings.Join(ids, ","))
	}
	slices.Sort(out)
	return out
}

func singles(ids ...string) []string {
	out := []string{}
	for _, id := range ids {
		out = append(out, "single:"+id)
	}
	return out
}

func TestGroupingRules(t *testing.T) {
	shared := []session{}
	for i, b := range []string{"main", "master", "trunk", "default", "HEAD", "develop", "dev", "staging", "stage", "release", "release/1.2", "prod", "production", "integration"} {
		shared = append(shared,
			with(sess(b+"-1", at(1+i, 9), "First "+b+" request"), onBranch(b)),
			with(sess(b+"-2", at(1+i, 14), "Unrelated "+b+" change"), onBranch(b)))
	}
	sharedWant := []string{}
	for _, s := range shared {
		sharedWant = append(sharedWant, "single:"+s.SessionID)
	}
	slices.Sort(sharedWant)
	cases := []struct {
		name string
		in   []session
		want []string
	}{
		{"same branch within three days", []session{
			with(sess("a", at(7, 9), "Add a limit option to the parser"), onBranch("feature/limits")),
			with(sess("b", at(9, 15), "Rename the helper and update docs"), onBranch("main", "feature/limits")),
			with(sess("c", at(12, 9), "Polish the limit error message"), onBranch("feature/limits")),
		}, []string{"branch:a,b,c"}},
		{"a branch name reused after three days starts a new task", []session{
			with(sess("a", at(8, 9), "Fix the flaky billing tests"), onBranch("fix-tests")),
			with(sess("b", at(29, 9), "Make the e2e suite stop timing out"), onBranch("fix-tests")),
		}, singles("a", "b")},
		{"same branch name in another repo", []session{
			with(sess("a", at(7, 9), "Add a limit option to the parser"), onBranch("feature/limits")),
			with(with(sess("b", at(7, 10), "Write release notes for the export"), onBranch("feature/limits")), inRepo("repo-b")),
		}, singles("a", "b")},
		{"shared branches never group", shared, sharedWant},
		{"the repository's own default branch never groups", []session{
			with(sess("a", at(7, 9), "Fix the flaky retry test"), func(s *session) { s.Branches, s.DefaultBranch = []string{"next"}, "next" }),
			with(sess("b", at(8, 9), "Draft the quarterly summary"), func(s *session) { s.Branches, s.DefaultBranch = []string{"next"}, "next" }),
		}, singles("a", "b")},
		{"a PR mentioned later", []session{
			with(sess("a", at(1, 9), "Open a pull request for the parser limits"), onBranch("main")),
			sess("b", at(2, 11), "Address the review comments on https://github.com/acme/repo-a/pull/42"),
			sess("c", at(3, 9), "PR #42 has a failing check, look at it"),
			sess("d", at(3, 12), "Compare PR 42 with PR 43 and pick one"),
			sess("e", at(4, 12), "Port https://github.com/acme/other/pull/42 to this repo"),
			with(sess("f", at(4, 13), "PR #42 needs the same fix here"), inRepo("repo-b")),
			sess("g", at(20, 9), "PR #42 again"),
		}, []string{"pr:b,c", "single:a", "single:d", "single:e", "single:f", "single:g"}},
		{"PR URLs link across any gap", []session{
			sess("a", at(1, 9), "Review https://github.com/acme/repo-a/pull/7 please"),
			sess("b", at(28, 9), "Merge conflicts on https://github.com/acme/repo-a/pull/7"),
		}, []string{"pr:a,b"}},
		{"a ticket key in a prompt, a branch name and a URL", []session{
			sess("a", at(7, 9), "Start on INF-123: rate limit the exporter"),
			with(sess("b", at(8, 9), "Carry on"), onBranch("dev/inf-123-rate-limit")),
			sess("c", at(9, 9), "See https://linear.app/acme/issue/INF-123/rate-limit for the plan"),
			with(sess("x", at(9, 10), "INF-123 needs a web change too"), inRepo("repo-b")),
			sess("d", at(9, 12), "Convert the file to UTF-8 and check the SHA-256"),
		}, []string{"single:d", "single:x", "ticket:a,b,c"}},
		{"ticket look-alikes", []session{
			sess("a", at(1, 9), "Target ES-2015 for the legacy bundle"),
			sess("b", at(2, 9), "Make ES-2015 the build target"),
			sess("c", at(3, 9), "Resize the K8S-1 node pool"),
			sess("d", at(4, 9), "Check K8S-1 quotas"),
			sess("e", at(5, 9), "Switch the summariser to gpt-5-mini"),
			sess("f", at(6, 9), "Compare GPT-5 against CLAUDE-3 output"),
			sess("g", at(7, 9), "Try LLAMA-3 and CLAUDE-3 locally"),
			sess("h", at(8, 9), "Benchmark LLAMA-3 on the eval set"),
			with(sess("i", at(9, 9), "Bump the runtime"), onBranch("deps/node-20")),
			sess("j", at(10, 9), "Node NODE-20 deprecations to handle"),
			sess("k", at(11, 9), "Tidy the footer, also INV-77 copy"),
			sess("l", at(12, 9), "Refactor the export for INV-77"),
		}, singles("a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l")},
		{"a stoplisted prefix stays out even when a branch names it", []session{
			with(sess("a", at(1, 9), "Migrate prompts"), onBranch("feat/gpt-5-migration")),
			sess("b", at(2, 9), "Check GPT-5 latency"),
			sess("c", at(3, 9), "Write GPT-5 notes"),
		}, singles("a", "b", "c")},
		{"lowercase keys in prompts are not tickets", []session{
			with(sess("a", at(1, 9), "Start the export work"), onBranch("dev/inv-77-export")),
			sess("b", at(2, 9), "see inv-77 for the copy"),
			sess("c", at(3, 9), "inv-77 also needs a test"),
		}, singles("a", "b", "c")},
		{"ticket URLs keep their workspace", []session{
			sess("a", at(1, 9), "Do https://linear.app/acme/issue/INF-1/one"),
			sess("b", at(2, 9), "Do https://linear.app/other/issue/INF-1/two"),
			sess("c", at(3, 9), "Do https://acme.atlassian.net/browse/OPS-4"),
			sess("d", at(4, 9), "Follow up on OPS-4"),
		}, []string{"single:a", "single:b", "ticket:c,d"}},
		{"similar first prompt within the gap", []session{
			sess("a", at(7, 9), "Fix the failing parser tests in the limits package"),
			sess("b", at(7, 10), "fix the failing parser tests in limits package please"),
			sess("c", at(7, 18), "Fix the failing parser tests in the limits package"),
			with(sess("d", at(7, 10), "Fix the failing parser tests in the limits package"), inRepo("repo-b")),
			with(sess("e", at(7, 11), "Fix the failing parser tests in the limits package"), automated),
		}, []string{"prompt:a,b", "single:c", "single:d", "single:e"}},
		{"a long session's late events do not match later prompts", []session{
			with(sess("a", at(7, 9), "Fix the failing parser tests in the limits package"), lasting(6*time.Hour)),
			sess("b", at(7, 12), "Fix the failing parser tests in the limits package"),
		}, singles("a", "b")},
		{"a prompt chain stops at the span cap", []session{
			sess("a", at(7, 8), "Update the changelog for the release notes draft"),
			sess("b", at(7, 10), "Update the changelog for the release notes draft"),
			sess("c", at(7, 12), "Update the changelog for the release notes draft"),
			sess("d", at(7, 14), "Update the changelog for the release notes draft"),
			sess("e", at(7, 16), "Update the changelog for the release notes draft"),
		}, []string{"prompt:a,b,c,d", "single:e"}},
		{"a weak link never bridges two strong groups", []session{
			with(sess("a", at(7, 8), "Start the rate limiter"), onBranch("feature/x")),
			with(sess("b", at(7, 9), "Fix the failing parser tests in the limits package"), onBranch("feature/x")),
			with(sess("c", at(7, 10), "Fix the failing parser tests in the limits package"), onBranch("feature/y")),
			with(sess("d", at(7, 11), "Ship it"), onBranch("feature/y")),
		}, []string{"branch:a,b", "branch:c,d"}},
		{"a weak link attaches a session to a neighbour's task", []session{
			with(sess("a", at(7, 8), "Start the rate limiter"), onBranch("feature/x")),
			with(sess("b", at(7, 9), "Fix the failing parser tests in the limits package"), onBranch("feature/x")),
			sess("c", at(7, 10), "Fix the failing parser tests in the limits package"),
		}, []string{"branch:a,b,c"}},
		{"subagents and forks join their session", []session{
			sess("a", at(7, 9), "Plan the migration"),
			with(sess("a:sub", at(7, 9), "Survey the schema"), func(s *session) { s.SourceSessionID = "claude:a" }),
			with(sess("f", at(8, 9), "Continue"), func(s *session) { s.ParentID = "claude:a" }),
		}, []string{"session:a,a:sub,f"}},
		{"the strongest signal names the task", []session{
			with(sess("a", at(7, 9), "Fix the failing parser tests in the limits package"), onBranch("fix/parser")),
			with(sess("b", at(7, 10), "Fix the failing parser tests in the limits package"), onBranch("fix/parser")),
		}, []string{"branch:a,b"}},
		{"automation still groups by branch", []session{
			with(sess("a", at(7, 9), "Add the export retry"), onBranch("feature/retry")),
			with(sess("b", at(8, 2), "Review the diff on this branch"), func(s *session) { s.Branches, s.Unattended = []string{"feature/retry"}, true }),
		}, []string{"branch:a,b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := partition(c.in, group(c.in)); !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestATaskNeverSpansRepositories(t *testing.T) {
	in := []session{
		with(sess("a", at(18, 10), "Refactor the invoice export to stream rows"), inRepo("api")),
		with(sess("b", at(18, 11), "Refactor the invoice export to stream rows for INV-77"), inRepo("api")),
		with(sess("c", at(22, 10), "INV-77: show the export progress bar"), func(s *session) { inRepo("web")(s); s.Branches = []string{"feature/inv-77-progress"} }),
		with(sess("d", at(24, 10), "Tidy the footer links, also INV-77 copy"), func(s *session) { inRepo("web")(s); s.Branches = []string{"develop"} }),
		with(sess("e", at(25, 10), "Port https://github.com/acme/api/pull/9 to the web client"), inRepo("web")),
		with(sess("f", at(25, 12), "Finish https://github.com/acme/api/pull/9"), inRepo("api")),
		with(sess("g", at(26, 9), "Plan the cache"), inRepo("api")),
		with(sess("h", at(26, 9), "Same conversation, other checkout"), func(s *session) { inRepo("web")(s); s.SourceSessionID = "claude:g" }),
	}
	for _, g := range group(in) {
		repo := in[g.Members[0].Index].Repo
		for _, m := range g.Members {
			if in[m.Index].Repo != repo {
				t.Fatalf("task %s spans %s and %s: %v", g.Signal, repo, in[m.Index].Repo, partition(in, []grouping{g}))
			}
		}
	}
}

func idsBySession(in []session, groups []grouping) map[string]string {
	out := map[string]string{}
	for _, g := range groups {
		for _, m := range g.Members {
			out[in[m.Index].SessionID] = g.ID
		}
	}
	return out
}

func stableFixture() []session {
	return []session{
		with(sess("a", at(7, 9), "Add a limit option to the parser"), onBranch("feature/limits")),
		with(sess("b", at(9, 15), "Rename the helper"), onBranch("feature/limits")),
		sess("c", at(8, 11), "Address comments on https://github.com/acme/repo-a/pull/42"),
		sess("d", at(10, 9), "PR #42 needs a rebase"),
		sess("e", at(10, 13), "Start INF-9 export cleanup"),
		sess("f", at(11, 9), "Fix the failing parser tests in the limits package"),
		sess("g", at(11, 10), "Fix the failing parser tests in the limits package now"),
		sess("h", at(12, 9), "Explain the uploader"),
		with(sess("n", at(12, 12), "Write the notes"), func(s *session) {
			s.Repo, s.Origin, s.RepoAnchor, s.Branches = "path:/home/dev/notes", "", "dir:notes", []string{"draft/x"}
		}),
		with(sess("o", at(13, 12), "Edit the notes"), func(s *session) {
			s.Repo, s.Origin, s.RepoAnchor, s.Branches = "path:/home/dev/notes", "", "dir:notes", []string{"draft/x"}
		}),
	}
}

func TestTaskIDsAreStable(t *testing.T) {
	in := stableFixture()
	want := idsBySession(in, group(in))
	distinct := map[string]bool{}
	for _, id := range want {
		distinct[id] = true
	}
	if len(distinct) != 6 {
		t.Fatalf("want 6 tasks, got %v", want)
	}
	rng := rand.New(rand.NewSource(1))
	for range 20 {
		shuffled := slices.Clone(in)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if got := idsBySession(shuffled, group(shuffled)); !maps.Equal(got, want) {
			t.Fatalf("shuffled input changed ids:\n got %v\nwant %v", got, want)
		}
	}
	added := append(slices.Clone(in),
		sess("z", at(6, 9), "Draft the incident timeline"),
		with(sess("y", at(9, 9), "Something else entirely"), onBranch("feature/other")),
		with(sess("w", at(12, 15), "Unrelated notes elsewhere"), func(s *session) {
			s.Repo, s.Origin, s.RepoAnchor, s.Branches = "path:/srv/other/notes", "", "dir:notes", []string{"draft/x"}
		}),
	)
	got := idsBySession(added, group(added))
	for sessionID, id := range want {
		if got[sessionID] != id {
			t.Fatalf("adding unrelated sessions changed %s from %s to %s", sessionID, id, got[sessionID])
		}
	}
	moved := slices.Clone(in)
	for i := range moved {
		if moved[i].RepoAnchor == "dir:notes" {
			moved[i].Repo = "path:/Users/someone/notes"
		}
	}
	if got := idsBySession(moved, group(moved)); !maps.Equal(got, want) {
		t.Fatalf("moving a checkout changed ids:\n got %v\nwant %v", got, want)
	}
	later := append(slices.Clone(in), with(sess("x", at(11, 9), "Final touches"), onBranch("feature/limits")))
	if got := idsBySession(later, group(later)); got["a"] != want["a"] || got["x"] != want["a"] {
		t.Fatalf("a later session on the branch moved the task: %v", got)
	}
	for _, id := range want {
		if strings.Contains(id, "/") {
			t.Fatalf("id carries a path: %s", id)
		}
	}
}

func TestTaskIDsDifferForSameFolderNameInTwoRepos(t *testing.T) {
	in := []session{
		with(sess("a", at(7, 9), "One"), func(s *session) {
			s.Repo, s.RepoAnchor, s.Branches = "path:/a/repo-a", "dir:repo-a", []string{"feature/x"}
		}),
		with(sess("a2", at(7, 10), "One more"), func(s *session) {
			s.Repo, s.RepoAnchor, s.Branches = "path:/a/repo-a", "dir:repo-a", []string{"feature/x"}
		}),
		with(sess("b", at(7, 9), "Two"), func(s *session) {
			s.Repo, s.RepoAnchor, s.Branches = "path:/b/repo-a", "dir:repo-a", []string{"feature/x"}
		}),
		with(sess("b2", at(7, 10), "Two more"), func(s *session) {
			s.Repo, s.RepoAnchor, s.Branches = "path:/b/repo-a", "dir:repo-a", []string{"feature/x"}
		}),
	}
	ids := idsBySession(in, group(in))
	if ids["a"] == ids["b"] || ids["a"] != ids["a2"] || ids["b"] != ids["b2"] {
		t.Fatalf("two folders named repo-a: %v", ids)
	}
}

func TestGroupingUsesCreatedPRsAndWeightedTickets(t *testing.T) {
	scanned := func(id string, start time.Time, evs []*collected.Evidence, change func(*session)) session {
		s := sess(id, start)
		if change != nil {
			change(&s)
		}
		for _, e := range evs {
			if e.Role == "user" {
				s.Prompts = append(s.Prompts, e.Text)
			}
		}
		s.Refs = scanRefs(s, evs)
		return s
	}
	cases := []struct {
		name string
		in   []session
		want []string
	}{
		{"the session that opened a PR joins a later one about it", []session{
			scanned("a", at(1, 9), events("user", "Ship the parser limits", "tool_call", bash("gh pr create"), "tool_result", result(bash("gh pr create"), "https://github.com/acme/repo-a/pull/42")), nil),
			scanned("b", at(2, 9), events("user", "PR #42 has a failing check, look at it"), nil),
		}, []string{"pr:a,b"}},
		{"a PR only viewed in tool output does not group", []session{
			scanned("a", at(1, 9), events("user", "List the open work", "tool_result", result(bash("gh pr view 42"), "https://github.com/acme/repo-a/pull/42")), nil),
			scanned("b", at(2, 9), events("user", "PR #42 has a failing check, look at it"), nil),
		}, singles("a", "b")},
		{"the most-named ticket wins", []session{
			scanned("a", at(1, 9), events("user", "Start on INF-1", "user", "INF-1 still, and peek at INF-2"), nil),
			scanned("b", at(2, 9), events("user", "See https://linear.app/acme/issue/INF-1/x"), nil),
			scanned("c", at(3, 9), events("user", "See https://linear.app/acme/issue/INF-2/x"), nil),
		}, []string{"single:c", "ticket:a,b"}},
		{"a tie names no ticket", []session{
			scanned("a", at(1, 9), events("user", "Do INF-1 and INF-2"), nil),
			scanned("b", at(2, 9), events("user", "See https://linear.app/acme/issue/INF-1/x"), nil),
		}, singles("a", "b")},
		{"tool output does not corroborate a ticket", []session{
			scanned("a", at(1, 9), events("user", "Fix the exporter", "tool_result", "https://linear.app/acme/issue/INF-1/x"), nil),
			scanned("b", at(2, 9), events("user", "Carry on with INF-1"), nil),
		}, singles("a", "b")},
		{"tool and agent repeats do not pick the ticket", []session{
			scanned("a", at(1, 9), events(slices.Concat(
				[]string{"user", "Start on INF-1", "user", "INF-1 still, and peek at INF-2"},
				slices.Repeat([]string{"assistant", "Looking at INF-2", "tool_call", bash("linear issue view INF-2"), "tool_result", result(bash("linear issue view INF-2"), "INF-2: export")}, 4),
			)...), nil),
			scanned("b", at(2, 9), events("user", "See https://linear.app/acme/issue/INF-1/x"), nil),
			scanned("c", at(3, 9), events("user", "See https://linear.app/acme/issue/INF-2/x"), nil),
		}, []string{"single:c", "ticket:a,b"}},
		{"a bare PR matched to a URL in tool output stays bare", []session{
			scanned("a", at(1, 9), events("user", "PR #42 has a failing check, look at it", "tool_result", result(bash("gh pr view 42"), "https://github.com/acme/repo-a/pull/42")), nil),
			scanned("b", at(29, 9), events("user", "PR #42 needs a rebase onto main now", "tool_result", result(bash("gh pr view 42"), "https://github.com/acme/repo-a/pull/42")), nil),
		}, singles("a", "b")},
		{"a PR URL the person gave links at any distance", []session{
			scanned("a", at(1, 9), events("user", "Fix https://github.com/acme/repo-a/pull/42 please"), nil),
			scanned("b", at(29, 9), events("user", "Rebase https://github.com/acme/repo-a/pull/42 again"), nil),
		}, []string{"pr:a,b"}},
		{"a branch ticket corroborated by a prompt", []session{
			scanned("a", at(1, 9), events("user", "Carry on"), onBranch("dev/inf-7-export")),
			scanned("b", at(2, 9), events("user", "INF-7 needs a test too"), nil),
		}, []string{"ticket:a,b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := partition(c.in, group(c.in)); !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}
