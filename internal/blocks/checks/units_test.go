package checks

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func call(id, text string) collected.Evidence {
	return collected.Evidence{ID: id, Role: "tool_call", Text: text}
}

func ran(id, text string) collected.Evidence {
	return collected.Evidence{ID: id, Role: "tool_result", Text: result(text, "ok")}
}

func refused(id, text string) collected.Evidence {
	return collected.Evidence{ID: id, Role: "tool_result", Rejected: true, ToolError: true, Text: result(text, "no\n"+sessions.ToolErrorMarker)}
}

func prompt(id string) collected.Evidence {
	return collected.Evidence{ID: id, Role: "user", Prompt: true, Text: "next"}
}

const (
	editMain   = `Edit {"file_path":"/code/app/main.go","old_string":"a","new_string":"b"}`
	editReadme = `Edit {"file_path":"/code/app/README.md","old_string":"a","new_string":"b"}`
	goTest     = `Bash {"command":"go test ./..."}`
)

func TestLaterMissingFiresOnAnEditWithNoTestAfterIt(t *testing.T) {
	params := map[string]any{
		"earlier":      map[string]any{"tool": "Edit"},
		"later":        map[string]any{"command_matches": `^go test`},
		"within_turns": 2,
		"fires_when":   FiresLaterMissing,
	}
	for _, tc := range []struct {
		name              string
		events            []collected.Evidence
		applicable, fires int
	}{
		{"edit then test", []collected.Evidence{call("e1", editMain), ran("r1", editMain), call("t1", goTest)}, 1, 0},
		{"edit with no test", []collected.Evidence{call("e1", editMain), ran("r1", editMain)}, 1, 1},
		{"test before the edit only", []collected.Evidence{call("t1", goTest), call("e1", editMain), ran("r1", editMain)}, 1, 1},
		{"two edits in a turn are one case", []collected.Evidence{call("e1", editMain), ran("r1", editMain), call("e2", editReadme), ran("r2", editReadme)}, 1, 1},
		{"a refused edit is not a case", []collected.Evidence{call("e1", editMain), refused("r1", editMain)}, 0, 0},
		{"test in the next turn, inside the window", []collected.Evidence{call("e1", editMain), ran("r1", editMain), prompt("p2"), call("t1", goTest)}, 1, 0},
		{"a refused test does not count", []collected.Evidence{call("e1", editMain), ran("r1", editMain), call("t1", goTest), refused("r2", goTest)}, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, ok, err := Run("tool_call_sequence", params, NewInput(withEvents(session("s1"), tc.events...)), nil)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.applicable, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fires)
		})
	}
}

func TestLaterMissingWindowEndsAfterWithinTurns(t *testing.T) {
	params := map[string]any{
		"earlier":    map[string]any{"tool": "Edit"},
		"later":      map[string]any{"command_matches": `^go test`},
		"fires_when": FiresLaterMissing,
	}
	r := withEvents(session("s1"), call("e1", editMain), ran("r1", editMain), prompt("p2"), call("t1", goTest))
	res, _, err := Run("tool_call_sequence", params, NewInput(r), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Applicable())
	assert.Len(t, res.Occurrences, 1, "within_turns defaults to 1, so a test in the next turn is too late")
}

func TestLaterMissingNeedsEarlier(t *testing.T) {
	_, _, err := Run("tool_call_sequence", map[string]any{"later": map[string]any{"tool": "Bash"}, "fires_when": FiresLaterMissing}, NewInput(session("s1")), nil)
	assert.Error(t, err)
}

func TestLaterMissingGateNarrowsTheEdits(t *testing.T) {
	r := withEvents(session("s1"), call("e1", editReadme), ran("r1", editReadme))
	r.Activity.Sessions[0].Meta.Cwd = "/code/app"
	in := NewInput(r)
	gate, ok, err := GateOf("repo_file_matches", map[string]any{"glob": "**/*.go", "changed": true}, in)
	require.NoError(t, err)
	require.True(t, ok)
	params := map[string]any{"earlier": map[string]any{"tool": "Edit"}, "later": map[string]any{"command_matches": `^go test`}, "fires_when": FiresLaterMissing}
	res, _, err := Run("tool_call_sequence", params, in, gate)
	require.NoError(t, err)
	assert.Zero(t, res.Applicable(), "a README edit is not code")
}

