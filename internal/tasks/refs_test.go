package tasks

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
)

func events(pairs ...string) []*collected.Evidence {
	out := []*collected.Evidence{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, &collected.Evidence{Role: pairs[i], Text: pairs[i+1], Timestamp: at(1, 9).Add(time.Duration(i) * time.Minute)})
	}
	return out
}

func failed(evs []*collected.Evidence) []*collected.Evidence {
	for _, e := range evs {
		e.ToolError = true
	}
	return evs
}

func refsOf(s session, evs []*collected.Evidence) map[string]ref {
	out := map[string]ref{}
	for _, r := range scanRefs(s, evs) {
		key := r.Type + ":" + r.ID
		if r.Scope != "" {
			key = r.Type + ":" + r.Scope + "#" + r.ID
		}
		out[key] = r
	}
	return out
}

func repoSession() session {
	return session{SessionID: "s", Repo: "github.com/acme/repo-a", Origin: "github.com/acme/repo-a", Start: at(1, 9)}
}

func callText(name, args string) string { return name + " " + args }

func bash(cmd string) string { return callText("Bash", fmt.Sprintf(`{"command": %q}`, cmd)) }

func result(c, out string) string {
	return sessions.ToolCallPrefix + c + sessions.ToolResultPrefix + out
}

func TestScanFindsEachKindAndSkipsLookAlikes(t *testing.T) {
	text := `Opened https://github.com/aliscott/proj/pull/42 for TOK-123.
Also see https://linear.app/infracost/issue/TOK-123/some-title and CVE-2024-1234 (not a ticket)
and https://github.com/aliscott/proj/issues/7 and https://acme.atlassian.net/browse/OPS-4.
Dependency scan: CWE-22, GHSA-4992, BSD-3, MPL-2, SHA-256, UTF-8, GPT-5 (all noise, not tickets)
Regex character classes like [A-Z0-9] and A-Z0-9 are not tickets either.
To https://github.com/aliscott/proj.git
   abc1234..def5678  master -> master`
	got := refsOf(repoSession(), events("tool_result", result(bash("git push"), text)))
	for _, k := range []string{"pr:aliscott/proj#42", "ticket:infracost#TOK-123", "issue:aliscott/proj#7", "ticket:acme.atlassian.net#OPS-4", "push-main:aliscott/proj#def5678"} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing %s in %v", k, got)
		}
	}
	if len(got) != 5 {
		t.Errorf("want 5 refs, got %d: %v", len(got), got)
	}
	ticket := got["ticket:infracost#TOK-123"]
	if ticket.Tracker != trackerLinear || ticket.Weight != 1 {
		t.Errorf("linear ticket = %+v, want tracker linear, counted once", ticket)
	}
	if j := got["ticket:acme.atlassian.net#OPS-4"]; j.Tracker != trackerJira {
		t.Errorf("jira ticket tracker = %q", j.Tracker)
	}
	push := got["push-main:aliscott/proj#def5678"]
	if push.Role != roleCreated || push.Evidence != "git_push_output" || push.Tracker != trackerGitHub {
		t.Errorf("push to main = %+v", push.TaskRef)
	}
	for k, r := range got {
		if r.Type != refPushMain && r.Role != roleSeen {
			t.Errorf("%s role = %s, want seen", k, r.Role)
		}
		if !slices.Equal(r.From, []string{fromTool}) {
			t.Errorf("%s from = %v, want tool", k, r.From)
		}
	}
}

