package sessions

import (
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
