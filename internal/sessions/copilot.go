package sessions

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/infracost/dram/internal/collected"
)

func (t *transcript) copilotLine(l logLine, m *message, raw []byte) {
	if m.id = cmp.Or(l.ID, collected.Hash(raw)); t.seen[m.id] {
		m.role = ""
		return
	}
	t.seen[m.id] = true
	var d logLine
	_ = decodeLenient(l.Data, &d)
	meta := &t.rec.Meta
	switch l.Type {
	case "session.start":
		meta.SourceSessionID, meta.Cwd = cmp.Or(d.SessionID, meta.SourceSessionID), d.Context.Cwd
		t.addBranch(d.Context.Branch)
	case "user.message":
		m.role, m.text, m.prompt = "user", flatten(d.Content), true
	case "assistant.message":
		m.role, m.text = "assistant", flatten(d.Content)
	case "tool.execution_start":
		m.role, m.text = "tool_call", d.ToolName+" "+collected.Encode(d.Arguments)
		t.calls[d.ToolCallID], t.tools[d.ToolCallID] = m.text, d.ToolName
		var args struct{ Path, Command string }
		_ = decodeLenient(d.Arguments, &args)
		switch d.ToolName {
		case "view":
			t.pendRead(d.ToolCallID, args.Path, meta.Cwd)
		case "bash":
			if path, ok := catPath(args.Command); ok {
				t.pendRead(d.ToolCallID, path, meta.Cwd)
			}
		}
	case "tool.execution_complete":
		// Copilot marks a bash call successful whatever its exit code.
		ok := d.Success != nil && *d.Success && (!strings.HasPrefix(t.calls[d.ToolCallID], "bash ") || strings.HasSuffix(strings.TrimSpace(d.Result.Content), "<exited with exit code 0>"))
		t.readDone(d.ToolCallID, ok, m, m.id)
		m.role, m.text = "tool_result", ToolCallPrefix+Clip(t.calls[d.ToolCallID], MaxResultCall)+ToolResultPrefix+d.Result.Content
		if m.toolError = d.Success != nil && !*d.Success; m.toolError {
			var e struct{ Error json.RawMessage }
			_ = json.Unmarshal(l.Data, &e)
			m.text += "\n" + ToolErrorMarker + ": " + collected.Encode(e.Error)
		}
	case "assistant.usage":
		model := cmp.Or(d.Model, "unknown")
		t.models = append(t.models, model)
		native := json.RawMessage("{}")
		if kindOf(l.Data) == '{' {
			native = l.Data
		}
		// Only explicit request usage contributes; message.outputTokens is never added.
		t.rec.Usage = append(t.rec.Usage, collected.Usage{ID: "copilot:" + cmp.Or(d.APICallID, d.ProviderCallID, m.id), Timestamp: m.at, Model: model, Ref: m.ref, Native: native, Basis: "native_copilot_usage_unreconciled", UnpricedReason: "Copilot native usage retained; token/cache normalization and account billing not yet verified"})
	}
	t.copilotFacts(l, d, *m)
}

// copilotFinish notes that Copilot usage is kept but not priced.
func (t *transcript) copilotFinish() (Record, error) {
	rec := t.finish()
	rec.Issues = append(rec.Issues, collected.ParseIssue{Kind: "coverage_limit", Message: "Copilot native usage may not be persisted; missing tokens are not zero spend"})
	if rec.Meta.SourceSessionID == "" {
		return Record{}, fmt.Errorf("missing Copilot session identity")
	}
	return rec, nil
}