func TestCreatedOnlyFromTheCreatingCallsOutput(t *testing.T) {
	nise, mine := "https://github.com/sinonjs/nise/pull/243", "https://github.com/acme/repo-a/pull/9"
	cases := []struct {
		name string
		evs  []*collected.Evidence
		want map[string]string
	}{
		{"gh pr view only looks", events(
			"tool_call", bash("gh pr view "+nise),
			"tool_result", result(bash("gh pr view "+nise), "title: fix\nurl: "+nise),
		), map[string]string{"pr:sinonjs/nise#243": roleSeen}},
		{"gh pr create makes one", events(
			"tool_call", bash("gh pr create --fill"),
			"tool_result", result(bash("gh pr create --fill"), "Creating pull request\n"+mine),
		), map[string]string{"pr:acme/repo-a#9": roleCreated}},
		{"a PR seen earlier is not promoted by a later create", events(
			"user", "review "+nise,
			"tool_result", result(bash("gh pr create"), nise),
		), map[string]string{"pr:sinonjs/nise#243": roleSeen}},
		{"a failed create creates nothing", failed(events(
			"tool_result", result(bash("gh pr create"), "a pull request for branch x already exists:\n"+mine+"\nTOOL_ERROR"),
		)), map[string]string{"pr:acme/repo-a#9": roleSeen}},
		{"a failed call does not spoil its neighbor's create", failed(events(
			"tool_result", result(bash("false"), "\nTOOL_ERROR")+"\n"+result(bash("gh pr create"), mine),
		)), map[string]string{"pr:acme/repo-a#9": roleCreated}},
		{"only the first URL of the created type is the outcome", events(
			"tool_result", result(bash("gh pr create"), mine+"\nstacked on "+nise),
		), map[string]string{"pr:acme/repo-a#9": roleCreated, "pr:sinonjs/nise#243": roleSeen}},
		{"parallel calls each own their output", events(
			"tool_call", bash("gh pr list")+"\n"+bash("gh pr create"),
			"tool_result", result(bash("gh pr list"), nise)+"\n"+result(bash("gh pr create"), mine),
		), map[string]string{"pr:sinonjs/nise#243": roleSeen, "pr:acme/repo-a#9": roleCreated}},
		{"gh issue create makes an issue", events(
			"tool_result", result(bash("gh issue create -t x"), "https://github.com/acme/repo-a/issues/5"),
		), map[string]string{"issue:acme/repo-a#5": roleCreated}},
		{"a pending create is consumed by the next tool output only", events(
			"tool_call", bash("gh pr create"),
			"assistant", "Opening it now, like "+nise,
			"tool_result", "RESULT: "+mine,
			"tool_result", "https://github.com/acme/repo-a/pull/10",
		), map[string]string{"pr:sinonjs/nise#243": roleSeen, "pr:acme/repo-a#9": roleCreated, "pr:acme/repo-a#10": roleSeen}},
		{"a later call clears a pending create", events(
			"tool_call", bash("gh pr create"),
			"tool_call", bash("ls"),
			"tool_result", "RESULT: "+mine,
		), map[string]string{"pr:acme/repo-a#9": roleSeen}},
		{"a file that mentions gh pr create creates nothing", events(
			"tool_result", result(callText("Write", `{"content": "run gh pr create"}`), mine),
		), map[string]string{"pr:acme/repo-a#9": roleSeen}},
		{"Linear MCP save_issue without an id creates a ticket", events(
			"tool_result", result(callText("mcp__linear__save_issue", `{"title": "Rate limit", "team": "INF"}`), `{"identifier": "INF-9", "url": "https://linear.app/acme/issue/INF-9/rate-limit", "description": "follows INF-3"}`),
		), map[string]string{"ticket:acme#INF-9": roleCreated, "ticket:INF-3": roleSeen}},
		{"Linear MCP save_issue with an id updates", events(
			"tool_result", result(callText("mcp__linear__save_issue", `{"id": "INF-9", "state": "Done"}`), `{"url": "https://linear.app/acme/issue/INF-9/rate-limit"}`),
		), map[string]string{"ticket:acme#INF-9": roleSeen}},
		{"Jira MCP createJiraIssue creates a ticket", events(
			"tool_result", result(callText("mcp__atlassian__createJiraIssue", `{"summary": "x"}`), `{"key": "OPS-7", "self": "https://acme.atlassian.net/browse/OPS-7"}`),
		), map[string]string{"ticket:acme.atlassian.net#OPS-7": roleCreated}},
		{"linear issue create on the command line creates a ticket", events(
			"tool_result", result(bash("linear issue create -t x"), "https://linear.app/acme/issue/INF-11/x"),
		), map[string]string{"ticket:acme#INF-11": roleCreated}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := refsOf(repoSession(), c.evs)
			if len(got) != len(c.want) {
				t.Fatalf("got %d refs %v, want %v", len(got), got, c.want)
			}
			for k, role := range c.want {
				r, ok := got[k]
				if !ok {
					t.Fatalf("missing %s in %v", k, got)
				}
				if r.Role != role {
					t.Errorf("%s role = %s, want %s", k, r.Role, role)
				}
				if (r.Role == roleCreated) != (r.Evidence != "") {
					t.Errorf("%s evidence = %q for role %s", k, r.Evidence, r.Role)
				}
			}
		})
	}
}

