package sessions

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/collected"
)

func parseFacts(t *testing.T, source, path string, lines ...string) Record {
	t.Helper()
	data := strings.Join(lines, "\n") + "\n"
	r, err := Parse(strings.NewReader(data), path, source, int64(len(data)))
	require.NoError(t, err)
	return r
}

// factLine is a fact's fields in a fixed order, empty for unknown.
func factLine(f collected.Fact) string {
	plan := ""
	if f.Plan != nil {
		plan = fmt.Sprint(*f.Plan)
	}
	return strings.Join([]string{string(f.Kind), f.Trigger, f.Hook, f.Outcome, f.Mode, plan, f.Decision, string(f.Actor), f.Tool, f.CallID, f.Turn, f.Phase, f.Link}, "|")
}

func factLines(r Record) []string {
	out := []string{}
	for _, f := range r.Facts {
		out = append(out, factLine(f))
	}
	return out
}

const claudeHead = `"sessionId":"s","cwd":"/repo"`

func claudeRecord(uuid, at, rest string) string {
	return fmt.Sprintf(`{"uuid":%q,"timestamp":%q,%s,%s}`, uuid, at, claudeHead, rest)
}

func TestClaudeFacts(t *testing.T) {
	r := parseFacts(t, "claude", "/claude/s.jsonl",
		claudeRecord("p1", "2026-09-25T00:00:00Z", `"type":"user","permissionMode":"plan","origin":{"kind":"human"},"turnOrigin":"human","message":{"role":"user","content":"plan the change"}`),
		claudeRecord("p2", "2026-09-25T00:00:01Z", `"type":"user","permissionMode":"auto","origin":{"kind":"human"},"turnOrigin":"human","message":{"role":"user","content":"go"}`),
		claudeRecord("h1", "2026-09-25T00:00:02Z", `"type":"attachment","attachment":{"type":"hook_success","hookName":"SessionStart:startup","toolUseID":"x","hookEvent":"SessionStart","content":"SECRET-OUT","stdout":"SECRET-OUT","exitCode":0,"command":"secret-cmd --token abc","durationMs":3}`),
		claudeRecord("a1", "2026-09-25T00:00:03Z", `"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}`),
		claudeRecord("h2", "2026-09-25T00:00:04Z", `"type":"attachment","attachment":{"type":"hook_success","hookName":"PreToolUse:Bash","toolUseID":"toolu_1","hookEvent":"PreToolUse","command":"secret-cmd"}`),
		claudeRecord("r1", "2026-09-25T00:00:05Z", `"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"permissionDecision":{"decision":"accept","source":"config","reasonType":"classifier"}`),
		claudeRecord("h3", "2026-09-25T00:00:06Z", `"type":"attachment","attachment":{"type":"hook_blocking_error","hookName":"PostToolUse:Bash","toolUseID":"toolu_1","hookEvent":"PostToolUse","blockingError":{"blockingError":"SECRET-OUT","command":"secret-cmd"}}`),
		claudeRecord("a2", "2026-09-25T00:00:07Z", `"type":"assistant","message":{"id":"m2","role":"assistant","content":[{"type":"tool_use","id":"toolu_2","name":"Edit","input":{}},{"type":"tool_use","id":"toolu_3","name":"Bash","input":{}},{"type":"tool_use","id":"toolu_4","name":"Bash","input":{}},{"type":"tool_use","id":"toolu_5","name":"Read","input":{}}]}`),
		claudeRecord("r2", "2026-09-25T00:00:08Z", `"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","is_error":true}]},"toolUseResult":"User rejected tool use","toolDenialKind":"user-rejected","permissionDecision":{"decision":"reject","source":"config"}`),
		claudeRecord("r3", "2026-09-25T00:00:09Z", `"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_3","is_error":true}]},"permissionDecision":{"decision":"accept","source":"user_temporary","grantScope":"once"}`),
		claudeRecord("r4", "2026-09-25T00:00:10Z", `"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_4","content":"exit 1","is_error":true}]}`),
		claudeRecord("r5", "2026-09-25T00:00:11Z", `"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_5","is_error":true}]},"toolDenialKind":"interrupted"`),
		claudeRecord("i1", "2026-09-25T00:00:12Z", `"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}`),
		claudeRecord("i2", "2026-09-25T00:00:13Z", `"type":"user","origin":{"kind":"human"},"turnOrigin":"human","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}`),
		claudeRecord("i3", "2026-09-25T00:00:14Z", `"type":"user","message":{"role":"user","content":[{"type":"text","text":"why did you write [Request interrupted by user]?"}]}`),
		claudeRecord("i4", "2026-09-25T00:00:14Z", `"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user for tool use]"},{"type":"text","text":"stop"}]}`),
		claudeRecord("h5", "2026-09-25T00:00:14Z", `"type":"attachment","attachment":{"type":"hook_additional_context","hookName":"tool.call","toolUseID":"toolu_1-context","hookEvent":"PostToolUse","content":["SECRET-OUT"]}`),
		claudeRecord("s1", "2026-09-25T00:00:15Z", `"type":"attachment","attachment":{"type":"hook_system_message","hookName":"Stop","toolUseID":"stop1","hookEvent":"Stop","content":"SECRET-OUT"}`),
		claudeRecord("s2", "2026-09-25T00:00:15Z", `"type":"attachment","attachment":{"type":"hook_success","hookName":"Stop","toolUseID":"stop1","hookEvent":"Stop","command":"secret-cmd"}`),
		claudeRecord("s3", "2026-09-25T00:00:16Z", `"type":"system","subtype":"stop_hook_summary","toolUseID":"stop1","hookCount":1,"hookInfos":[{"command":"secret-cmd"}],"hookErrors":[],"preventedContinuation":false`),
		claudeRecord("s4", "2026-09-25T00:00:17Z", `"type":"system","subtype":"stop_hook_summary","hookCount":1,"hookInfos":[{"command":"secret-cmd"}],"hookErrors":["SECRET-OUT"]`),
		claudeRecord("s5", "2026-09-25T00:00:18Z", `"type":"system","subtype":"stop_hook_summary","hookCount":2,"hookInfos":[{},{}],"hookErrors":["x"],"failedHookErrorIndexes":[1]`),
		claudeRecord("s6", "2026-09-25T00:00:18Z", `"type":"system","subtype":"stop_hook_summary","hookCount":1,"hookErrors":["x"],"failedHookErrorIndexes":[0],"preventedContinuation":true`),
		claudeRecord("h4", "2026-09-25T00:00:19Z", `"type":"attachment","attachment":{"type":"hook_non_blocking_error","hookEvent":"SessionStart","exitCode":127}`),
		`{"type":"permission-mode","permissionMode":"default","sessionId":"s"}`,
		// A replayed copy of a record counts once.
		claudeRecord("h1", "2026-09-25T00:00:02Z", `"type":"attachment","attachment":{"type":"hook_success","hookName":"SessionStart:startup","hookEvent":"SessionStart"}`),
	)
	assert.Equal(t, []string{
		"permission_mode||||plan||||||||",
		"plan_mode|||||true|||||||",
		"permission_mode||||auto||||||||",
		"plan_mode|||||false|||||||",
		"hook_run|SessionStart|SessionStart:startup|success|||||||||",
		"hook_run|PreToolUse|PreToolUse:Bash|success|||||Bash|toolu_1|||",
		"approval_decision||||||approved|policy|Bash|toolu_1|||",
		"hook_run|PostToolUse|PostToolUse:Bash|blocked|||||Bash|toolu_1|||",
		"approval_decision||||||rejected|human|Edit|toolu_2|||",
		"approval_decision||||||approved|human|Bash|toolu_3|||",
		"interruption|||||||human|||||",
		"interruption|||||||human|||||",
		"hook_run|PostToolUse|tool.call|success|||||Bash|toolu_1|||",
		"hook_run|Stop||success|||||||||",
		"hook_run|Stop||error|||||||||",
		"hook_run|Stop|||||||||||",
		"hook_run|Stop||error|||||||||",
		"hook_run|Stop||blocked|||||||||",
		"hook_run|SessionStart||error|||||||||",
	}, factLines(r))
	b, err := json.Marshal(r.Facts)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "SECRET-OUT")
	assert.NotContains(t, string(b), "secret-cmd")
	for _, f := range r.Facts {
		assert.False(t, f.Timestamp.IsZero(), f.ID)
		assert.NotNil(t, f.Ref, f.ID)
	}
	rejected := 0
	for _, e := range r.Events {
		if e.Rejected {
			rejected++
		}
	}
	assert.Equal(t, 1, rejected, "the user rejection keeps its event flag")
}

