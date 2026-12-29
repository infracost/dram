package sessions

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCopilotEvidenceAndNativeUsage(t *testing.T) {
	data := `{"id":"s","type":"session.start","timestamp":"2026-09-25T00:00:00Z","data":{"sessionId":"session","copilotVersion":"1.0.11","context":{"cwd":"/repo"}}}
{"id":"u","type":"user.message","timestamp":"2026-09-25T00:00:01Z","data":{"content":"Fix bug"}}
{"id":"c","type":"tool.execution_start","timestamp":"2026-09-25T00:00:02Z","data":{"toolCallId":"call","toolName":"shell","arguments":{"command":"go test ./..."}}}
{"id":"t","type":"tool.execution_complete","timestamp":"2026-09-25T00:00:03Z","data":{"toolCallId":"call","success":false,"result":{"content":"FAIL regression"}}}
{"id":"a","type":"assistant.message","timestamp":"2026-09-25T00:00:04Z","data":{"content":"Done","outputTokens":900}}
{"id":"usage","type":"assistant.usage","timestamp":"2026-09-25T00:00:04Z","data":{"apiCallId":"req","model":"claude-sonnet-5","inputTokens":100,"outputTokens":20,"cacheReadTokens":80,"cost":1}}
`
	r, err := Parse(strings.NewReader(data), "/copilot/events.jsonl", "copilot", int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if r.Meta.Cwd != "/repo" || len(r.Events) != 4 || len(r.Usage) != 1 {
		t.Fatal(r)
	}
	e := r.Events[2]
	if e.Role != "tool_result" || !strings.Contains(e.Text, "FAIL regression") || !e.ToolError {
		t.Fatal(e)
	}
	u := r.Usage[0]
	if !strings.Contains(string(u.Native), `"cost":1`) || u.UnpricedReason == "" || !u.Tokens.Empty() {
		t.Fatal("guessed billing semantics", u)
	}
}

func TestCopilotResultRepeatsOnlyMaxResultCallRunes(t *testing.T) {
	// A long tool call must be repeated in the result up to MaxResultCall,
	// as Claude and Codex do, so failed calls match their tool call.
	command := "echo hi > notes.txt " + strings.Repeat("x", 2000)
	args, _ := json.Marshal(map[string]string{"command": command})
	data := fmt.Sprintf(`{"id":"s","type":"session.start","timestamp":"2026-09-25T00:00:00Z","data":{"sessionId":"session","context":{"cwd":"/repo"}}}
{"id":"c","type":"tool.execution_start","timestamp":"2026-09-25T00:00:02Z","data":{"toolCallId":"call","toolName":"bash","arguments":%s}}
{"id":"t","type":"tool.execution_complete","timestamp":"2026-09-25T00:00:03Z","data":{"toolCallId":"call","success":false,"result":{"content":"permission denied"}}}
`, string(args))
	r, err := Parse(strings.NewReader(data), "/copilot/events.jsonl", "copilot", int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Events) != 2 {
		t.Fatalf("got %d events, want 2", len(r.Events))
	}
	call := r.Events[0].Text
	result := r.Events[1].Text
	want := Truncate(call, MaxResultCall)
	if got := ResultCall(result); got != want {
		t.Fatalf("ResultCall repeated %d runes, want %d (call %d runes)", len([]rune(got)), len([]rune(want)), len([]rune(call)))
	}
}

func TestCopilotResultRedactsLikeEvidence(t *testing.T) {
	// A credential inside the first MaxResultCall runes must be masked before
	// the call is repeated in the result, so failed[ResultCall(e.Text)] in
	// tasks/shell.go matches the tool call's redacted key.
	secret := "sk-" + strings.Repeat("A", 40)
	command := "export API_KEY=" + secret + " ; echo " + strings.Repeat("x", 1900)
	args, _ := json.Marshal(map[string]string{"command": command})
	data := fmt.Sprintf(`{"id":"s","type":"session.start","timestamp":"2026-09-25T00:00:00Z","data":{"sessionId":"session","context":{"cwd":"/repo"}}}
{"id":"c","type":"tool.execution_start","timestamp":"2026-09-25T00:00:02Z","data":{"toolCallId":"call","toolName":"bash","arguments":%s}}
{"id":"t","type":"tool.execution_complete","timestamp":"2026-09-25T00:00:03Z","data":{"toolCallId":"call","success":false,"result":{"content":"permission denied"}}}
`, string(args))
	r, err := Parse(strings.NewReader(data), "/copilot/events.jsonl", "copilot", int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	callKey := Truncate(r.Events[0].Text, MaxResultCall)
	resultKey := ResultCall(r.Events[1].Text)
	if callKey != resultKey {
		t.Fatalf("result call key does not match redacted evidence call key (%d vs %d runes)", len([]rune(resultKey)), len([]rune(callKey)))
	}
	if strings.Contains(resultKey, secret) {
		t.Fatal("credential leaked into result call key")
	}
}