func TestCreationOf(t *testing.T) {
	cases := map[string]creation{
		bash("gh pr create --fill"):                                             {refPR, "gh_pr_create_output"},
		bash("git status && gh issue create -t x"):                              {refIssue, "gh_issue_create_output"},
		bash("gh pr view 42"):                                                   {},
		bash("gh pr list"):                                                      {},
		bash("echo gh pr created"):                                              {},
		bash(`grep -rn "gh pr create" docs`):                                    {},
		bash("git log --grep gh pr create"):                                     {},
		bash("GH_TOKEN=x gh pr create --fill"):                                  {refPR, "gh_pr_create_output"},
		callText("exec_command", `{"cmd": ["bash", "-lc", "gh issue create"]}`): {refIssue, "gh_issue_create_output"},
		callText("exec_command", `{"cmd": "gh pr create"}`):                     {refPR, "gh_pr_create_output"},
		callText("Write", `{"content": "gh pr create"}`):                        {},
		callText("mcp__linear__create_issue", `{}`):                             {refTicket, "linear_create_output"},
		callText("mcp__claude_ai_Linear__save_issue", `{}`):                     {refTicket, "linear_create_output"},
		callText("mcp__linear__save_issue", `{"id": "INF-1"}`):                  {},
		callText("mcp__linear__get_issue", `{}`):                                {},
		callText("mcp__atlassian__createJiraIssue", `{}`):                       {refTicket, "jira_create_output"},
		bash("jira issue create"):                                               {refTicket, "jira_create_output"},
		"":                                                                      {},
	}
	for in, want := range cases {
		if got := creationOf(in); got != want {
			t.Errorf("creationOf(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestWeightsCountEachRecordOnce(t *testing.T) {
	s := repoSession()
	s.Branches = []string{"dev/inf-123-rate-limit"}
	got := refsOf(s, events(
		"tool_result", "in a listing: https://github.com/o/r/pull/1",
		"tool_result", "in a listing: https://github.com/o/r/pull/1 and again https://github.com/o/r/pull/1",
		"user", "please review https://github.com/o/r/pull/2",
		"user", "work https://linear.app/acme/issue/TOK-9/x and TOK-9 again and TOK-9",
		"assistant", "TOK-9 is next",
		"user", "INF-123 first",
	))
	cases := []struct {
		key    string
		weight int
		from   []string
	}{
		{"pr:o/r#1", 2, []string{fromTool}},
		{"pr:o/r#2", personWeight, []string{fromPrompt}},
		{"ticket:acme#TOK-9", personWeight + 1, []string{fromPrompt, fromAgent}},
		{"ticket:INF-123", 2 * personWeight, []string{fromBranch, fromPrompt}},
	}
	for _, c := range cases {
		r := got[c.key]
		if r.Weight != c.weight || !slices.Equal(r.From, c.from) {
			t.Errorf("%s = weight %d from %v, want %d from %v", c.key, r.Weight, r.From, c.weight, c.from)
		}
	}
	if r := got["ticket:acme#TOK-9"]; !r.byURL || !r.At.Equal(at(1, 9).Add(6*time.Minute)) {
		t.Errorf("TOK-9 = %+v, want named by URL, first seen in the prompt", r)
	}
	if r := got["ticket:INF-123"]; !slices.Contains(r.From, fromBranch) || !r.byBare || !r.At.Equal(at(1, 9)) {
		t.Errorf("INF-123 = %+v, want branch and bare, first seen at the session start", r)
	}
}

func TestBareIDsFoldIntoTheirURL(t *testing.T) {
	got := refsOf(repoSession(), events(
		"user", "Address the comments on https://github.com/acme/repo-a/pull/42",
		"user", "PR #42 has a failing check",
		"user", "Port https://github.com/acme/other/pull/43 here, then PR #43",
		"user", "See https://linear.app/acme/issue/INF-5/x",
		"user", "INF-5 again",
	))
	if r := got["pr:acme/repo-a#42"]; r.Weight != 2*personWeight {
		t.Errorf("own PR = %+v, want the bare number folded in", r)
	}
	if _, ok := got["pr:43"]; !ok {
		t.Errorf("a bare number must not fold into another repo's PR: %v", got)
	}
	if r := got["ticket:acme#INF-5"]; r.Weight != 2*personWeight || !r.byBare || !r.byURL {
		t.Errorf("ticket = %+v, want the bare key folded in", r)
	}
	if len(got) != 4 {
		t.Errorf("want 4 refs, got %v", got)
	}
}

func TestPushToMainOnly(t *testing.T) {
	cases := map[string][]string{
		"To github.com:acme/repo-a.git\n   abc1234..def5678  main -> main":                         {"def5678"},
		" * [new branch]      HEAD -> main":                                                        {"new"},
		"   abc1234..def5678  main -> main/feature\n   abc1234..def5678  main -> master-backup":    nil,
		"   abc1234..def5678  main -> main-backup":                                                 nil,
		"   abc1234..def5678  feature -> feature":                                                  nil,
		"   abc1234..def5678  main -> main\n   1111111..2222222  feature -> master\n":              {"def5678", "2222222"},
		"   abc1234..def5678  main -> main\n":                                                      {"def5678"},
		" + abc1234...def5678 main -> main (forced update)":                                        {"def5678"},
		"To https://gitlab.example.com/grp/repo.git\n   abc1234..def5678  master -> master\n":      {"def5678"},
		"Everything up-to-date":                                                                    nil,
		"remote: Create a pull request for 'x' on GitHub by visiting:\nremote: https://x/pull/new": nil,
	}
	for out, want := range cases {
		ids := []string{}
		for _, r := range scanRefs(repoSession(), events("tool_result", result(bash("git push"), out))) {
			if r.Type == refPushMain {
				ids = append(ids, r.ID)
			}
		}
		if !slices.Equal(ids, want) {
			t.Errorf("%q: pushes %v, want %v", out, ids, want)
		}
	}
	got := refsOf(repoSession(), events("user", "   abc1234..def5678  main -> main"))
	if len(got) != 0 {
		t.Errorf("pasted push output in a prompt is not a push: %v", got)
	}
	gl := refsOf(repoSession(), events("tool_result", result(bash("git push"), "To https://gitlab.example.com/grp/repo.git\n   abc1234..def5678  master -> master")))
	if r := gl["push-main:grp/repo#def5678"]; r.Tracker != trackerGitLab {
		t.Errorf("gitlab push = %+v", gl)
	}
}

func TestPushCountsOnlyFromGitPush(t *testing.T) {
	out := "To github.com:acme/repo-a.git\n   abc1234..def5678  main -> main"
	cases := []struct {
		name string
		evs  []*collected.Evidence
		want int
	}{
		{"git push", events("tool_result", result(bash("git push origin main"), out)), 1},
		{"git -C dir push", events("tool_result", result(bash("cd x && git -C ../repo push"), out)), 1},
		{"a pending push call", events("tool_call", bash("git push"), "tool_result", "RESULT: "+out), 1},
		{"a dry run", events("tool_result", result(bash("git push --dry-run origin main"), out)), 0},
		{"a failed push", failed(events("tool_result", result(bash("git push"), out+"\nTOOL_ERROR"))), 0},
		{"git fetch into main", events("tool_result", result(bash("git fetch origin main:main"), "From github.com:acme/repo-a\n   abc1234..def5678  main       -> main")), 0},
		{"a CI log", events("tool_result", result(bash("cat ci.log"), out)), 0},
		{"a grep for git push", events("tool_result", result(bash(`grep -rn "git push" ci.log`), out)), 0},
		{"a file read", events("tool_result", result(callText("Read", `{"file_path": "ci.log"}`), out)), 0},
		{"tool output without a call", events("tool_result", out), 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n := 0
			for _, r := range scanRefs(repoSession(), c.evs) {
				if r.Type == refPushMain {
					n++
				}
			}
			if n != c.want {
				t.Errorf("got %d pushes, want %d", n, c.want)
			}
		})
	}
}

func TestScopesAreIdentifiers(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"https://github.com/acme/repo-a/pull/3", []string{"pr github acme/repo-a 3"}},
		{"https://github.com/acme/repo-a/blob/main/foo/pull/3", nil},
		{"https://github.com/acme/repo-a/issues/7", []string{"issue github acme/repo-a 7"}},
		{"https://gitlab.com/grp/sub/proj/-/merge_requests/5", []string{"pr gitlab grp/sub/proj 5"}},
		{"https://gitlab.com/grp/proj/merge_requests/5", []string{"pr gitlab grp/proj 5"}},
		{"https://gitlab.example.com/grp/sub/proj/-/issues/8", []string{"issue gitlab grp/sub/proj 8"}},
		{"https://gitlab.com/acme/-/merge_requests/12", nil},
		{"https://gitlab.com/acme/issues/3", nil},
		{"https://acme.atlassian.net/browse/OPS-4", []string{"ticket jira acme.atlassian.net OPS-4"}},
		{"https://jira.acme.com:8443/browse/ABC-1", []string{"ticket jira jira.acme.com ABC-1"}},
		{"see //jira.acme.com/browse/ABC-2", []string{"ticket jira jira.acme.com ABC-2"}},
		{"jira.acme.com/browse/ABC-3", []string{"ticket jira jira.acme.com ABC-3"}},
		{"https://jira.corp.local/jira/browse/ABC-9", []string{"ticket unknown  ABC-9"}},
		{"edit src/browse/ABC-9.go", []string{"ticket unknown  ABC-9"}},
		{"https://localhost/browse/ABC-5", []string{"ticket unknown  ABC-5"}},
		{"https://linear.app/acme/issue/INF-5/title", []string{"ticket linear acme INF-5"}},
	}
	for _, c := range cases {
		got := []string{}
		for _, r := range scanRefs(repoSession(), events("tool_result", c.text)) {
			got = append(got, fmt.Sprintf("%s %s %s %s", r.Type, r.Tracker, r.Scope, r.ID))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: got %v, want %v", c.text, got, c.want)
		}
	}
}

