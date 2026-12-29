// Package sessions finds and parses agent session history.
package sessions

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
)

// ParserVersion keys the parse cache and is saved on every collected. Raise it
// by one whenever the parser would read the same file differently; every
// file is parsed again once.
const ParserVersion = "18"

// A tool result record reads ToolCallPrefix, the call, ToolResultPrefix and
// the output, then a line starting ToolErrorMarker if the call failed. A
// result whose call was never recorded names UnknownToolCall.
const (
	ToolCallPrefix   = "CALL: "
	ToolResultPrefix = "\nRESULT: "
	ToolErrorMarker  = "TOOL_ERROR"
	UnknownToolCall  = "unknown"
	// MaxResultCall is how many runes of its call a tool result repeats.
	MaxResultCall = 1800
)

// ResultCall is the call a tool result's text repeats: its tool call's text
// cut to MaxResultCall runes.
func ResultCall(text string) string {
	call, _, _ := strings.Cut(strings.TrimPrefix(text, ToolCallPrefix), ToolResultPrefix)
	return call
}

// Record is one parsed transcript, and the parse cache format.
type Record struct {
	Meta   collected.SessionMeta  `json:"meta"`
	Events []collected.Evidence   `json:"events"`
	Facts  []collected.Fact       `json:"facts,omitzero"`
	Usage  []collected.Usage      `json:"usage"`
	Issues []collected.ParseIssue `json:"issues"`
	// Last is when the transcript's newest line was written, whether or not
	// it became an event: a session that only ran a built-in command has
	// none, but still happened then.
	Last time.Time `json:"last,omitzero"`
	// Observations are kept apart from Events, before harness messages are
	// left out and tool calls flattened.
	Observations []collected.Observation `json:"observations,omitzero"`
}

func Parse(reader io.Reader, path, source string, limit int64) (Record, error) {
	return parseLog(reader, path, source, limit)
}

// logLine is a Claude, Codex or Copilot log line; Claude nests a message,
// Codex a payload and Copilot its data.
type logLine struct {
	Type, Subtype, UUID, Role, Model, ID, Name, Originator string
	Cwd, SessionID, Entrypoint, GitBranch                  string
	APICallID, ProviderCallID, ToolName, ToolCallID        string
	Timestamp                                              logTime
	Success                                                *bool
	Message, Payload                                       *logLine
	Content, Usage, Arguments, Input, Output, Source, Data json.RawMessage
	CompactMetadata                                        struct{ Trigger, PreTokens json.RawMessage }
	Error                                                  struct{ Code string }
	Git                                                    struct{ Branch string }
	Context                                                struct{ Cwd, Branch string }
	Result                                                 struct{ Content, Kind string }
	Info                                                   *struct {
		Last   json.RawMessage `json:"last_token_usage"`
		Total  json.RawMessage `json:"total_token_usage"`
		Window int64           `json:"model_context_window"`
	}
	CodexSessionID string `json:"session_id"`
	ForkedFromID   string `json:"forked_from_id"`
	TurnID         string `json:"turn_id"`
	ResponseID     string `json:"response_id"`
	CallID         string `json:"call_id"`
	// TurnOrigin and Origin say who wrote a Claude user record: human or
	// sdk for a prompt, task_notification for a background task's end.
	TurnOrigin string `json:"turnOrigin"`
	Origin     struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	IsMeta         bool   `json:"isMeta"`
	IsSidechain    bool   `json:"isSidechain"`
	ToolDenialKind string `json:"toolDenialKind"`
	factFields
}

type message struct {
	id, role, text, turn string
	at                   time.Time
	ref                  *collected.Ref
	toolError            bool
	prompt, rejected     bool
	// unmarked is a prompt only because its record carries no origin.
	unmarked   bool
	invocation string
	// callID is the call a Claude tool result answers.
	callID string
	task   *collected.TaskNotice
}