func TestCodexFacts(t *testing.T) {
	line := func(at, typ, payload string) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":%q,"payload":%s}`, at, typ, payload)
	}
	r := parseFacts(t, "codex", "/codex/rollout.jsonl",
		line("2026-09-25T00:00:00Z", "session_meta", `{"id":"s","cwd":"/repo"}`),
		line("2026-09-25T00:00:01Z", "event_msg", `{"type":"thread_settings_applied","thread_settings":{"approval_policy":"never","collaboration_mode":{"mode":"default"}}}`),
		line("2026-09-25T00:00:02Z", "turn_context", `{"turn_id":"t1","model":"gpt-5","approval_policy":"on-request","collaboration_mode":{"mode":"plan","settings":{}}}`),
		line("2026-09-25T00:00:02Z", "turn_context", `{"turn_id":"t1","model":"gpt-5","approval_policy":"on-request","collaboration_mode":{"mode":"plan","settings":{}}}`),
		line("2026-09-25T00:00:03Z", "response_item", `{"type":"message","role":"assistant","content":[{"text":"set approval_policy to never and leave plan mode; turn_aborted"}]}`),
		line("2026-09-25T00:00:04Z", "turn_context", `{"turn_id":"t2","model":"gpt-5"}`),
		line("2026-09-25T00:00:05Z", "event_msg", `{"type":"turn_aborted","turn_id":"t2","reason":"interrupted"}`),
		line("2026-09-25T00:00:06Z", "event_msg", `{"type":"turn_aborted","turn_id":"t3","reason":"replaced"}`),
	)
	assert.Equal(t, []string{
		"permission_mode||||never||||||||",
		"plan_mode|||||false|||||||",
		"permission_mode||||on-request||||||t1||",
		"plan_mode|||||true|||||t1||",
		"interruption|||||||unknown|||t2||",
	}, factLines(r))
}

