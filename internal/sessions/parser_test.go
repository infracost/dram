package sessions

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/testutil"
)

func TestTagsComeFromTheStoredText(t *testing.T) {
	long := strings.Repeat("plain words ", 1600)
	for _, c := range []struct {
		text string
		tags []string
		cut  bool
	}{
		{"please fix the bug", []string{"correction"}, false},
		{long + "fix the bug", []string{}, true},
		{"fix the bug " + long, []string{"correction"}, true},
	} {
		line := `{"type":"user","message":{"role":"user","content":` + collected.Encode(c.text) + `},"uuid":"u1","timestamp":"2026-09-25T00:00:00Z","cwd":"/repo","sessionId":"s"}` + "\n"
		r, err := Parse(strings.NewReader(line), "/claude/s.jsonl", "claude", int64(len(line)))
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Events) != 1 {
			t.Fatalf("events %v", r.Events)
		}
		e := r.Events[0]
		if !slices.Equal(e.Tags, c.tags) || *e.Truncated != c.cut {
			t.Fatalf("tags %v truncated %v, want %v %v", e.Tags, *e.Truncated, c.tags, c.cut)
		}
	}
}

func TestEventTextIsRedacted(t *testing.T) {
	line := `{"type":"user","message":{"role":"user","content":"use ghp_abcdefghijklmnopqrst please"},"uuid":"u1","timestamp":"2026-09-25T00:00:00Z","cwd":"/repo","sessionId":"s"}` + "\n"
	r, err := Parse(strings.NewReader(line), "/claude/s.jsonl", "claude", int64(len(line)))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Events) != 1 || r.Events[0].Text != "use [REDACTED] please" {
		t.Fatalf("events %v", r.Events)
	}
}

func classifyByRegexOnly(text string) []string {
	out := []string{}
	for i, r := range tagRegex {
		if r.MatchString(text) {
			out = append(out, tagPatterns[i].name)
		}
	}
	return out
}

func TestClassifyMatchesTheRegexesAlone(t *testing.T) {
	words := []string{"experiment", "Benchmarks", "HYPOTHESIS", "alternative", "compare", "trade-off", "tradeoff", "trade off", "rejected", "ruled out", "decided", "decision", "Instead Of", "recommend", "regression", "failing test", "Fix The", "bug", "debug", "bugs", "incorrect", "broken", "rate limit", "timed out", "timeout", "connection reset", "503", "1503", "429", "command not found", "no such file", "missing dependency", "Permission Denied", "also add", "expand", "additional requirement", "scope", "telescope", "ambition", "workflow", "skill", "runbook", "automation", "reusable", "subagent", "spawn_agent", "background", "autonomous", "unattended", "test passed", "tests passed", "PASS", "passed", "FAIL", "failure", "pytest", "go test", "npm test", "exit code", "teſts paſſed", "PAſS", "ſcope", "Kill", "sKill", "日本語", "_", "-", ".", "\n", " ", "x", "test", "code"}
	rng := rand.New(rand.NewPCG(1, 2))
	texts := append([]string{}, words...)
	for range 5000 {
		var b strings.Builder
		for range 1 + rng.IntN(6) {
			b.WriteString(words[rng.IntN(len(words))])
			b.WriteString([]string{"", " ", "_", "\n", "x", ".", "é"}[rng.IntN(7)])
		}
		texts = append(texts, b.String())
	}
	for _, text := range texts {
		if got, want := classify(text), classifyByRegexOnly(text); !slices.Equal(got, want) {
			t.Fatalf("classify(%q) = %v, regexes alone give %v", text, got, want)
		}
	}
}

func BenchmarkClassify(b *testing.B) {
	text := strings.Repeat("The assistant edited parser.go and ran the formatter on it. ", 300)
	for b.Loop() {
		classify(text)
	}
}

func BenchmarkClassifyRegexOnly(b *testing.B) {
	text := strings.Repeat("The assistant edited parser.go and ran the formatter on it. ", 300)
	for b.Loop() {
		classifyByRegexOnly(text)
	}
}