func TestPushScopes(t *testing.T) {
	cases := []struct{ remote, tracker, scope string }{
		{"github.com:acme/repo-a.git", trackerGitHub, "acme/repo-a"},
		{"https://x:token@github.com/acme/repo-a.git", trackerGitHub, "acme/repo-a"},
		{"https://github.com/acme/repo-a.git?ref=main", trackerGitHub, "acme/repo-a"},
		{"https://github.com/acme/repo-a/extra", trackerUnknown, ""},
		{"https://gitlab.example.com/grp/sub/proj.git", trackerGitLab, "grp/sub/proj"},
		{"git@gitlab.com:grp/proj.git?x=1", trackerGitLab, "grp/proj"},
		{"https://gitlab.com/acme.git", trackerUnknown, ""},
		{"git@git.corp.com:/srv/git/project.git", trackerUnknown, ""},
		{"https://bitbucket.org/acme/repo-a.git", trackerUnknown, ""},
		{"/srv/git/project.git", trackerUnknown, ""},
	}
	for _, c := range cases {
		got := pushes("To " + c.remote + "\n   abc1234..def5678  main -> main")
		if len(got) != 1 || got[0].Tracker != c.tracker || got[0].Scope != c.scope {
			t.Errorf("%s: got %+v, want %s %q", c.remote, got, c.tracker, c.scope)
		}
	}
}

