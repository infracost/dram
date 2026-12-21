package sessions

import (
	"cmp"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/infracost/dram/internal/collected"
)

type claudeUsage struct {
	InputTokens         *int64 `json:"input_tokens"`
	CacheRead           int64  `json:"cache_read_input_tokens"`
	CacheCreation       int64  `json:"cache_creation_input_tokens"`
	OutputTokens        int64  `json:"output_tokens"`
	OutputTokensDetails struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

// tokens counts cache reads and writes as input, as Codex does.
func (u claudeUsage) tokens() tokenCounts {
	input := u.CacheRead + u.CacheCreation
	if u.InputTokens != nil {
		input += *u.InputTokens
	}
	return tokenCounts{InputTokens: input, CachedInputTokens: u.CacheRead, CacheWriteInputTokens: u.CacheCreation, OutputTokens: u.OutputTokens, ReasoningOutputTokens: u.OutputTokensDetails.ThinkingTokens, TotalTokens: input + u.OutputTokens}
}

func (t *transcript) claudeLine(l logLine, m *message) {
	meta := &t.rec.Meta
	meta.Cwd, meta.SourceSessionID = cmp.Or(meta.Cwd, l.Cwd), cmp.Or(l.SessionID, meta.SourceSessionID)
	if meta.Entrypoint == nil {
		meta.Entrypoint = rawString(l.Entrypoint)
	}
	t.addBranch(l.GitBranch)
	m.id = l.UUID
	if l.Type == "attachment" && l.Attachment != nil {
		t.claudeAttachment(l.Attachment, m)
	}
	if msg := l.Message; msg != nil && (msg.Role == "assistant" || msg.Role == "user") {
		m.role = msg.Role
		t.model = cmp.Or(msg.Model, t.model)
		if t.model != "unknown" {
			t.models = append(t.models, t.model)
		}
		m.text = flatten(msg.Content)
		if kindOf(msg.Content) == '[' {
			t.claudeBlocks(msg.Content, m, cmp.Or(l.Cwd, meta.Cwd))
		}
		t.addClaudeUsage(msg, *m)
		t.marked = t.marked || l.TurnOrigin != "" || l.Origin.Kind != ""
		switch m.role {
		case "user":
			t.claudePrompt(l, m)
		case "tool_result":
			m.rejected = l.ToolDenialKind == "user-rejected"
		}
	}
	s := contextLimit(l.Error.Code)
	if l.Type == "system" && l.Subtype == "compact_boundary" {
		trigger := l.CompactMetadata.Trigger
		if trigger == nil {
			trigger = rawString("unknown")
		}
		s = &collected.ContextSignal{Kind: collected.Compaction, Recorded: ptr(true), Trigger: trigger, PreTokens: l.CompactMetadata.PreTokens, OccupancyKnown: ptr(false)}
	}
	if s != nil {
		key := l.UUID
		if key == "" {
			key = collected.Fingerprint([]any{t.source, m.at, s})
		}
		t.signal(key, *m, s)
	}
	t.claudeFacts(l, *m)
}

// claudeBlocks reads text, tool call and tool result blocks. A message with
// a tool result or call takes that role.
func (t *transcript) claudeBlocks(raw json.RawMessage, m *message, cwd string) {
	var blocks []struct {
		Type, Text, ID, Name string
		Input, Content       json.RawMessage
		ToolUseID            string `json:"tool_use_id"`
		IsError              bool   `json:"is_error"`
	}
	_ = decodeLenient(raw, &blocks)
	chunks := []string{}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			chunks = append(chunks, b.Text)
		case "tool_use":
			// Encode keeps the fields in the order the agent wrote them.
			args := "{}"
			if b.Input != nil {
				args = collected.Encode(b.Input)
			}
			var input struct {
				Skill    string
				FilePath string `json:"file_path"`
				Command  string
			}
			_ = decodeLenient(b.Input, &input)
			if b.Name == "Skill" && input.Skill != "" {
				t.skills = append(t.skills, input.Skill)
				m.invocation = cmp.Or(m.invocation, input.Skill)
			}
			switch b.Name {
			case "Read":
				t.pendRead(b.ID, input.FilePath, cwd)
			case "Bash":
				if path, ok := catPath(input.Command); ok {
					t.pendRead(b.ID, path, cwd)
				}
			}
			t.calls[b.ID], t.tools[b.ID] = b.Name+" "+args, b.Name
			chunks = append(chunks, t.calls[b.ID])
			if m.role != "tool_result" {
				m.role = "tool_call"
			}
		case "tool_result":
			call, ok := t.calls[b.ToolUseID]
			if !ok {
				call = UnknownToolCall
			}
			chunk := ToolCallPrefix + Truncate(call, MaxResultCall) + ToolResultPrefix + flatten(b.Content)
			if b.IsError {
				chunk += "\n" + ToolErrorMarker
				m.toolError = true
			}
			t.readDone(b.ToolUseID, !b.IsError, m, m.id)
			chunks = append(chunks, chunk)
			m.role, m.callID = "tool_result", cmp.Or(m.callID, b.ToolUseID)
		}
	}
	m.text = strings.Join(chunks, "\n")
}