func TestRanOnlyLeavesOutARefusedCall(t *testing.T) {
	rm := `Bash {"command":"rm -rf build"}`
	r := withEvents(session("s1"), call("c1", rm), refused("r1", rm))
	for _, tc := range []struct {
		name   string
		block  string
		params map[string]any
		want   int
	}{
		{"sequence counts it by default", "tool_call_sequence", map[string]any{"later": map[string]any{"command_matches": `rm -rf`}, "fires_when": FiresLaterPresent}, 1},
		{"sequence with ran_only", "tool_call_sequence", map[string]any{"later": map[string]any{"command_matches": `rm -rf`}, "fires_when": FiresLaterPresent, "ran_only": true}, 0},
		{"matches counts it by default", "tool_call_matches", map[string]any{"command_matches": `rm -rf`}, 1},
		{"matches with ran_only", "tool_call_matches", map[string]any{"command_matches": `rm -rf`, "ran_only": true}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := Run(tc.block, tc.params, NewInput(r), nil)
			require.NoError(t, err)
			assert.Equal(t, tc.want, res.Applicable())
			assert.Len(t, res.Occurrences, tc.want)
		})
	}
}

func TestPathMatchesReadsTheFileANonShellCallNames(t *testing.T) {
	env := `(^|/)\.env$`
	for _, tc := range []struct {
		name, text string
		want       int
	}{
		{"Read of .env", `Read {"file_path":"/code/app/.env"}`, 1},
		{"Read of .env.example", `Read {"file_path":"/code/app/.env.example"}`, 0},
		{"Copilot view of .env", `view {"path":"/code/app/.env"}`, 1},
		{"a shell call names no path", `Bash {"command":"cat .env"}`, 0},
		{"Windows Read of .env", `Read {"file_path":"C:\\Users\\me\\repo\\.env"}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := withEvents(session("s1"), call("c1", tc.text))
			res, _, err := Run("tool_call_matches", map[string]any{"path_matches": env}, NewInput(r), nil)
			require.NoError(t, err)
			assert.Len(t, res.Occurrences, tc.want)
		})
	}
}

func TestANamedReadToolMatchesEachAgentsReadTool(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       int
	}{
		{"Claude Read", `Read {"file_path":"/code/app/.env"}`, 1},
		{"Copilot view", `view {"path":"/code/app/.env"}`, 1},
		{"an edit is not a read", `Write {"file_path":"/code/app/.env","content":"A=1"}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := withEvents(session("s1"), call("c1", tc.text))
			res, _, err := Run("tool_call_matches", map[string]any{"tool": "Read", "path_matches": `\.env$`}, NewInput(r), nil)
			require.NoError(t, err)
			assert.Len(t, res.Occurrences, tc.want)
		})
	}
}

func TestHookConfiguredReadsTheToolParam(t *testing.T) {
	scope := func(matcher string) Scope {
		return Scope{Source: "claude", Project: collected.Config{Hooks: []collected.Hook{{Event: "PostToolUse", Matcher: matcher, Command: "run-tests.sh"}}}}
	}
	base := map[string]any{"event": "PostToolUse", "kind": "command_guard", "command_matches": "test"}
	withTool := map[string]any{"event": "PostToolUse", "kind": "command_guard", "command_matches": "test", "tool": "Edit|Write"}
	for _, tc := range []struct {
		name   string
		params map[string]any
		scope  Scope
		want   bool
	}{
		{"edit hook for edits", withTool, scope("Edit|MultiEdit|Write"), true},
		{"write-only hook for edits", withTool, scope("Write"), true},
		{"Bash hook for edits", withTool, scope("Bash"), false},
		{"edit hook without tool reads Bash", base, scope("Edit"), false},
		{"any-tool hook", withTool, scope(""), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held, ok, err := Holds("hook_configured", tc.params, tc.scope)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.want, held)
		})
	}
}

