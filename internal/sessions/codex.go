package sessions

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/collected"
)

// tokenCounts are normalized counts; input includes cache reads and writes.
type tokenCounts struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

func codexTokens(raw json.RawMessage) tokenCounts {
	var t tokenCounts
	_ = decodeLenient(raw, &t)
	return t
}

func (t *tokenCounts) fields() []*int64 {
	return []*int64{&t.InputTokens, &t.CachedInputTokens, &t.CacheWriteInputTokens, &t.OutputTokens, &t.ReasoningOutputTokens, &t.TotalTokens}
}

func (t tokenCounts) report() collected.Tokens {
	return collected.Tokens{InputTokens: &t.InputTokens, CachedInputTokens: &t.CachedInputTokens, CacheWriteInputTokens: &t.CacheWriteInputTokens, OutputTokens: &t.OutputTokens, ReasoningOutputTokens: &t.ReasoningOutputTokens, TotalTokens: &t.TotalTokens}
}

// delta is the usage between two cumulative counters. A counter that went
// down is ambiguous and gives none.
func delta(current tokenCounts, previous *tokenCounts) (*tokenCounts, string) {
	if previous == nil {
		return &current, "first_snapshot"
	}
	c, p := current.fields(), previous.fields()
	for i := range c {
		if *c[i] -= *p[i]; *c[i] < 0 {
			return nil, "counter_decrease"
		}
	}
	return &current, "delta"
}

// Codex records shell exits as an exit_code field inside output chunks (the
// last one wins when a command streams several) or as "Exit code: N" text.
var codexExit = regexp.MustCompile(`(?:"exit_code"\s*:\s*|(?m:^)(?:Process exited with code|Exit code:)\s*)(-?\d+)`)

func (t *transcript) codexLine(l logLine, m *message) {
	p := cmp.Or(l.Payload, &logLine{})
	switch l.Type {
	case "session_meta":
		// A forked rollout, such as a subagent's, replays its parent's
		// session_meta after its own, so only the first one describes it.
		if t.described {
			return
		}
		t.described = true
		meta := &t.rec.Meta
		meta.Cwd, meta.Origin = p.Cwd, p.Source
		if p.ForkedFromID != "" {
			meta.ForkedFromID, t.forked = rawString(p.ForkedFromID), true
		}
		if p.Originator != "" {
			meta.Originator = rawString(p.Originator)
		}
		meta.SourceSessionID = cmp.Or(p.ID, p.CodexSessionID, t.stem)
		t.addBranch(p.Git.Branch)
	case "turn_context":
		t.model, t.turn = cmp.Or(p.Model, t.model), p.TurnID
		t.models = append(t.models, t.model)
	case "token_usage_record":
		usage := json.RawMessage(cmp.Or(string(p.Usage), "{}"))
		t.rec.Usage = append(t.rec.Usage, collected.Usage{ID: p.ResponseID, Basis: "response_id", Native: usage, Tokens: codexTokens(usage).report(), Timestamp: m.at, Ref: m.ref, Model: t.model, Turn: rawString(p.TurnID)})
	case "event_msg":
		if p.Type == "token_count" && p.Info != nil {
			total := json.RawMessage(cmp.Or(string(p.Info.Total), "{}"))
			t.snapshots = append(t.snapshots, collected.Usage{Native: total, Snapshot: total, LastNative: p.Info.Last, Timestamp: m.at, Ref: m.ref, Model: t.model, Turn: rawString(t.turn)})
		}
	case "response_item":
		m.id = p.ID
		switch p.Type {
		case "message":
			m.role, m.text = p.Role, flatten(p.Content)
			// Codex wraps the user records it writes itself in a tag, such
			// as <environment_context>, and marks no prompt otherwise, so a
			// prompt that starts with a tag of its own is missed.
			m.prompt = p.Role == "user" && !strings.HasPrefix(strings.TrimSpace(m.text), "<")
			if p.Role == "user" {
				t.codexLoads(p.Content, m, p.ID)
			}
		case "function_call", "custom_tool_call":
			args := p.Arguments
			if args == nil {
				args = p.Input
			}
			// A custom exec call runs a script, so only plain shell calls
			// can show a read.
			if p.Type == "function_call" && slices.Contains([]string{"shell", "shell_command", "exec_command"}, p.Name) {
				command, dir := codexShell(args)
				if path, ok := catPath(command); ok {
					t.pendRead(p.CallID, path, cmp.Or(dir, t.rec.Meta.Cwd))
				}
			}
			m.role, m.text, m.id = "tool_call", p.Name+" "+flatten(args), p.CallID
			t.calls[p.CallID], t.tools[p.CallID] = m.text, p.Name
		case "function_call_output", "custom_tool_call_output":
			m.role, m.text, m.id = "tool_result", flatten(p.Output), cmp.Or(p.CallID, "None")+":result"
			exits := codexExit.FindAllStringSubmatch(m.text, -1)
			m.toolError = len(exits) > 0 && exits[len(exits)-1][1] != "0"
			// exec_command writes its exit code line before the output, so a
			// later line can be the file's own text. A JSON exit_code field
			// is never the file's text, which JSON escapes; the last one wins.
			read := false
			if len(exits) > 0 {
				exit := exits[0]
				if strings.HasPrefix(exit[0], `"`) {
					exit = exits[len(exits)-1]
				}
				read = exit[1] == "0"
			}
			// A fork copies the call with a new timestamp, so the call id,
			// not the line hash, names the read.
			t.readDone(p.CallID, read, m, p.CallID)
			if call := t.calls[p.CallID]; call != "" {
				m.text = ToolCallPrefix + Truncate(call, 1800) + ToolResultPrefix + m.text
			}
		}
	}
	t.codexFacts(l, p, *m)
	m.turn = t.turn
	// Context is a compaction, a context-limit error, or the last request's
	// input against the window; cumulative session totals never count.
	s := contextLimit(l.Error.Code, p.Error.Code)
	if l.Type == "compacted" {
		s = &collected.ContextSignal{Kind: collected.Compaction, Recorded: ptr(true), Trigger: rawString("unknown")}
	}
	var total json.RawMessage
	if info := p.Info; p.Type == "token_count" && info != nil {
		total = info.Total
		var last struct {
			InputTokens *int64 `json:"input_tokens"`
		}
		_ = decodeLenient(info.Last, &last)
		if n := last.InputTokens; l.Type == "event_msg" && info.Window > 0 && n != nil && *n >= 0 {
			s = &collected.ContextSignal{Kind: collected.ContextSample, Basis: "last_request_input_proxy", InputTokens: n, ContextLimit: &info.Window, Fraction: ptr(float64(*n) / float64(info.Window)), OccupancyKnown: ptr(false)}
			t.signal(collected.Fingerprint([]any{t.source, s, t.turn, total}), *m, s)
			return
		}
	}
	if s != nil {
		t.signal(collected.Fingerprint([]any{t.source, m.at, s, total}), *m, s)
	}
}