// transcript collects a session as its lines are read.
type transcript struct {
	source, path, stem, model, turn string
	rec                             Record
	seen                            map[string]bool
	calls                           map[string]string
	tools                           map[string]string // tool name by call id
	reads                           map[string]string // call id to path
	usage                           map[string]int    // Claude usage by message id
	snapshots                       []collected.Usage // Codex cumulative counters
	forked, described               bool
	models, skills, commands        []string
	// marked is set when any Claude record says who wrote it. unmarked are
	// the events taken as prompts only because their record had no origin.
	marked   bool
	unmarked []int
}

func newTranscript(path, source string) *transcript {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	t := &transcript{source: source, path: path, stem: stem, model: "unknown", seen: map[string]bool{}, calls: map[string]string{}, tools: map[string]string{}, usage: map[string]int{}}
	sid := stem
	if source == config.Copilot {
		sid = filepath.Base(filepath.Dir(path))
	}
	t.rec = Record{Meta: collected.SessionMeta{Source: source, Path: path, SourceSessionID: sid, Cwd: ""}, Events: []collected.Evidence{}, Usage: []collected.Usage{}, Issues: []collected.ParseIssue{}}
	return t
}

func parseLog(r io.Reader, path, source string, limit int64) (Record, error) {
	t := newTranscript(path, source)
	if limit >= 0 {
		r = io.LimitReader(r, limit+1)
	}
	br := bufio.NewReader(r)
	for n, read := int64(1), int64(0); ; n++ {
		raw, err := br.ReadBytes('\n')
		read += int64(len(raw))
		if len(raw) == 0 {
			if err != nil && err != io.EOF {
				return Record{}, err
			}
			break
		}
		if limit >= 0 && read > limit {
			break
		}
		if source == config.Copilot && !bytes.HasSuffix(raw, []byte{'\n'}) {
			t.rec.Issues = append(t.rec.Issues, collected.ParseIssue{Line: &n, Kind: "partial_final_line"})
			break
		}
		var l logLine
		if decodeLenient(raw, &l) != nil {
			if source == config.Copilot {
				t.rec.Issues = append(t.rec.Issues, collected.ParseIssue{Line: &n, Kind: "invalid_json"})
			} else {
				t.issue(n, "invalid JSON / partial write")
			}
			continue
		}
		m := message{at: time.Time(l.Timestamp), ref: &collected.Ref{Path: path, Line: n, SHA256: collected.Hash(raw)}}
		if m.at.After(t.rec.Last) {
			t.rec.Last = m.at
		}
		switch source {
		case config.Codex:
			t.codexLine(l, &m)
		case config.Copilot:
			t.copilotLine(l, &m, raw)
		default:
			t.claudeLine(l, &m)
		}
		t.message(m)
	}
	if source == config.Copilot {
		return t.copilotFinish()
	}
	return t.finishRecord(), nil
}

func (t *transcript) issue(line int64, reason string) {
	t.rec.Issues = append(t.rec.Issues, collected.ParseIssue{Line: &line, Reason: reason})
}

func (t *transcript) addBranch(branch string) {
	if branch = strings.TrimSpace(branch); branch != "" && !slices.Contains(t.rec.Meta.GitBranches, branch) {
		t.rec.Meta.GitBranches = append(t.rec.Meta.GitBranches, branch)
	}
}

func (t *transcript) contextEvent(id string, m message, s *collected.ContextSignal) {
	t.rec.Events = append(t.rec.Events, collected.Evidence{ID: id, Timestamp: m.at, Role: "context_event", Text: "Recorded context telemetry: " + collected.Encode(s), ContextSignal: s, Ref: m.ref, Turn: rawString(m.turn), Tags: []string{"context_management"}})
}

// signal records context telemetry the agent logged, once per key.
func (t *transcript) signal(key string, m message, s *collected.ContextSignal) {
	if key = "context:" + key; !t.seen[key] {
		t.seen[key] = true
		t.contextEvent(t.source+":"+key, m, s)
	}
}