func TestCopilotFacts(t *testing.T) {
	r := parseFacts(t, "copilot", "/copilot/s/events.jsonl",
		`{"id":"s","type":"session.start","timestamp":"2026-09-25T00:00:00Z","data":{"sessionId":"session","context":{"cwd":"/repo"}}}`,
		`{"id":"c","type":"tool.execution_start","timestamp":"2026-09-25T00:00:01Z","data":{"toolCallId":"call1","toolName":"shell","arguments":{}}}`,
		`{"id":"hs","type":"hook.start","timestamp":"2026-09-25T00:00:02Z","data":{"hookInvocationId":"inv1","hookType":"postToolUse","input":{"toolName":"shell","toolArgs":{"command":"SECRET-ARGS"},"toolResult":"SECRET-OUT"}}}`,
		`{"id":"he","type":"hook.end","timestamp":"2026-09-25T00:00:03Z","data":{"hookInvocationId":"inv1","hookType":"postToolUse","success":false}}`,
		`{"id":"h2","type":"hook.start","timestamp":"2026-09-25T00:00:04Z","data":{"hookInvocationId":"inv2","hookType":"agentStop","input":{"stopReason":"end_turn"}}}`,
		`{"id":"pr","type":"permission.requested","timestamp":"2026-09-25T00:00:05Z","data":{"requestId":"req1","permissionRequest":{"kind":"shell","toolCallId":"call1","fullCommandText":"SECRET-ARGS"},"agentMode":"plan","permissionMode":"manual"}}`,
		`{"id":"pc","type":"permission.completed","timestamp":"2026-09-25T00:00:06Z","data":{"requestId":"req1","toolCallId":"call1","result":{"kind":"approved"}}}`,
		`{"id":"pd","type":"permission.completed","timestamp":"2026-09-25T00:00:07Z","data":{"requestId":"req2","toolCallId":"call1","result":{"kind":"denied-interactively-by-user"}}}`,
		`{"id":"pl","type":"session.plan_changed","timestamp":"2026-09-25T00:00:08Z","data":{"operation":"create"}}`,
		`{"id":"ab","type":"abort","timestamp":"2026-09-25T00:00:09Z","data":{"reason":"user initiated"}}`,
		`{"id":"ab","type":"abort","timestamp":"2026-09-25T00:00:09Z","data":{"reason":"user initiated"}}`,
	)
	assert.Equal(t, []string{
		"hook_run|postToolUse|||||||shell|||start|inv1",
		"hook_run|postToolUse||error||||||||finish|inv1",
		"hook_run|agentStop||||||||||start|inv2",
		"permission_mode||||manual||||||||",
		"plan_mode|||||true|||||||",
		"approval_request||||||||shell|call1|||req1",
		"approval_decision||||||approved|unknown|shell|call1|||req1",
		"approval_decision||||||rejected|human|shell|call1|||req2",
		"interruption|||||||human|||||",
	}, factLines(r))
	b, err := json.Marshal(r.Facts)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "SECRET")
}