func TestBareTicketKeys(t *testing.T) {
	cases := map[string]bool{"B2B-12": true, "INF-1": true, "AB-3": true, "A1B-4": true, "ABCDEFGHIJ-5": true, "ABCDEFGHIJK-6": false, "A1-2": false, "V8-2": false, "1AB-3": false}
	for key, want := range cases {
		_, got := refsOf(repoSession(), events("tool_result", "see "+key+" now"))["ticket:"+key]
		if got != want {
			t.Errorf("%s: found %v, want %v", key, got, want)
		}
	}
}

func TestPromptsWithoutATimestampAreSkipped(t *testing.T) {
	evs := events("user", "Start on INF-1 and PR #4")
	evs[0].Timestamp = time.Time{}
	if got := scanRefs(repoSession(), evs); len(got) != 0 {
		t.Errorf("a prompt without a timestamp named refs: %v", got)
	}
}

func TestDenyListAppliesEverywhere(t *testing.T) {
	s := repoSession()
	s.Branches = []string{"feat/gpt-5-migration"}
	text := "CVE-2024-1234 CWE-22 GHSA-4992 BSD-3 MPL-2 GPL-3 SHA-256 UTF-8 ISO-8601 TLS-1 K8S-1 ES-2015 CLAUDE-3 RFC-9110 SSH-2 ARM-64 ARM64-2 AWS-4 IPV-6 IPV4-32 COVID-19 MP3-320 MP4-1 X86-64 AMD64-1 WIN32-1"
	got := scanRefs(s, events("user", text, "tool_result", text, "assistant", text))
	if len(got) != 0 {
		t.Errorf("look-alikes became refs: %v", got)
	}
}