func TestParsersRecordGitBranches(t *testing.T) {
	cases := []struct {
		source, path, data string
		want               []string
	}{
		{"claude", "/claude/s.jsonl", `{"type":"user","message":{"role":"user","content":"Start"},"uuid":"u1","timestamp":"2026-09-25T00:00:00Z","cwd":"/repo","sessionId":"s","gitBranch":"main"}
{"type":"user","message":{"role":"user","content":"Go on"},"uuid":"u2","timestamp":"2026-09-25T00:01:00Z","cwd":"/repo","sessionId":"s","gitBranch":"feature/x"}
{"type":"user","message":{"role":"user","content":"Again"},"uuid":"u3","timestamp":"2026-09-25T00:02:00Z","cwd":"/repo","sessionId":"s","gitBranch":"main"}
`, []string{"main", "feature/x"}},
		{"codex", "/codex/rollout.jsonl", `{"timestamp":"2026-09-25T00:00:00Z","type":"session_meta","payload":{"id":"c","cwd":"/repo","git":{"branch":"fix/ABC-12","commit_hash":"abc"}}}
`, []string{"fix/ABC-12"}},
		{"copilot", "/copilot/s/events.jsonl", `{"id":"s","type":"session.start","timestamp":"2026-09-25T00:00:00Z","data":{"sessionId":"p","context":{"cwd":"/repo","branch":"topic"}}}
`, []string{"topic"}},
		{"codex", "/codex/none.jsonl", `{"timestamp":"2026-09-25T00:00:00Z","type":"session_meta","payload":{"id":"n","cwd":"/repo"}}
`, nil},
	}
	for _, c := range cases {
		r, err := Parse(strings.NewReader(c.data), c.path, c.source, int64(len(c.data)))
		if err != nil {
			t.Fatal(err)
		}
		got := r.Meta.GitBranches
		if !slices.Equal(got, c.want) || (c.want == nil && got != nil) {
			t.Fatalf("%s branches = %v, want %v", c.source, got, c.want)
		}
	}
}