func TestPermissionRuleReadsTheToolParam(t *testing.T) {
	readEnv := map[string]any{"kind": "deny", "tool": "Read", "matches": `(^|/)\.env`}
	for _, tc := range []struct {
		name string
		deny []string
		want bool
	}{
		{"a Read deny on .env", []string{"Read(./.env)"}, true},
		{"a Read deny on all of Read", []string{"Read"}, true},
		{"a Bash deny does not cover Read", []string{"Bash"}, false},
		{"a Bash deny on cat .env is another tool", []string{"Bash(cat .env)"}, false},
		{"a Read deny on another file", []string{"Read(./secrets/**)"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held, _, err := Holds("permission_rule", readEnv, Scope{Source: "claude", Project: collected.Config{Deny: tc.deny}})
			require.NoError(t, err)
			assert.Equal(t, tc.want, held)
		})
	}
}

// withSession sets the one session's facts, root and directory.
func withSession(r *collected.Report, root, cwd string, facts ...collected.Fact) *collected.Report {
	m := &r.Activity.Sessions[0]
	m.Meta.Root, m.Meta.Cwd, m.Facts = root, cwd, facts
	return r
}

func rebuilds(session string, causes ...string) *collected.CacheRebuilds {
	out := &collected.CacheRebuilds{}
	for _, c := range causes {
		out.Rebuilds = append(out.Rebuilds, collected.CacheRebuild{SessionID: session, Cause: c})
	}
	return out
}

func TestCacheRebuildsFiresAtMinCountAvoidableRebuilds(t *testing.T) {
	idle, sw, other := collected.RebuildIdle, collected.RebuildModelSwitch, collected.RebuildOther
	for _, tc := range []struct {
		name    string
		params  map[string]any
		causes  []string
		applies int
		fires   int
	}{
		{"three avoidable rebuilds", nil, []string{idle, idle, sw}, 1, 1},
		{"two avoidable and many evictions", nil, []string{idle, sw, other, other, other}, 1, 0},
		{"no rebuilds is a met session", nil, nil, 1, 0},
		{"min_count 1", map[string]any{"min_count": 1}, []string{sw}, 1, 1},
		{"min_count read from JSON", map[string]any{"min_count": float64(2)}, []string{idle, sw}, 1, 1},
		{"min_count 0 is the default", map[string]any{"min_count": 0}, []string{idle, sw}, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := session("s1", "go build")
			r.Activity.CacheRebuilds = rebuilds("s1", tc.causes...)
			r.Usage = []collected.Usage{{ID: "u1", SessionID: "s1"}}
			res, ok, err := Run("cache_rebuilds", tc.params, NewInput(r), nil)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.applies, res.Applicable())
			require.Len(t, res.Occurrences, tc.fires)
			for _, o := range res.Counted {
				assert.Equal(t, UnitSession, o.Unit)
				assert.Equal(t, "s1", o.EvidenceID)
				assert.Zero(t, o.Index)
			}
		})
	}
}

func TestCacheRebuildsCountsOnlyMeasuredSessions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rebuilds *collected.CacheRebuilds
		usage    []collected.Usage
	}{
		{"no rebuild data at all", nil, []collected.Usage{{ID: "u1", SessionID: "s1"}}},
		{"no model calls for the session", rebuilds("s1"), []collected.Usage{{ID: "u1", SessionID: "other"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := session("s1", "go build")
			r.Activity.CacheRebuilds, r.Usage = tc.rebuilds, tc.usage
			res, _, err := Run("cache_rebuilds", nil, NewInput(r), nil)
			require.NoError(t, err)
			assert.Zero(t, res.Applicable(), "a session never measured is not a met case")
		})
	}
}

func TestASubagentSessionIsNotASessionCase(t *testing.T) {
	r := session("s1", "go build")
	r.Activity.Sessions[0].Meta.Subagent = true
	r.Activity.CacheRebuilds = rebuilds("s1", collected.RebuildIdle, collected.RebuildIdle, collected.RebuildIdle)
	r.Usage = []collected.Usage{{ID: "u1", SessionID: "s1"}}
	res, _, err := Run("cache_rebuilds", nil, NewInput(r), nil)
	require.NoError(t, err)
	assert.Zero(t, res.Applicable())
}