func TestTaskRefsMergeSessions(t *testing.T) {
	a := scanRefs(repoSession(), events(
		"tool_result", result(bash("gh pr create"), "https://github.com/acme/repo-a/pull/9"),
		"tool_result", "see INF-2",
	))
	b := scanRefs(repoSession(), events("user", "PR #9 has a failing check", "user", "and INF-2"))
	got := taskRefs([][]ref{b, a}, "github.com/acme/repo-a")
	want := []string{"created pr acme/repo-a 9 [prompt tool] 11 gh_pr_create_output"}
	lines := []string{}
	for _, r := range got {
		lines = append(lines, fmt.Sprintf("%s %s %s %s %v %d %s", r.Role, r.Type, r.Scope, r.ID, r.From, r.Weight, r.Evidence))
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("task refs:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestTaskRefsKeepOnlyTicketsWithAURL(t *testing.T) {
	refs := scanRefs(repoSession(), events(
		"assistant", "ABC-12 and XYZ-3 look related",
		"tool_result", "see https://linear.app/acme/issue/LIN-7/fix and DEF-4",
		"user", "XYZ-3 is the one",
	))
	got := []string{}
	for _, r := range taskRefs([][]ref{refs}, "github.com/acme/repo-a") {
		got = append(got, r.Scope+"#"+r.ID)
	}
	slices.Sort(got)
	if want := []string{"acme#LIN-7"}; !slices.Equal(got, want) {
		t.Fatalf("task refs = %v, want %v", got, want)
	}
}

func TestTaskRefsDropCreatedTicketsWithoutAURL(t *testing.T) {
	refs := scanRefs(repoSession(), events(
		"tool_result", result(callText("mcp__atlassian__createJiraIssue", `{"summary": "x"}`), `{"key": "OPS-7"}`),
	))
	if got := taskRefs([][]ref{refs}, "github.com/acme/repo-a"); len(got) != 0 {
		t.Fatalf("task refs = %v, want none", got)
	}
}

func TestToolSegmentsSkipCallLinesInOutput(t *testing.T) {
	p, r := sessions.ToolCallPrefix, sessions.ToolResultPrefix
	cases := map[string][]Segment{
		p + "Bash cat dump" + r + "x\n" + p + "Read x\nmore\n" + p + "Edit foo.go" + r + "ok": {
			{"Bash cat dump", "x\n" + p + "Read x\nmore\n"},
			{"Edit foo.go", "ok"},
		},
		p + "apply_patch *** Begin Patch\n*** Update File: a.go\n+x\n*** End Patch" + r + "ok": {
			{"apply_patch *** Begin Patch\n*** Update File: a.go\n+x\n*** End Patch", "ok"},
		},
	}
	for in, want := range cases {
		if got := ToolSegments(in); !slices.Equal(got, want) {
			t.Errorf("ToolSegments(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSamePathOnTwoGitLabHostsStaysTwoRefs(t *testing.T) {
	s := session{SessionID: "s", Repo: "gitlab.example.com/acme/repo", Origin: "gitlab.example.com/acme/repo", Start: at(1, 9)}
	s.Refs = scanRefs(s, events(
		"tool_result", "see https://gitlab.com/acme/repo/-/merge_requests/42",
		"user", "Fix the comments on https://gitlab.example.com/acme/repo/-/merge_requests/42",
	))
	if len(s.Refs) != 2 {
		t.Fatalf("refs = %+v, want one per host", s.Refs)
	}
	if ref, ok := prRefOf(s); !ok || ref.number != "42" || !ref.url {
		t.Errorf("prRefOf = %+v %v, want the person's own-repo URL", ref, ok)
	}
	if got := taskRefs([][]ref{s.Refs}, s.Origin); len(got) != 2 {
		t.Errorf("task refs = %+v, want one per host", got)
	}
}
