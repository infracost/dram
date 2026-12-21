package sessions

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/infracost/dram/internal/collected"
)

// factFields are the log fields session facts read. Only explicit host
// fields count: text that looks like a harness marker in conversation does not.
type factFields struct {
	PermissionMode         string                             `json:"permissionMode"`
	AgentMode              string                             `json:"agentMode"`
	ApprovalPolicy         string                             `json:"approval_policy"`
	CollaborationMode      struct{ Mode string }              `json:"collaboration_mode"`
	ThreadSettings         *logLine                           `json:"thread_settings"`
	Reason                 string                             `json:"reason"`
	Attachment             *attachment                        `json:"attachment"`
	PermissionDecision     *struct{ Decision, Source string } `json:"permissionDecision"`
	HookCount              int                                `json:"hookCount"`
	HookInfos              []json.RawMessage                  `json:"hookInfos"`
	HookErrors             []json.RawMessage                  `json:"hookErrors"`
	FailedHookErrorIndexes []int                              `json:"failedHookErrorIndexes"`
	PreventedContinuation  bool                               `json:"preventedContinuation"`
	HookInvocationID       string                             `json:"hookInvocationId"`
	HookType               string                             `json:"hookType"`
	RequestID              string                             `json:"requestId"`
	PermissionRequest      struct {
		ToolCallID string `json:"toolCallId"`
	} `json:"permissionRequest"`
}

// attachment is a Claude Code attachment record: a hook run, the
// environment, or instruction files the harness loaded.
type attachment struct {
	Type, HookName, HookEvent, Path string
	ToolUseID                       string `json:"toolUseID"`
	Snapshot, Files                 json.RawMessage
}

// claudeInterruptions are the texts Claude Code writes, as a user record
// with no origin, when the person interrupts a turn.
var claudeInterruptions = []string{"[Request interrupted by user]", "[Request interrupted by user for tool use]"}

// maxStopHooks bounds the runs one stop hook summary can give, because
// hookCount is read from the transcript.
const maxStopHooks = 1000

// fact records f at m's line once per ID. A fact without an ID is named by
// its content, so a replayed copy of its record gets the same one.
func (t *transcript) fact(m message, f collected.Fact) {
	f.Timestamp, f.Ref = m.at, m.ref
	if f.ID == "" {
		f.ID = t.source + ":fact:" + collected.Fingerprint([]any{f.Kind, f.Timestamp, f.Hook, f.Trigger, f.Link, f.Phase, f.Mode, f.Plan, f.Decision, f.Actor, f.CallID, f.Turn, f.Outcome})
	} else {
		f.ID = t.source + ":" + f.ID + ":" + string(f.Kind)
	}
	if key := "fact\x00" + f.ID; !t.seen[key] {
		t.seen[key] = true
		t.rec.Facts = append(t.rec.Facts, f)
	}
}

// modeFacts records a permission mode and a plan state. A host mode named
// plan means plan mode is on.
func (t *transcript) modeFacts(m message, id, turn, mode, planMode string) {
	if mode != "" {
		t.fact(m, collected.Fact{ID: id, Kind: collected.FactPermissionMode, Mode: mode, Turn: turn})
	}
	if planMode != "" {
		t.fact(m, collected.Fact{ID: id, Kind: collected.FactPlanMode, Plan: ptr(planMode == "plan"), Turn: turn})
	}
}

