package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
)

func TestLinkHookRuns(t *testing.T) {
	hook := func(id, link, phase, outcome, tool string) collected.Fact {
		return collected.Fact{ID: id, Kind: collected.FactHookRun, Link: link, Phase: phase, Outcome: outcome, Tool: tool}
	}
	mode := collected.Fact{ID: "m", Kind: collected.FactPermissionMode, Mode: "auto"}
	for _, c := range []struct {
		name string
		in   []collected.Fact
		want []collected.Fact
	}{
		{"a linked pair is one run at its start",
			[]collected.Fact{hook("s", "1", "start", "", "shell"), mode, hook("f", "1", "finish", "error", "")},
			[]collected.Fact{hook("s", "1", "", "error", "shell"), mode}},
		{"a start alone is a run with an unknown outcome",
			[]collected.Fact{hook("s", "1", "start", "", "")},
			[]collected.Fact{hook("s", "1", "", "", "")}},
		{"a finish alone keeps its outcome",
			[]collected.Fact{hook("f", "1", "finish", "success", "")},
			[]collected.Fact{hook("f", "1", "", "success", "")}},
		{"a finish written before its start still links",
			[]collected.Fact{hook("f", "1", "finish", "success", ""), hook("s", "1", "start", "", "")},
			[]collected.Fact{hook("s", "1", "", "success", "")}},
		{"different links stay apart",
			[]collected.Fact{hook("s1", "1", "start", "", ""), hook("f2", "2", "finish", "error", "")},
			[]collected.Fact{hook("s1", "1", "", "", ""), hook("f2", "2", "", "error", "")}},
		{"a second start under one link is dropped",
			[]collected.Fact{hook("s1", "1", "start", "", ""), hook("s2", "1", "start", "", "")},
			[]collected.Fact{hook("s1", "1", "", "", "")}},
		{"a run without a link is kept as it is",
			[]collected.Fact{hook("r", "", "", "success", "")},
			[]collected.Fact{hook("r", "", "", "success", "")}},
		{"a half without a link loses its phase",
			[]collected.Fact{hook("s", "", "start", "", "")},
			[]collected.Fact{hook("s", "", "", "", "")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, linkHookRuns(c.in))
		})
	}
}

// A hook that starts in the window and finishes after it is a confirmed run
// with an unknown outcome.
func TestWindowFactsFilterBeforeLinking(t *testing.T) {
	in := within(stamp("2026-09-02T00:00:00Z"), stamp("2026-09-08T00:00:00Z"))
	facts := []collected.Fact{
		{ID: "before", Kind: collected.FactPermissionMode, Mode: "plan", Timestamp: stamp("2026-09-01T23:59:59Z")},
		{ID: "start", Kind: collected.FactHookRun, Link: "1", Phase: collected.HookStart, Timestamp: stamp("2026-09-08T00:00:00Z")},
		{ID: "finish", Kind: collected.FactHookRun, Link: "1", Phase: collected.HookFinish, Outcome: "error", Timestamp: stamp("2026-09-08T00:00:01Z")},
		{ID: "undated", Kind: collected.FactInterruption},
	}
	got := windowFacts(facts, in, map[string]bool{})
	require.Len(t, got, 1)
	assert.Equal(t, "start", got[0].ID)
	assert.Empty(t, got[0].Outcome)
	assert.Empty(t, got[0].Phase)
	assert.Nil(t, windowFacts(facts[:1], in, map[string]bool{}))
}

// A mode that repeats the session's last one adds no fact.
func TestWindowFactsKeepModeChanges(t *testing.T) {
	in := within(stamp("2026-09-02T00:00:00Z"), stamp("2026-09-08T00:00:00Z"))
	at := stamp("2026-09-03T00:00:00Z")
	mode := func(id, m string) collected.Fact {
		return collected.Fact{ID: id, Kind: collected.FactPermissionMode, Mode: m, Timestamp: at}
	}
	plan := func(id string, on bool) collected.Fact {
		return collected.Fact{ID: id, Kind: collected.FactPlanMode, Plan: &on, Timestamp: at}
	}
	tree := func(id string, on bool) collected.Fact {
		return collected.Fact{ID: id, Kind: collected.FactWorktree, Worktree: &on, Timestamp: at}
	}
	got := windowFacts([]collected.Fact{mode("m1", "auto"), plan("p1", false), tree("w1", false), mode("m2", "auto"), plan("p2", false), tree("w2", false), mode("m3", "plan"), plan("p3", true), tree("w3", true), mode("m4", "auto")}, in, map[string]bool{})
	ids := []string{}
	for _, f := range got {
		ids = append(ids, f.ID)
	}
	assert.Equal(t, []string{"m1", "p1", "w1", "m3", "p3", "w3", "m4"}, ids)
}

