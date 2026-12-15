package sessions

import (
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
)

func parseLines(t *testing.T, source string, lines ...string) map[string]collected.Evidence {
	t.Helper()
	text := strings.Join(lines, "\n") + "\n"
	r, err := Parse(strings.NewReader(text), "/history/s.jsonl", source, int64(len(text)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]collected.Evidence{}
	for _, e := range r.Events {
		out[e.ID] = e
	}
	return out
}

func TestClaudeRecordsSayWhoWroteThem(t *testing.T) {
	events := parseLines(t, "claude",
		`{"type":"user","uuid":"p1","timestamp":"2026-10-01T10:00:00Z","sessionId":"s","turnOrigin":"human","origin":{"kind":"human"},"message":{"role":"user","content":"run the tests in the background"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-10-01T10:00:05Z","sessionId":"s","message":{"id":"m1","role":"assistant","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"toolu_bg","name":"Bash","input":{"command":"go test ./...","run_in_background":true}}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
		`{"type":"user","uuid":"n1","timestamp":"2026-10-01T10:04:00Z","sessionId":"s","turnOrigin":"task_notification","origin":{"kind":"task-notification"},"message":{"role":"user","content":"<task-notification>\n<task-id>b1</task-id>\n<tool-use-id>toolu_bg</tool-use-id>\n<status>completed</status>\n</task-notification>"}}`,
		`{"type":"user","uuid":"c1","timestamp":"2026-10-01T10:05:00Z","sessionId":"s","origin":{"kind":"coordinator"},"message":{"role":"user","content":"carry on"}}`,
		`{"type":"user","uuid":"i1","timestamp":"2026-10-01T10:06:00Z","sessionId":"s","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
		`{"type":"user","uuid":"s1","timestamp":"2026-10-01T10:07:00Z","sessionId":"s","turnOrigin":"sdk","message":{"role":"user","content":"refresh the catalog"}}`,
		`{"type":"user","uuid":"n2","timestamp":"2026-10-01T10:08:00Z","sessionId":"s","origin":{"kind":"task-notification"},"message":{"role":"user","content":"[SYSTEM NOTIFICATION] a subagent finished"}}`,
	)
	// i1 has no origin, but in a transcript whose other records say who
	// wrote them, that only happens to records the harness wrote.
	for id, want := range map[string]bool{"claude:p1:user": true, "claude:n1:user": false, "claude:c1:user": false, "claude:i1:user": false, "claude:s1:user": true, "claude:n2:user": false} {
		if got := events[id].Prompt; got != want {
			t.Errorf("%s prompt = %v, want %v", id, got, want)
		}
	}
	if n := events["claude:n1:user"].Task; n == nil || *n != (collected.TaskNotice{Status: "completed"}) {
		t.Fatalf("task notice %+v", n)
	}
	if events["claude:p1:user"].Task != nil || events["claude:n2:user"].Task == nil {
		t.Fatal("a notification is one by its origin, tagged or not")
	}
	older := parseLines(t, "claude",
		`{"type":"user","uuid":"o1","timestamp":"2026-10-01T10:06:00Z","sessionId":"s","message":{"role":"user","content":"a record from before origins"}}`,
		`{"type":"user","uuid":"o2","timestamp":"2026-10-01T10:07:00Z","sessionId":"s","isMeta":true,"message":{"role":"user","content":"an older meta record"}}`,
	)
	if !older["claude:o1:user"].Prompt || older["claude:o2:user"].Prompt {
		t.Fatalf("older transcript %+v", older)
	}
}

func TestTypedCommandsAndSkillCallsAreInvocations(t *testing.T) {
	events := parseLines(t, "claude",
		`{"type":"user","uuid":"c1","timestamp":"2026-10-01T10:00:00Z","sessionId":"s","turnOrigin":"human","message":{"role":"user","content":"<command-message>pr</command-message>\n<command-name>/pr</command-name>\n<command-args>draft</command-args>"}}`,
		`{"type":"user","uuid":"q1","timestamp":"2026-10-01T10:01:00Z","sessionId":"s","turnOrigin":"human","message":{"role":"user","content":"why does <command-name>/pr</command-name> fail?"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-10-01T10:02:00Z","sessionId":"s","message":{"id":"m1","role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Skill","input":{"skill":"explainer"}}]}}`,
		`{"type":"assistant","uuid":"a2","timestamp":"2026-10-01T10:03:00Z","sessionId":"s","message":{"id":"m2","role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"ls"}}]}}`,
	)
	for id, want := range map[string]string{"claude:c1:user": "pr", "claude:q1:user": "", "claude:a1:tool_call": "explainer", "claude:a2:tool_call": ""} {
		if got := events[id].Invocation; got != want {
			t.Errorf("%s invocation = %q, want %q", id, got, want)
		}
	}
}

func TestADeclinedPermissionPromptIsARejectionNotJustAnError(t *testing.T) {
	events := parseLines(t, "claude",
		`{"type":"assistant","uuid":"a1","timestamp":"2026-10-01T10:00:00Z","sessionId":"s","message":{"id":"m1","role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"rm -rf build"}},{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"go vet ./..."}},{"type":"tool_use","id":"t3","name":"Bash","input":{"command":"curl x"}}]}}`,
		`{"type":"user","uuid":"r1","timestamp":"2026-10-01T10:00:05Z","sessionId":"s","toolDenialKind":"user-rejected","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"declined"}]}}`,
		`{"type":"user","uuid":"r2","timestamp":"2026-10-01T10:00:06Z","sessionId":"s","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","is_error":true,"content":"Exit code 1"}]}}`,
		`{"type":"user","uuid":"r3","timestamp":"2026-10-01T10:00:07Z","sessionId":"s","toolDenialKind":"permission-rule","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t3","is_error":true,"content":"denied by a rule"}]}}`,
	)
	if r := events["claude:r1:tool_result"]; !r.ToolError || !r.Rejected || r.Prompt {
		t.Fatalf("declined call %+v", r)
	}
	for _, id := range []string{"claude:r2:tool_result", "claude:r3:tool_result"} {
		if r := events[id]; !r.ToolError || r.Rejected {
			t.Fatalf("%s %+v", id, r)
		}
	}
}

func TestCodexAndCopilotUserMessagesArePrompts(t *testing.T) {
	codex := parseLines(t, "codex",
		`{"type":"turn_context","timestamp":"2026-10-01T10:00:00Z","payload":{"model":"gpt-5","turn_id":"t1"}}`,
		`{"type":"response_item","timestamp":"2026-10-01T10:00:00Z","payload":{"type":"message","id":"u1","role":"user","content":[{"type":"input_text","text":"which PRs are open?"}]}}`,
		`{"type":"response_item","timestamp":"2026-10-01T10:00:01Z","payload":{"type":"message","id":"u2","role":"user","content":[{"type":"input_text","text":"<user_action>\n  <context>x</context>"}]}}`,
		`{"type":"response_item","timestamp":"2026-10-01T10:00:09Z","payload":{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"Two."}]}}`,
	)
	if !codex["codex:u1:user"].Prompt || codex["codex:u2:user"].Prompt || codex["codex:m1:assistant"].Prompt {
		t.Fatalf("codex %+v", codex)
	}
	copilot := parseLines(t, "copilot",
		`{"type":"session.start","id":"e0","timestamp":"2026-10-01T10:00:00Z","data":{"sessionId":"c"}}`,
		`{"type":"user.message","id":"e1","timestamp":"2026-10-01T10:00:01Z","data":{"content":"fix the build"}}`,
	)
	if !copilot["copilot:e1:user"].Prompt {
		t.Fatalf("copilot %+v", copilot)
	}
}