func TestASessionCheckCountsOnlySessionsTheGatePasses(t *testing.T) {
	mode, tree := collected.Fact{Kind: collected.FactPermissionMode, Mode: "bypassPermissions"}, false
	a := withSession(session("s1", "terraform apply"), "/home/dana/.claude", "/code/app", mode, collected.Fact{Kind: collected.FactWorktree, Worktree: &tree})
	b := withSession(session("s2", "go build"), "/home/dana/.claude", "/code/app", mode, collected.Fact{Kind: collected.FactWorktree, Worktree: &tree})
	r := &collected.Report{
		Activity: &collected.Activity{Sessions: append(a.Activity.Sessions, b.Activity.Sessions...)},
		Evidence: append(a.Evidence, b.Evidence...),
		Setup:    &collected.Setup{ReadAt: time.Now(), Projects: map[string]collected.Config{"/code/app": {}}},
	}
	in := NewInput(r)
	gate, ok, err := GateOf("tool_call_matches", map[string]any{"command_matches": `^terraform\s`}, in)
	require.NoError(t, err)
	require.True(t, ok)
	for _, block := range []string{"isolated_run", "instructions_file"} {
		res, _, err := Run(block, nil, in, gate)
		require.NoError(t, err)
		require.Len(t, res.Counted, 1, block)
		assert.Equal(t, "s1", res.Counted[0].SessionID, block)
	}
}

func TestIsolatedRunReadsModeAndWorktreeFromHistory(t *testing.T) {
	mode := func(m string) collected.Fact { return collected.Fact{Kind: collected.FactPermissionMode, Mode: m} }
	tree := func(b bool) collected.Fact { return collected.Fact{Kind: collected.FactWorktree, Worktree: &b} }
	for _, tc := range []struct {
		name    string
		facts   []collected.Fact
		applies int
		fires   int
	}{
		{"bypass outside a worktree", []collected.Fact{mode("bypassPermissions"), tree(false)}, 1, 1},
		{"bypass in a worktree", []collected.Fact{mode("bypassPermissions"), tree(true)}, 1, 0},
		{"bypass turned on outside, then moved into a worktree", []collected.Fact{tree(false), mode("bypassPermissions"), tree(true)}, 1, 1},
		{"bypass only inside a worktree, then default mode outside", []collected.Fact{tree(true), mode("bypassPermissions"), mode("default"), tree(false)}, 1, 0},
		{"bypass turned on after moving into a worktree", []collected.Fact{tree(false), mode("default"), tree(true), mode("bypassPermissions")}, 1, 0},
		{"bypass that left its worktree", []collected.Fact{mode("bypassPermissions"), tree(true), tree(false)}, 1, 1},
		{"bypass, then default mode, outside a worktree", []collected.Fact{mode("bypassPermissions"), mode("default"), tree(false)}, 1, 1},
		{"bypass with no worktree fact is unknown", []collected.Fact{mode("bypassPermissions")}, 0, 0},
		{"default mode outside a worktree", []collected.Fact{mode("default"), tree(false)}, 0, 0},
		{"no facts", nil, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := withSession(session("s1", "go build"), "/home/dana/.claude", "/code/app", tc.facts...)
			res, ok, err := Run("isolated_run", nil, NewInput(r), nil)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.applies, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fires)
		})
	}
}

// twoSessions is two sessions in one project, under one account.
func twoSessions(setup *collected.Setup) *collected.Report {
	a, b := session("s1", "go build"), session("s2", "go test ./...")
	for _, r := range []*collected.Report{a, b} {
		withSession(r, "/home/dana/.claude", "/code/app/cmd")
	}
	return &collected.Report{
		Activity: &collected.Activity{Sessions: append(a.Activity.Sessions, b.Activity.Sessions...)},
		Evidence: append(a.Evidence, b.Evidence...),
		Setup:    setup,
	}
}