func contextLimit(codes ...string) *collected.ContextSignal {
	if slices.Contains(codes, "context_length_exceeded") {
		return &collected.ContextSignal{Kind: collected.ContextLimit, Recorded: ptr(true), Code: "context_length_exceeded"}
	}
	return nil
}

var commandName = regexp.MustCompile(`<command-name>/?([^<\s]+)</command-name>`)

// message records m once per id and role, leaving out user messages the
// harness wrote (though a slash command they name is kept).
func (t *transcript) message(m message) {
	if m.role == "user" && strings.HasPrefix(m.text, "This session is being continued from a previous conversation") {
		m.role = "context_summary"
	}
	if m.text == "" || !slices.Contains([]string{"user", "assistant", "tool_call", "tool_result", "context_summary"}, m.role) {
		return
	}
	if m.role == "user" {
		if c := commandName.FindStringSubmatch(m.text); len(c) > 1 {
			t.commands = append(t.commands, c[1])
			if m.prompt && strings.HasPrefix(strings.TrimSpace(m.text), "<command-message>") {
				m.invocation = c[1]
			}
		}
		for _, prefix := range []string{"<environment_context>", "<permissions instructions>", "<system-reminder>", "<local-command-caveat>", "<command-name>", "<local-command-stdout>", "# AGENTS.md instructions"} {
			if strings.HasPrefix(strings.TrimSpace(m.text), prefix) {
				return
			}
		}
	}
	key := m.id
	if key == "" {
		key = collected.Fingerprint([]any{m.at, m.role, m.text})
	}
	if t.seen[key+"\x00"+m.role] {
		return
	}
	t.seen[key+"\x00"+m.role] = true
	e := newEvidence(t.source+":"+key+":"+m.role, m.at, m.role, m.ref, m.text)
	e.Turn, e.ToolError = rawString(m.turn), m.toolError && m.role == "tool_result"
	e.Prompt, e.Task, e.Invocation = m.prompt && m.role == "user", m.task, m.invocation
	e.Rejected = m.rejected && e.ToolError
	if e.Prompt && m.unmarked {
		t.unmarked = append(t.unmarked, len(t.rec.Events))
	}
	t.rec.Events = append(t.rec.Events, e)
}

// finish sets what depends on the whole transcript. Workflow fields are set
// only when observed.
func (t *transcript) finish() Record {
	if t.marked {
		// A transcript that says who wrote its records leaves no origin
		// only on ones the harness wrote, such as an interruption.
		for _, i := range t.unmarked {
			t.rec.Events[i].Prompt = false
		}
	}
	meta := &t.rec.Meta
	meta.Models = append([]string{}, unique(t.models)...)
	meta.Skills, meta.Commands = unique(t.skills), unique(t.commands)
	meta.SessionID = t.source + ":" + meta.SourceSessionID
	sub := strings.Contains(filepath.ToSlash(t.path), "/subagents/")
	if sub {
		meta.SessionID += ":" + t.stem
	}
	meta.Subagent = sub || kindOf(meta.Origin) == '{'
	return t.rec
}

// maxEventText is how many runes of a message an event keeps.
const maxEventText = 18000

// newEvidence keeps a message's text truncated and redacted, and tags it.
func newEvidence(id string, at time.Time, role string, ref *collected.Ref, text string) collected.Evidence {
	return collected.Evidence{ID: id, Timestamp: at, Role: role, Ref: ref, Text: Clip(text, maxEventText), Truncated: ptr(utf8.RuneCountInString(text) > maxEventText), Tags: classify(Truncate(text, maxEventText))}
}

var tagPatterns = []struct {
	name, pattern string
	keywords      []string
}{
	{"correction", `\b(regression|failing test|fix the|bug|incorrect|broken)\b`, []string{"regression", "failing test", "fix the", "bug", "incorrect", "broken"}},
	{"verification", `\b(tests? passed|PASS|FAIL|pytest|go test|npm test|exit code)\b`, []string{"test", "pass", "fail", "exit code"}},
}
var tagRegex = func() []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, len(tagPatterns))
	for _, p := range tagPatterns {
		out = append(out, regexp.MustCompile("(?i)"+p.pattern))
	}
	return out
}()