// claudeFacts reads hook runs, permission modes, approvals and
// interruptions from a Claude Code record. Claude has no plan mode apart
// from its permission mode named plan.
func (t *transcript) claudeFacts(l logLine, m message) {
	id := claudeRecordID(l, m)
	if l.Type == "user" && l.PermissionMode != "" {
		t.modeFacts(m, id, "", l.PermissionMode, l.PermissionMode)
	}
	if a := l.Attachment; l.Type == "attachment" && a != nil {
		if a.Type == "environment" {
			var env struct {
				IsWorktree *bool `json:"isWorktree"`
			}
			if _ = decodeLenient(embedded(a.Snapshot), &env); env.IsWorktree != nil {
				t.fact(m, collected.Fact{ID: id, Kind: collected.FactWorktree, Worktree: env.IsWorktree})
			}
		}
		// A hook that returns context writes only the context attachment.
		outcome := map[string]string{"hook_success": "success", "hook_additional_context": "success", "hook_non_blocking_error": "error", "hook_blocking_error": "blocked"}[a.Type]
		// A stop hook's runs, and its hook_system_message, come from its summary.
		if outcome != "" && a.HookEvent != "Stop" && a.HookEvent != "SubagentStop" {
			f := collected.Fact{ID: id, Kind: collected.FactHookRun, Hook: a.HookName, Trigger: a.HookEvent, Outcome: outcome}
			if strings.Contains(a.HookEvent, "ToolUse") || a.HookEvent == "PermissionRequest" {
				call := strings.TrimSuffix(a.ToolUseID, "-context")
				f.CallID, f.Tool = call, t.tools[call]
			}
			t.fact(m, f)
		}
	}
	if l.Type == "system" && l.Subtype == "stop_hook_summary" {
		t.stopHooks(l, m)
	}
	if l.Type != "user" || l.Message == nil {
		return
	}
	if l.TurnOrigin == "" && l.Origin.Kind == "" && claudeInterruption(l.Message.Content) {
		t.fact(m, collected.Fact{ID: id, Kind: collected.FactInterruption, Actor: collected.ActorHuman})
	}
	if m.role != "tool_result" {
		return
	}
	call := collected.Fact{ID: id, CallID: m.callID, Tool: t.tools[m.callID]}
	switch d := l.PermissionDecision; {
	case l.ToolDenialKind == "interrupted":
		// The interruption text record that follows gives the fact.
		return
	case d != nil && (d.Decision == "accept" || d.Decision == "reject"):
		call.Kind, call.Decision, call.Actor = collected.FactApprovalDecision, "approved", claudeActor(l.ToolDenialKind, d.Source)
		if d.Decision == "reject" {
			call.Decision = "rejected"
		}
	case l.ToolDenialKind != "":
		call.Kind, call.Decision, call.Actor = collected.FactApprovalDecision, "rejected", claudeActor(l.ToolDenialKind, "")
	default:
		return
	}
	t.fact(m, call)
}

// stopHooks reads one run per stop hook a summary lists. An outcome is set
// only when the summary ties it to that hook.
func (t *transcript) stopHooks(l logLine, m message) {
	n := min(max(l.HookCount, len(l.HookInfos)), maxStopHooks)
	for i := range n {
		f := collected.Fact{ID: claudeRecordID(l, m) + ":" + strconv.Itoa(i), Kind: collected.FactHookRun, Trigger: "Stop"}
		switch {
		case n == 1 && l.PreventedContinuation:
			f.Outcome = "blocked"
		case slices.Contains(l.FailedHookErrorIndexes, i):
			f.Outcome = "error"
		case len(l.HookErrors) == 0 && !l.PreventedContinuation:
			f.Outcome = "success"
		case n == 1:
			f.Outcome = "error"
		}
		t.fact(m, f)
	}
}

// claudeRecordID is a record's uuid, or the hash of its line, which a
// replayed copy shares.
func claudeRecordID(l logLine, m message) string {
	if l.UUID != "" || m.ref == nil {
		return l.UUID
	}
	return m.ref.SHA256
}

func claudeInterruption(content json.RawMessage) bool {
	var blocks []struct{ Type, Text string }
	if kindOf(content) != '[' || decodeLenient(content, &blocks) != nil || len(blocks) == 0 || blocks[0].Type != "text" {
		return false
	}
	return slices.Contains(claudeInterruptions, strings.TrimSpace(blocks[0].Text))
}