// A transcript with no host facts leaves the field out of the cache entry.
func TestRecordWithoutFactsOmitsThem(t *testing.T) {
	r := parseFacts(t, "claude", "/claude/s.jsonl", claudeRecord("u", "2026-09-25T00:00:00Z", `"type":"user","message":{"role":"user","content":"hi"}`))
	b, err := json.Marshal(r)
	require.NoError(t, err)
	assert.NotContains(t, string(b), `"facts"`)
}

// A stop hook summary cannot make the parser write facts without bound.
func TestStopHookCountIsBounded(t *testing.T) {
	r := parseFacts(t, "claude", "/claude/s.jsonl", claudeRecord("s", "2026-09-25T00:00:00Z", `"type":"system","subtype":"stop_hook_summary","hookCount":2000000000`))
	assert.Len(t, r.Facts, maxStopHooks)
}

func TestClaudeWorktreeFacts(t *testing.T) {
	r := parseFacts(t, "claude", "/claude/s.jsonl",
		claudeRecord("w1", "2026-09-25T00:00:00Z", `"type":"attachment","attachment":{"type":"environment","snapshot":{"workingDirectory":"/repo","isWorktree":false,"isGitRepo":true}}`),
		claudeRecord("w2", "2026-09-25T00:00:01Z", `"type":"attachment","attachment":{"type":"environment","snapshot":{"workingDirectory":"/repo/.claude/worktrees/x","isWorktree":true}}`),
		// No isWorktree field, and a worktree-state record with no timestamp, give no fact.
		claudeRecord("w3", "2026-09-25T00:00:02Z", `"type":"attachment","attachment":{"type":"environment","snapshot":{"workingDirectory":"/repo"}}`),
		`{"type":"worktree-state","worktreeSession":{"worktreePath":"/repo/.claude/worktrees/x"},"sessionId":"s"}`,
	)
	var got []bool
	for _, f := range r.Facts {
		require.Equal(t, collected.FactWorktree, f.Kind)
		require.NotNil(t, f.Worktree)
		got = append(got, *f.Worktree)
	}
	assert.Equal(t, []bool{false, true}, got)
	b, err := json.Marshal(r.Facts)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "/repo", "a worktree fact keeps no path")
}