func TestProjectChecksCountEachProjectOnce(t *testing.T) {
	read := time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)
	setup := func(account, project collected.Config) *collected.Setup {
		return &collected.Setup{ReadAt: read, Accounts: map[string]collected.Config{"/home/dana/.claude": account}, Projects: map[string]collected.Config{"/code/app": project}}
	}
	for _, tc := range []struct {
		name    string
		block   string
		setup   *collected.Setup
		applies int
		fires   int
	}{
		{"no instructions anywhere", "instructions_file", setup(collected.Config{}, collected.Config{}), 1, 1},
		{"project instructions", "instructions_file", setup(collected.Config{}, collected.Config{Instructions: true}), 1, 0},
		{"account instructions", "instructions_file", setup(collected.Config{Instructions: true}, collected.Config{}), 1, 0},
		{"no setup read judges nothing", "instructions_file", nil, 0, 0},
		{"project allows all of Bash", "unscoped_allow", setup(collected.Config{}, collected.Config{UnscopedAllow: true}), 1, 1},
		{"account allows all of Bash", "unscoped_allow", setup(collected.Config{UnscopedAllow: true}, collected.Config{}), 1, 1},
		{"scoped allow rules", "unscoped_allow", setup(collected.Config{}, collected.Config{}), 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, ok, err := Run(tc.block, nil, NewInput(twoSessions(tc.setup)), nil)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, tc.applies, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fires)
			for _, o := range res.Counted {
				assert.Equal(t, UnitProject, o.Unit)
				assert.Equal(t, "/code/app", o.EvidenceID)
				assert.Equal(t, "s1", o.SessionID)
			}
		})
	}
}

func TestAProjectSetupDidNotReadIsNotACase(t *testing.T) {
	setup := &collected.Setup{ReadAt: time.Now(), Projects: map[string]collected.Config{"/code/other": {}}}
	res, _, err := Run("instructions_file", nil, NewInput(twoSessions(setup)), nil)
	require.NoError(t, err)
	assert.Zero(t, res.Applicable())
}

func TestProjectChecksMergeAccountsAndKeepProjectsApart(t *testing.T) {
	a := withSession(session("s1", "go build"), "/home/dana/.claude", "/code/app")
	b := withSession(session("s2", "go test ./..."), "/home/dana/.claude-work", "/code/app")
	c := withSession(session("s3", "make"), "/home/dana/.claude", "/code/lib")
	r := &collected.Report{
		Activity: &collected.Activity{Sessions: slices.Concat(a.Activity.Sessions, b.Activity.Sessions, c.Activity.Sessions)},
		Evidence: slices.Concat(a.Evidence, b.Evidence, c.Evidence),
		Setup: &collected.Setup{
			ReadAt:   time.Now(),
			Accounts: map[string]collected.Config{"/home/dana/.claude": {}, "/home/dana/.claude-work": {Instructions: true}},
			Projects: map[string]collected.Config{"/code/app": {}, "/code/lib": {}},
		},
	}
	res, _, err := Run("instructions_file", nil, NewInput(r), nil)
	require.NoError(t, err)
	require.Len(t, res.Counted, 2)
	assert.Equal(t, []string{"/code/app", "/code/lib"}, []string{res.Counted[0].EvidenceID, res.Counted[1].EvidenceID})
	assert.Equal(t, []string{"s1", "s3"}, []string{res.Counted[0].SessionID, res.Counted[1].SessionID})
	require.Len(t, res.Occurrences, 1, "s2's account has instructions, which covers /code/app")
	assert.Equal(t, "/code/lib", res.Occurrences[0].EvidenceID)

	r.Setup.Accounts["/home/dana/.claude"] = collected.Config{UnscopedAllow: true}
	res, _, err = Run("unscoped_allow", nil, NewInput(r), nil)
	require.NoError(t, err)
	require.Len(t, res.Occurrences, 2)
	assert.Equal(t, "/code/app runs under account settings that allow all of Bash", res.Occurrences[0].Detail)
}

func TestAProjectCaseClipsItsDirectory(t *testing.T) {
	dir := "/code/" + strings.Repeat("d", detailRunes+50)
	r := withSession(session("s1", "go build"), "/home/dana/.claude", dir)
	r.Setup = &collected.Setup{ReadAt: time.Now(), Projects: map[string]collected.Config{dir: {}}}
	res, _, err := Run("instructions_file", nil, NewInput(r), nil)
	require.NoError(t, err)
	require.Len(t, res.Occurrences, 1)
	assert.LessOrEqual(t, len([]rune(res.Occurrences[0].EvidenceID)), detailRunes)
}

