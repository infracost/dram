package tasks

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
)

func TestShellArgvReadsCommandsNotTheTextTheyCarry(t *testing.T) {
	for _, tc := range []struct {
		script string
		want   [][]string
	}{
		{"cd repo && FOO=1 timeout 60 gh pr view 12 --json state | jq .", [][]string{{"cd", "repo"}, {"gh", "pr", "view", "12", "--json", "state"}, {"jq", "."}}},
		{"python3 - <<'EOF'\nimport os\nprint(1)\nEOF\ngit commit -qm x", [][]string{{"python3", "-"}, {"git", "commit", "-qm", "x"}}},
		{"for r in a b; do gh pr view $r; done; X=$(date)", [][]string{{"gh", "pr", "view", "$r"}, {"date"}}},
		{"gh pr create --body \"Summary\n- adds foo\nFix the jo@corp.com thing\"", [][]string{{"gh", "pr", "create", "--body", "Summary\n- adds foo\nFix the jo@corp.com thing"}}},
		{"git commit -m 'one\ntwo; rm -rf /'", [][]string{{"git", "commit", "-m", "one\ntwo; rm -rf /"}}},
		{"cat <<< hello && git status", [][]string{{"cat"}, {"git", "status"}}},
		{"echo $((1<<2)); git log", [][]string{{"echo"}, {"git", "log"}}},
		{"go test ./... 2>&1 | tail -20 # run the tests", [][]string{{"go", "test", "./..."}, {"tail", "-20"}}},
		{"uv run pytest -q", [][]string{{"pytest", "-q"}}},
	} {
		if got := ShellArgv(bash(tc.script)); fmt.Sprintf("%q", got) != fmt.Sprintf("%q", tc.want) {
			t.Errorf("%q:\n got %q\nwant %q", tc.script, got, tc.want)
		}
	}
	if ShellArgv(`Read {"file_path":"a.go"}`) != nil {
		t.Fatal("not a shell call")
	}
}

func TestChangesFilesByEditToolOrAShellWrite(t *testing.T) {
	call := func(text string) *collected.Evidence { return &collected.Evidence{Role: "tool_call", Text: text} }
	for _, tc := range []struct {
		call string
		want bool
	}{
		{`Edit {"file_path":"a.go"}`, true},
		{bash("go test ./... && git commit -qm x"), true},
		{bash("git -C repo commit -qm x"), true},
		{bash("git -c user.name=x rebase main"), true},
		{bash("sed -i s/a/b/ a.go"), true},
		{bash("gofmt -w ."), true},
		{bash("echo hi > notes.txt"), true},
		{bash("rm -rf build"), true},
		{bash("go build ./... 2>/dev/null >&2"), false},
		{bash("gofmt -l ."), false},
		{bash("git status && git log -1"), false},
		{bash("gh pr create --body \"$(cat <<'EOF'\nthen git push origin main\nEOF\n)\""), false},
		{bash("gh pr create --body \"run: git commit -am x > out\""), false},
	} {
		if got := ChangesFiles([]*collected.Evidence{call(tc.call)}); got != tc.want {
			t.Errorf("%s: %v", tc.call, got)
		}
	}
	edit := `Edit {"file_path":"a.go"}`
	failed := &collected.Evidence{Role: "tool_result", ToolError: true, Text: sessions.ToolCallPrefix + edit + sessions.ToolResultPrefix + "declined"}
	if ChangesFiles([]*collected.Evidence{call(edit), failed}) {
		t.Fatal("a failed or declined edit changed nothing")
	}
	if ChangesFiles([]*collected.Evidence{{Role: "tool_result", Text: edit}}) {
		t.Fatal("only calls change files")
	}
}

func TestChangesFilesIgnoresFailedLongCopilotCall(t *testing.T) {
	command := "echo hi > notes.txt " + strings.Repeat("x", 2000)
	args, _ := json.Marshal(map[string]string{"command": command})
	data := fmt.Sprintf(`{"id":"s","type":"session.start","timestamp":"2026-09-25T00:00:00Z","data":{"sessionId":"session","context":{"cwd":"/repo"}}}
{"id":"c","type":"tool.execution_start","timestamp":"2026-09-25T00:00:02Z","data":{"toolCallId":"call","toolName":"bash","arguments":%s}}
{"id":"t","type":"tool.execution_complete","timestamp":"2026-09-25T00:00:03Z","data":{"toolCallId":"call","success":false,"result":{"content":"permission denied"}}}
`, string(args))
	r, err := sessions.Parse(strings.NewReader(data), "/copilot/events.jsonl", "copilot", int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	events := make([]*collected.Evidence, 0, len(r.Events))
	for i := range r.Events {
		events = append(events, &r.Events[i])
	}
	if ChangesFiles(events) {
		t.Fatal("a failed Copilot call with a long command changed nothing")
	}
}