// claudeActor is who decided a Claude tool permission: the person for a
// user source or a user rejection, a policy for configuration, a rule, a
// hook or the auto mode classifier.
func claudeActor(denial, source string) collected.Actor {
	switch {
	case denial == "user-rejected" || strings.HasPrefix(source, "user_"):
		return collected.ActorHuman
	case source == "config" || source == "hook" || denial == "permission-rule" || strings.HasPrefix(denial, "automode-"):
		return collected.ActorPolicy
	}
	return collected.ActorUnknown
}

// codexFacts reads approval policies, plan state and interruptions. Codex
// does not save hook runs or approval prompts in its rollout files.
func (t *transcript) codexFacts(l logLine, p *logLine, m message) {
	switch {
	case l.Type == "turn_context":
		t.modeFacts(m, "", p.TurnID, p.ApprovalPolicy, p.CollaborationMode.Mode)
	case l.Type == "event_msg" && p.Type == "thread_settings_applied" && p.ThreadSettings != nil:
		s := p.ThreadSettings
		t.modeFacts(m, "", "", s.ApprovalPolicy, s.CollaborationMode.Mode)
	case l.Type == "event_msg" && p.Type == "turn_aborted" && p.Reason == "interrupted":
		t.fact(m, collected.Fact{Kind: collected.FactInterruption, Actor: collected.ActorUnknown, Turn: p.TurnID})
	}
}

// copilotFacts reads hook starts and finishes, permission prompts and
// their results, and aborts.
func (t *transcript) copilotFacts(l logLine, d logLine, m message) {
	switch l.Type {
	case "hook.start", "hook.end":
		f := collected.Fact{ID: m.id, Kind: collected.FactHookRun, Trigger: d.HookType, Link: d.HookInvocationID, Phase: collected.HookStart}
		if l.Type == "hook.end" {
			f.Phase = collected.HookFinish
			if d.Success != nil && *d.Success {
				f.Outcome = "success"
			} else if d.Success != nil {
				f.Outcome = "error"
			}
		}
		var in struct {
			ToolName   string `json:"toolName"`
			ToolCallID string `json:"toolCallId"`
		}
		_ = decodeLenient(d.Input, &in)
		f.Tool, f.CallID = in.ToolName, in.ToolCallID
		t.fact(m, f)
	case "permission.requested":
		t.modeFacts(m, m.id, "", d.PermissionMode, d.AgentMode)
		call := d.PermissionRequest.ToolCallID
		t.fact(m, collected.Fact{ID: m.id, Kind: collected.FactApprovalRequest, CallID: call, Tool: t.tools[call], Link: d.RequestID})
	case "permission.completed":
		decision, actor := copilotDecision(d.Result.Kind)
		if decision != "" {
			t.fact(m, collected.Fact{ID: m.id, Kind: collected.FactApprovalDecision, Decision: decision, Actor: actor, CallID: d.ToolCallID, Tool: t.tools[d.ToolCallID], Link: d.RequestID})
		}
	case "abort":
		actor := collected.ActorUnknown
		if d.Reason == "user initiated" {
			actor = collected.ActorHuman
		}
		t.fact(m, collected.Fact{ID: m.id, Kind: collected.FactInterruption, Actor: actor})
	}
}

// copilotDecision reads a permission result kind. Only "approved" has been
// seen in saved sessions; it does not say who approved.
func copilotDecision(kind string) (string, collected.Actor) {
	switch {
	case kind == "approved" || strings.HasPrefix(kind, "approved-"):
		return "approved", collected.ActorUnknown
	case strings.HasPrefix(kind, "denied-interactively"):
		return "rejected", collected.ActorHuman
	case strings.HasPrefix(kind, "denied-by-rules") || strings.HasPrefix(kind, "denied-no-approval-rule"):
		return "rejected", collected.ActorPolicy
	case strings.HasPrefix(kind, "denied"):
		return "rejected", collected.ActorUnknown
	}
	return "", ""
}