var foldToASCII = strings.NewReplacer("ſ", "s", "K", "k")

func classify(text string) []string {
	out := []string{}
	lower := foldToASCII.Replace(strings.ToLower(text))
	for i, r := range tagRegex {
		candidate := false
		for _, k := range tagPatterns[i].keywords {
			if strings.Contains(lower, k) {
				candidate = true
				break
			}
		}
		if candidate && r.MatchString(text) {
			out = append(out, tagPatterns[i].name)
		}
	}
	return out
}

// flatten is the text in content: a string, the lines of a list, or an
// object's text, content or output.
func flatten(raw json.RawMessage) string {
	switch kindOf(raw) {
	case '"':
		return stringOf(raw)
	case '[':
		var parts []json.RawMessage
		_ = json.Unmarshal(raw, &parts)
		lines := make([]string, 0, len(parts))
		for _, p := range parts {
			lines = append(lines, flatten(p))
		}
		return strings.Join(lines, "\n")
	case '{':
		var o struct{ Text, Content, Output json.RawMessage }
		_ = json.Unmarshal(raw, &o)
		for _, v := range []json.RawMessage{o.Text, o.Content, o.Output} {
			if v != nil {
				return flatten(v)
			}
		}
	}
	return ""
}

var intentLabels = []*regexp.Regexp{
	regexp.MustCompile(`\*\*Title:\*\*\s*([^\n]+)`),
	regexp.MustCompile(`\*\*Issue:\*\*\s*([^\n]+)`),
}

func Intent(s string) string {
	for _, r := range intentLabels {
		if m := r.FindStringSubmatch(s); len(m) > 1 {
			return m[1]
		}
	}
	return Truncate(s, 1200)
}

// logTime is an agent log timestamp, or the zero time. Logs write a string
// in one of these layouts, or Unix seconds or milliseconds.
type logTime time.Time

func (t *logTime) UnmarshalJSON(b []byte) error {
	*t = logTime(parseLogTime(b))
	return nil
}

func parseLogTime(raw json.RawMessage) time.Time {
	if kindOf(raw) == '"' {
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999", "2006-01-02"} {
			if t, err := time.Parse(layout, stringOf(raw)); err == nil {
				return t.UTC()
			}
		}
		return time.Time{}
	}
	var n float64
	if json.Unmarshal(raw, &n) != nil || n == 0 {
		return time.Time{}
	}
	if n > 1e11 {
		return time.UnixMilli(int64(n)).UTC()
	}
	return time.Unix(int64(n), 0).UTC()
}

// decodeLenient reads foreign JSON: a value of an unexpected type leaves its
// field zero, and only malformed JSON fails.
func decodeLenient(raw []byte, v any) error {
	err := json.Unmarshal(raw, v)
	if typeErr := (*json.UnmarshalTypeError)(nil); errors.As(err, &typeErr) {
		return nil
	}
	return err
}

// kindOf is the first byte of a JSON value, or 0 for none.
func kindOf(raw json.RawMessage) byte {
	if raw = bytes.TrimLeft(raw, " \t\r\n"); len(raw) == 0 {
		return 0
	}
	return raw[0]
}

func nonEmptyObject(raw json.RawMessage) bool {
	var o map[string]json.RawMessage
	return kindOf(raw) == '{' && json.Unmarshal(raw, &o) == nil && len(o) > 0
}

// rawString is s as a JSON string, or nil when s is empty.
func rawString(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	b, _ := json.Marshal(s)
	return b
}

func stringOf(raw json.RawMessage) string {
	var s string
	if kindOf(raw) == '"' {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

// unique is s sorted without repeats, nil when s is empty.
func unique(s []string) []string { return slices.Compact(slices.Sorted(slices.Values(s))) }

func ptr[T any](v T) *T { return &v }