// The worktree state from before the window still says where the session ran.
func TestWindowFactsCarryTheWorktreeStateIn(t *testing.T) {
	in := within(stamp("2026-09-02T00:00:00Z"), stamp("2026-09-08T00:00:00Z"))
	no, yes := false, true
	facts := []collected.Fact{
		{ID: "w0", Kind: collected.FactWorktree, Worktree: &yes, Timestamp: stamp("2026-09-01T09:00:00Z")},
		{ID: "w1", Kind: collected.FactWorktree, Worktree: &no, Timestamp: stamp("2026-09-01T10:00:00Z")},
		{ID: "m1", Kind: collected.FactPermissionMode, Mode: "bypassPermissions", Timestamp: stamp("2026-09-03T00:00:00Z")},
		{ID: "w2", Kind: collected.FactWorktree, Worktree: &yes, Timestamp: stamp("2026-09-09T00:00:00Z")},
	}
	got := windowFacts(facts, in, map[string]bool{})
	require.Len(t, got, 2)
	assert.Equal(t, "w1", got[0].ID)
	assert.Equal(t, "m1", got[1].ID)
	assert.Nil(t, windowFacts(facts[:2], in, map[string]bool{}), "with nothing in the window, nothing is carried")
}

func TestWindowFactsCarryTheWorktreeStateInOnce(t *testing.T) {
	in := within(stamp("2026-09-02T00:00:00Z"), stamp("2026-09-08T00:00:00Z"))
	no, yes := false, true
	got := windowFacts([]collected.Fact{
		{ID: "w0", Kind: collected.FactWorktree, Worktree: &yes, Timestamp: stamp("2026-09-01T09:00:00Z")},
		{ID: "m1", Kind: collected.FactPermissionMode, Mode: "bypassPermissions", Timestamp: stamp("2026-09-03T00:00:00Z")},
		{ID: "w1", Kind: collected.FactWorktree, Worktree: &no, Timestamp: stamp("2026-09-03T01:00:00Z")},
		{ID: "m2", Kind: collected.FactPermissionMode, Mode: "default", Timestamp: stamp("2026-09-03T02:00:00Z")},
	}, in, map[string]bool{})
	ids := []string{}
	for _, f := range got {
		ids = append(ids, f.ID)
	}
	assert.Equal(t, []string{"w0", "m1", "w1", "m2"}, ids)
}

func claudeFactLine(uuid, at, base, rest string) string {
	return fmt.Sprintf(`{"uuid":%q,"sessionId":"s-%s","cwd":%q,"timestamp":%q,%s}`, uuid, uuid[:1], base, at, rest)
}