// codexUsage prefers per-request records, reconciled against the last
// cumulative counter, and otherwise takes the deltas between counters.
func (t *transcript) codexUsage() {
	if len(t.rec.Usage) == 0 {
		t.cumulativeUsage()
	}
	// A record without an id is named by its counts, so its copy in a
	// resumed session's log gets the same id.
	for i := range t.rec.Usage {
		u := &t.rec.Usage[i]
		if u.ID == "" {
			hashed := u.Snapshot
			if hashed == nil {
				hashed = u.Native
			}
			u.ID = collected.Fingerprint([]any{t.rec.Meta.SourceSessionID, hashed})
		}
		u.ID = "codex:" + u.ID
	}
}

// cumulativeUsage takes the deltas between counters. A first counter that
// carries history from before the session counts only its last request.
func (t *transcript) cumulativeUsage() {
	var prev *tokenCounts
	for _, u := range t.snapshots {
		current := codexTokens(u.Snapshot)
		d, status := delta(current, prev)
		prev = &current
		if d == nil {
			t.issue(u.Ref.Line, status+"; excluded ambiguous decrease")
			continue
		}
		if status == "delta" {
			u.Native, _ = json.Marshal(d)
		}
		inherited := nonEmptyObject(u.LastNative)
		if status == "first_snapshot" && inherited && codexTokens(u.LastNative) != current {
			u.Native, status = u.LastNative, "first_snapshot_inherited_baseline_excluded"
			t.issue(u.Ref.Line, "First cumulative snapshot includes prior usage; count last request only, exclude inherited baseline")
		}
		if status == "first_snapshot" && t.forked && !inherited {
			t.issue(u.Ref.Line, "Fork inherited baseline unknown; first snapshot excluded")
			continue
		}
		if tokens := codexTokens(u.Native); tokens != (tokenCounts{}) {
			u.Basis, u.DeltaStatus, u.Tokens = "cumulative_delta", status, tokens.report()
			t.rec.Usage = append(t.rec.Usage, u)
		}
	}
}