func TestParserKeepsTheFirstCwdLikePeek(t *testing.T) {
	data := `{"type":"user","message":{"role":"user","content":"Start"},"uuid":"u1","timestamp":"2026-09-25T00:00:00Z","cwd":"/first","sessionId":"s"}
{"type":"user","message":{"role":"user","content":"Go on"},"uuid":"u2","timestamp":"2026-09-25T00:01:00Z","cwd":"/second","sessionId":"s"}
`
	r, err := Parse(strings.NewReader(data), "/claude/s.jsonl", "claude", int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	peeked, err := Peek(path)
	if got := r.Meta.Cwd; err != nil || got != "/first" || peeked != got {
		t.Fatal(got, peeked, err)
	}
}

func TestParserRecordsWorkflowMetadataWithoutChangingEvents(t *testing.T) {
	claude := strings.Join([]string{
		`{"type":"user","uuid":"u1","entrypoint":"sdk-cli","userType":"external","sessionId":"s","timestamp":"2026-09-27T00:00:00Z","message":{"role":"user","content":"<command-name>/triage</command-name>"}}`,
		`{"type":"user","uuid":"u2","timestamp":"2026-09-27T00:00:01Z","message":{"role":"user","content":"Triage my inbox"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-09-27T00:00:02Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Skill","input":{"skill":"inbox-triage"}}]}}`,
		`{"type":"user","uuid":"r1","timestamp":"2026-09-27T00:00:03Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"denied"}]}}`,
	}, "\n") + "\n"
	parsed, err := Parse(strings.NewReader(claude), "/fixture/claude.jsonl", "claude", -1)
	if err != nil {
		t.Fatal(err)
	}
	meta := parsed.Meta
	if string(meta.Entrypoint) != `"sdk-cli"` || !slices.Equal(meta.Commands, []string{"triage"}) || !slices.Equal(meta.Skills, []string{"inbox-triage"}) {
		t.Fatalf("meta = %+v", meta)
	}
	events := parsed.Events
	if len(events) != 3 || events[0].ID != "claude:u2:user" {
		t.Fatalf("slash command wrapper must remain excluded from evidence: %+v", events)
	}
	if !events[2].ToolError || events[1].ToolError {
		t.Fatalf("tool errors = %+v", events)
	}

	codex := strings.Join([]string{
		`{"type":"session_meta","timestamp":"2026-09-27T00:00:00Z","payload":{"id":"c","source":"exec","originator":"codex_exec"}}`,
		`{"type":"response_item","timestamp":"2026-09-27T00:00:01Z","payload":{"type":"function_call","name":"exec","call_id":"x","arguments":"{}"}}`,
		`{"type":"response_item","timestamp":"2026-09-27T00:00:02Z","payload":{"type":"function_call_output","call_id":"x","output":[{"type":"input_text","text":"{\"exit_code\":0}"},{"type":"input_text","text":"{\"exit_code\":2,\"output\":\"boom\"}"}]}}`,
		`{"type":"response_item","timestamp":"2026-09-27T00:00:03Z","payload":{"type":"function_call","name":"exec","call_id":"y","arguments":"{}"}}`,
		`{"type":"response_item","timestamp":"2026-09-27T00:00:04Z","payload":{"type":"function_call_output","call_id":"y","output":"Exit code: 0\nok"}}`,
	}, "\n") + "\n"
	parsed, err = Parse(strings.NewReader(codex), "/fixture/codex.jsonl", "codex", -1)
	if err != nil {
		t.Fatal(err)
	}
	meta = parsed.Meta
	if string(meta.Origin) != `"exec"` || string(meta.Originator) != `"codex_exec"` {
		t.Fatalf("codex meta = %+v", meta)
	}
	results := []collected.Evidence{}
	for _, e := range parsed.Events {
		if e.Role == "tool_result" {
			results = append(results, e)
		}
	}
	if len(results) != 2 || !results[0].ToolError || results[1].ToolError {
		t.Fatalf("codex tool errors = %+v", results)
	}
}

// A forked Codex rollout replays its parent's session_meta after its own;
// the first one describes the session.
func TestALaterCodexSessionMetaIsTheParentsAndIsIgnored(t *testing.T) {
	codex := strings.Join([]string{
		`{"type":"session_meta","timestamp":"2026-09-27T00:00:00Z","payload":{"id":"child","cwd":"/child","source":{"subagent":{"thread_spawn":{"parent_thread_id":"parent","depth":1}}},"originator":"codex_exec","forked_from_id":"parent"}}`,
		`{"type":"session_meta","timestamp":"2026-09-27T00:00:01Z","payload":{"id":"parent","cwd":"/parent","source":"cli","originator":"codex_cli_rs","git":{"branch":"parent-branch"}}}`,
	}, "\n") + "\n"
	parsed, err := Parse(strings.NewReader(codex), "/fixture/fork.jsonl", "codex", -1)
	if err != nil {
		t.Fatal(err)
	}
	m := parsed.Meta
	if m.SessionID != "codex:child" || !m.Subagent || m.Cwd != "/child" || string(m.ForkedFromID) != `"parent"` || string(m.Originator) != `"codex_exec"` || len(m.GitBranches) != 0 {
		t.Fatalf("codex meta = %+v", m)
	}
}

// Agent logs are foreign input: a field of an unexpected type reads as
// unset rather than losing the line.
func TestParserToleratesFieldsOfAnUnexpectedType(t *testing.T) {
	data := `{"type":"user","uuid":"u1","timestamp":1790330400,"isSidechain":"yes","version":7,"message":{"role":"user","content":"Fix the parser"}}
{"type":"assistant","uuid":"a1","timestamp":"2026-09-25T10:00:01Z","message":{"role":"assistant","id":"m","usage":{"input_tokens":"ten","output_tokens":2},"content":[{"type":"text","text":"Done"},7]}}
not json
`
	r, err := Parse(strings.NewReader(data), "/claude/s.jsonl", "claude", -1)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Events) != 3 || !r.Events[0].Timestamp.Equal(testutil.At("2026-09-25T10:00:00+00:00")) || r.Events[2].Text != "Done" {
		t.Fatalf("events %+v meta %+v", r.Events, r.Meta)
	}
	if len(r.Usage) != 1 || *r.Usage[0].Tokens.InputTokens != 0 || *r.Usage[0].Tokens.OutputTokens != 2 {
		t.Fatalf("usage %+v", r.Usage)
	}
	if len(r.Issues) != 1 || *r.Issues[0].Line != 3 {
		t.Fatalf("issues %+v", r.Issues)
	}
}