// factHistory writes Claude sessions with host facts around a window from
// 2026-09-02 to 2026-09-08. Without facts, each line that only a fact reads
// becomes one the parser ignores, so every other line keeps its place.
func factHistory(t *testing.T, base string, facts bool) string {
	t.Helper()
	root := filepath.Join(base, "projects", "p")
	require.NoError(t, os.MkdirAll(root, 0o700))
	only := func(line string) string {
		if facts {
			return line
		}
		return `{"type":"queue-operation"}`
	}
	prompt := func(uuid, at, mode, text string) string {
		return claudeFactLine(uuid, at, base, fmt.Sprintf(`"type":"user","permissionMode":%q,"origin":{"kind":"human"},"turnOrigin":"human","message":{"role":"user","content":%q}`, mode, text))
	}
	hook := func(uuid, at string) string {
		return only(claudeFactLine(uuid, at, base, `"type":"attachment","attachment":{"type":"hook_success","hookName":"PreToolUse:Bash","toolUseID":"toolu_1","hookEvent":"PreToolUse","command":"secret-cmd","stdout":"secret-out"}`))
	}
	files := map[string][]string{
		"a.jsonl": {
			prompt("a0", "2026-09-01T23:00:00Z", "plan", "Plan the parser change"),
			prompt("a1", "2026-09-02T00:00:00Z", "auto", "Fix the failing parser test"),
			claudeFactLine("a2", "2026-09-03T00:00:00Z", base, `"type":"assistant","message":{"id":"m1","role":"assistant","model":"claude-haiku-4-5","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"go test ./..."}}],"usage":{"input_tokens":100,"output_tokens":5}}`),
			hook("a3", "2026-09-03T00:00:01Z"),
			claudeFactLine("a4", "2026-09-03T00:00:02Z", base, `"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"FAIL","is_error":true}]},"toolDenialKind":"user-rejected","permissionDecision":{"decision":"reject","source":"user_reject"}`),
			claudeFactLine("a7", "2026-09-03T00:01:00Z", base, `"type":"assistant","message":{"id":"m2","role":"assistant","model":"claude-haiku-4-5","content":[{"type":"tool_use","id":"toolu_9","name":"Bash","input":{"command":"git commit -m fix"}}],"usage":{"input_tokens":120,"output_tokens":5}}`),
			claudeFactLine("a8", "2026-09-03T00:01:01Z", base, `"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_9","content":"[main 1a2b3c4] fix"}]}`),
			claudeFactLine("a5", "2026-09-08T00:00:00Z", base, `"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}`),
			hook("a6", "2026-09-08T00:00:01Z"),
		},
		// A resumed session replays a's hook record before its own work.
		"b.jsonl": {
			hook("a3", "2026-09-03T00:00:01Z"),
			prompt("b1", "2026-09-04T00:00:00Z", "default", "Run the benchmark again"),
			only(claudeFactLine("b2", "2026-09-04T00:00:01Z", base, `"type":"system","subtype":"stop_hook_summary","hookCount":1,"hookInfos":[{"command":"secret-cmd"}],"hookErrors":[]`)),
		},
		"c-excluded.jsonl": {
			prompt("c1", "2026-09-05T00:00:00Z", "plan", "Excluded work"),
			hook("c2", "2026-09-05T00:00:01Z"),
		},
	}
	for name, lines := range files {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	}
	return base
}

func factConfig(base string) (config.RunConfig, parseCache) {
	cfg := testConfig(map[string][]string{"claude": {base}})
	cfg.Start, cfg.End = stamp("2026-09-02T00:00:00Z"), stamp("2026-09-08T00:00:00Z")
	cfg.ExcludeSessions = []string{"c-excluded"}
	return cfg, parseCache{dir: filepath.Join(base, "cache")}
}

func factsBySession(c *pass) map[string][]string {
	out := map[string][]string{}
	for _, s := range c.activity.Sessions {
		for _, f := range s.Facts {
			out[filepath.Base(s.Meta.Path)] = append(out[filepath.Base(s.Meta.Path)], string(f.Kind)+":"+f.Mode+f.Trigger+f.Decision+string(f.Actor))
		}
	}
	return out
}

func TestCollectKeepsWindowFactsOnce(t *testing.T) {
	base := factHistory(t, tempDir(t), true)
	cfg, cache := factConfig(base)
	cold, err := collect(context.Background(), cfg, cache)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{
		"a.jsonl": {"permission_mode:auto", "plan_mode:", "hook_run:PreToolUse", "approval_decision:rejectedhuman", "interruption:human"},
		"b.jsonl": {"permission_mode:default", "plan_mode:", "hook_run:Stop"},
	}, factsBySession(cold), "the opening plan mode before the window stays unknown, and the replayed hook counts once")
	b, err := json.Marshal(cold.activity.Sessions)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "secret-")

	warm, err := collect(context.Background(), cfg, cache)
	require.NoError(t, err)
	require.Equal(t, 2, warm.activity.Diagnostics.CacheHits, "the excluded session is never read")
	warm.activity.Diagnostics.CacheHits, warm.activity.Diagnostics.ParsedFiles = cold.activity.Diagnostics.CacheHits, cold.activity.Diagnostics.ParsedFiles
	assert.Equal(t, collectedJSON(t, cold), collectedJSON(t, warm))
}