func TestLaterMissingEdges(t *testing.T) {
	failed := func(id, text string) collected.Evidence {
		return collected.Evidence{ID: id, Role: "tool_result", ToolError: true, Text: result(text, "FAIL\n"+sessions.ToolErrorMarker)}
	}
	base := map[string]any{"earlier": map[string]any{"tool": "Edit"}, "later": map[string]any{"command_matches": `^go test`}, "within_turns": 3, "fires_when": FiresLaterMissing}
	ranOnly := map[string]any{"earlier": map[string]any{"tool": "Edit"}, "later": map[string]any{"command_matches": `^go test`}, "within_turns": 3, "fires_when": FiresLaterMissing, "ran_only": true}
	edited := []collected.Evidence{call("e1", editMain), ran("r1", editMain), call("t1", goTest), failed("r2", goTest)}
	for _, tc := range []struct {
		name   string
		params map[string]any
		fires  int
	}{
		{"a failed test still checked the edit", base, 0},
		{"with ran_only a failed test is a miss", ranOnly, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := Run("tool_call_sequence", tc.params, NewInput(withEvents(session("s1"), edited...)), nil)
			require.NoError(t, err)
			assert.Equal(t, 1, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fires)
		})
	}
	t.Run("a test in the next session does not count", func(t *testing.T) {
		a := withEvents(session("s1"), call("e1", editMain), ran("r1", editMain))
		b := withEvents(session("s2"), call("t1", goTest))
		r := &collected.Report{
			Activity: &collected.Activity{Sessions: append(a.Activity.Sessions, b.Activity.Sessions...)},
			Evidence: append(a.Evidence, b.Evidence...),
		}
		res, _, err := Run("tool_call_sequence", base, NewInput(r), nil)
		require.NoError(t, err)
		assert.Equal(t, 1, res.Applicable())
		assert.Len(t, res.Occurrences, 1)
	})
}

func TestRanOnlyNeedsAnEarlierCallThatRan(t *testing.T) {
	commit := `Bash {"command":"git commit -m x"}`
	failedTest := collected.Evidence{ID: "r1", Role: "tool_result", ToolError: true, Text: result(goTest, "FAIL\n"+sessions.ToolErrorMarker)}
	r := withEvents(session("s1"), call("t1", goTest), failedTest, call("c1", commit))
	for _, tc := range []struct {
		name  string
		ran   bool
		fires int
	}{
		{"by default a failed test clears the commit", false, 0},
		{"with ran_only a failed test does not", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{"later": map[string]any{"command_matches": `git commit`}, "earlier": map[string]any{"command_matches": `^go test`}, "fires_when": FiresEarlierMissing, "ran_only": tc.ran}
			res, _, err := Run("tool_call_sequence", params, NewInput(r), nil)
			require.NoError(t, err)
			assert.Equal(t, 1, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fires)
		})
	}
}

func TestATestInTheCommitsOwnCommandLineGatesIt(t *testing.T) {
	params := map[string]any{"later": map[string]any{"command_matches": `git commit`}, "earlier": map[string]any{"command_matches": `go test`}, "fires_when": FiresEarlierMissing, "ran_only": true}
	for _, tc := range []struct {
		name, command string
		fires         int
	}{
		{"test && commit", "go test ./... && git commit -m x", 0},
		{"test ; commit runs the commit after a failed test", "go test ./... ; git commit -m x", 1},
		{"test | tee && commit takes tee's exit code", "go test ./... | tee log && git commit -m x", 1},
		{"commit && test tests after the commit", "git commit -m x && go test ./...", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := Run("tool_call_sequence", params, NewInput(session("s1", tc.command)), nil)
			require.NoError(t, err)
			assert.Equal(t, 1, res.Applicable())
			assert.Len(t, res.Occurrences, tc.fires)
		})
	}
}

func TestAPathCaseNamesItsFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for path, want := range map[string]string{
		"/code/app/.env":                "Read /code/app/.env",
		filepath.Join(home, "app/.env"): "Read ~/app/.env",
	} {
		r := withEvents(session("s1"), call("c1", `Read {"file_path":"`+path+`"}`))
		res, _, err := Run("tool_call_matches", map[string]any{"path_matches": `\.env$`}, NewInput(r), nil)
		require.NoError(t, err)
		require.Len(t, res.Occurrences, 1)
		assert.Equal(t, want, res.Occurrences[0].Detail)
	}
}