// addClaudeUsage keeps, per message, the streamed chunk with the most output,
// and samples the prompt the first time the message is seen.
func (t *transcript) addClaudeUsage(msg *logLine, m message) {
	if msg.ID == "" || !nonEmptyObject(msg.Usage) {
		return
	}
	var u claudeUsage
	_ = decodeLenient(msg.Usage, &u)
	i, ok := t.usage[msg.ID]
	if !ok {
		if u.InputTokens != nil {
			t.contextEvent("claude:context:"+msg.ID, m, &collected.ContextSignal{Kind: collected.ContextSample, Basis: "request_prompt_tokens", InputTokens: ptr(u.tokens().InputTokens), OccupancyKnown: ptr(true)})
		}
		i = len(t.rec.Usage)
		t.usage[msg.ID] = i
		t.rec.Usage = append(t.rec.Usage, collected.Usage{})
	} else if u.OutputTokens < *t.rec.Usage[i].Tokens.OutputTokens {
		return
	}
	t.rec.Usage[i] = collected.Usage{ID: "claude:" + msg.ID, Basis: "message_id", Native: msg.Usage, Timestamp: m.at, Ref: m.ref, Model: t.model, Tokens: u.tokens().report()}
}

// MeasureContext sets each Claude prompt sample against its model's window,
// left out of Parse so a cached parse serves any catalog, or drops it.
func (r *Record) MeasureContext(window func(model string) int64) {
	models := map[string]string{}
	for _, u := range r.Usage {
		models[u.ID] = u.Model
	}
	kept := r.Events[:0]
	for _, e := range r.Events {
		if s := e.ContextSignal; s != nil && s.Basis == "request_prompt_tokens" {
			limit := window(models[strings.Replace(e.ID, ":context:", ":", 1)])
			if limit == 0 {
				continue
			}
			s.ContextLimit, s.Fraction = &limit, ptr(float64(*s.InputTokens)/float64(limit))
			e.Text = "Recorded context telemetry: " + collected.Encode(s)
		}
		kept = append(kept, e)
	}
	r.Events = kept
}

// claudePrompt marks a user record as a prompt or a task notification, as
// its origin says. A record without one is taken as a prompt unless it is
// meta or a sidechain; finish undoes that when other records have origins.
func (t *transcript) claudePrompt(l logLine, m *message) {
	switch {
	case l.TurnOrigin == "task_notification" || l.Origin.Kind == "task-notification":
		m.task = taskNotice(m.text)
	case l.TurnOrigin != "" || l.Origin.Kind != "":
		m.prompt = l.TurnOrigin == "human" || l.TurnOrigin == "sdk" || l.Origin.Kind == "human"
	default:
		m.prompt, m.unmarked = !l.IsMeta && !l.IsSidechain, true
	}
}

var noticeStatus = regexp.MustCompile(`<status>([^<]*)</`)

func taskNotice(text string) *collected.TaskNotice {
	n := &collected.TaskNotice{}
	if m := noticeStatus.FindStringSubmatch(text); m != nil {
		n.Status = strings.TrimSpace(m[1])
	}
	return n
}