// Facts change nothing else a run collects: events, usage, work records,
// tasks, measures and cache rebuilds.
func TestFactsLeaveTheRestOfTheCollectionAlone(t *testing.T) {
	base := tempDir(t)
	run := func(facts bool) string {
		factHistory(t, base, facts)
		cfg, _ := factConfig(base)
		c, err := collect(context.Background(), cfg, parseCache{})
		require.NoError(t, err)
		require.NotEmpty(t, c.events)
		found := false
		for i := range c.activity.Sessions {
			found = found || len(c.activity.Sessions[i].Facts) > 0
			c.activity.Sessions[i].Facts = nil
		}
		require.True(t, found)
		b, err := json.Marshal([]any{c.events, c.usage, c.activity.Sessions, c.activity.Tasks, c.activity.Measures, c.activity.CacheRebuilds, c.activity.Window})
		require.NoError(t, err)
		return string(b)
	}
	with := run(true)
	assert.Equal(t, run(false), with)
}

// factMarkers are strings that only fact data would put in a review chunk.
var factMarkers = []string{"hook_run", "permission_mode", "plan_mode", "approval_decision", "approval_request", "interruption", "PreToolUse", "stop_hook_summary", "secret-"}

// reviewInputs are the turn timing and review chunks the history digest
// builds from a report: every account's digest text, each session's packet,
// and each turn's start, end and wait.
func reviewInputs(t *testing.T, r *collected.Report) (timing []string, chunks []string) {
	t.Helper()
	x := history.IndexReport(r)
	accounts := map[string]history.Account{}
	for _, s := range r.Activity.Sessions {
		a := history.AccountOf(s.Meta)
		accounts[a.Key] = a
	}
	for _, key := range slices.Sorted(maps.Keys(accounts)) {
		d := history.NewDigest(x, accounts[key], r.Activity.Window.Start)
		text, _ := d.Fitted()
		chunks = append(chunks, d.Text(), text)
		for _, s := range d.Sessions {
			chunks = append(chunks, d.SessionPacket(s).Text)
			for _, turn := range s.Turns {
				p := turn.Parsed
				timing = append(timing, fmt.Sprintf("%s %s %s %s %s", s.SessionID, turn.Label, p.At.Format(time.RFC3339Nano), p.Ended.Format(time.RFC3339Nano), p.Wait()))
			}
		}
	}
	return timing, chunks
}

// Turn timing and review chunks are the same with and without facts, and
// no chunk carries fact data.
func TestFactsStayOutOfTurnTimingAndReviewChunks(t *testing.T) {
	base := tempDir(t)
	read := func(facts bool) ([]string, []string) {
		factHistory(t, base, facts)
		cfg, _ := factConfig(base)
		c, err := collect(context.Background(), cfg, parseCache{})
		require.NoError(t, err)
		return reviewInputs(t, c.report())
	}
	timing, chunks := read(true)
	require.NotEmpty(t, timing)
	require.NotEmpty(t, chunks)
	joined := strings.Join(chunks, "\n")
	require.Contains(t, joined, "Fix the failing parser test", "the chunks hold the prompts")
	for _, m := range factMarkers {
		assert.NotContains(t, joined, m)
	}
	plainTiming, plainChunks := read(false)
	assert.Equal(t, plainTiming, timing)
	assert.Equal(t, plainChunks, chunks)
}

// A full run with a pack finds the same recommendations with and without
// facts.
func TestFactsLeaveRecommendationsAlone(t *testing.T) {
	base := tempDir(t)
	run := func(facts bool, state string) string {
		factHistory(t, base, facts)
		dir := filepath.Join(base, state)
		catalogtest.Seed(t, dir)
		cfg, _ := factConfig(base)
		r, err := checked(t, New(dir), cfg, fixturePack(t))
		require.NoError(t, err)
		b, err := json.Marshal(r.Recommendations)
		require.NoError(t, err)
		return string(b)
	}
	with := run(true, "state-facts")
	require.NotEqual(t, "[]", with, "the fixture pack finds the commit")
	for _, m := range factMarkers {
		assert.NotContains(t, with, m)
	}
	assert.Equal(t, run(false, "state-plain"), with)
}
