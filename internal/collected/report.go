// Package collected defines the agent history the CLI reads and prices, and
// its JSON encoding. It is the input every check block reads; it holds no
// result of running them.
package collected

import (
	"encoding/json"
	"time"
)

// Report is one pass over the agent histories: the sessions in the window,
// the evidence behind them and the model calls they recorded. Fields are
// declared in key order, so the encoding is sorted.
type Report struct {
	Activity *Activity  `json:"activity"`
	Evidence []Evidence `json:"evidence"`
	// Setup is filled only when a loaded pack names a mechanism.
	Setup *Setup  `json:"setup,omitempty"`
	Usage []Usage `json:"usage"`
}

// Window is an inclusive reporting period.
type Window struct {
	End   time.Time `json:"end"`
	Start time.Time `json:"start"`
}

// Ref locates a record in its source: a transcript line, a JSON pointer in an
// export, or a git commit.
type Ref struct {
	Commit           string  `json:"commit,omitempty"`
	DefaultBranchRef *string `json:"default_branch_ref,omitempty"`
	HashScope        string  `json:"hash_scope,omitempty"`
	JSONPointer      string  `json:"json_pointer,omitempty"`
	Line             int64   `json:"line,omitempty"`
	Path             string  `json:"path,omitempty"`
	Repo             string  `json:"repo,omitempty"`
	SHA256           string  `json:"sha256,omitempty"`
}

// Evidence is one recorded event: a message, tool call or result, context
// telemetry or a git observation. A finding cites a shortened copy.
type Evidence struct {
	ContextSignal *ContextSignal `json:"context_signal,omitempty"`
	ID            string         `json:"id"`
	// Invocation names the skill or custom slash command a prompt or a
	// Skill tool call ran. Built-in commands such as /compact are not
	// recorded as events at all.
	Invocation string `json:"invocation,omitempty"`
	// Prompt marks a user message a person typed or a calling program sent
	// (claude -p, codex exec), not one the agent's harness wrote.
	Prompt bool `json:"prompt,omitempty"`
	Ref    *Ref `json:"ref"`
	// Rejected marks the result of a tool call the person declined at a
	// permission prompt. Anything they typed with it stays in the result.
	Rejected  bool            `json:"rejected,omitempty"`
	Role      string          `json:"role"`
	Tags      []string        `json:"tags,omitzero"`
	Task      *TaskNotice     `json:"task,omitempty"`
	Text      string          `json:"text"`
	Timestamp time.Time       `json:"timestamp,omitzero"`
	ToolError bool            `json:"tool_error,omitempty"`
	Truncated *bool           `json:"truncated,omitempty"`
	Turn      json.RawMessage `json:"turn,omitempty"`
}

// TaskNotice is the notification the harness writes when a background task
// ends, with the task's status. A subagent's notifications carry no status,
// so theirs is empty.
type TaskNotice struct {
	Status string `json:"status,omitempty"`
}

// SignalKind is what a ContextSignal recorded.
type SignalKind string

const (
	Compaction    SignalKind = "compaction"
	ContextLimit  SignalKind = "context_limit"
	ContextSample SignalKind = "context_sample"
)

// ContextSignal is recorded context telemetry: a compaction, a context-limit
// error or a request-input sample.
type ContextSignal struct {
	AboveThreshold *bool           `json:"above_threshold,omitempty"`
	Basis          string          `json:"basis,omitempty"`
	Code           string          `json:"code,omitempty"`
	ContextLimit   *int64          `json:"context_limit,omitempty"`
	Fraction       *float64        `json:"fraction,omitempty"`
	InputTokens    *int64          `json:"input_tokens,omitempty"`
	Kind           SignalKind      `json:"kind"`
	OccupancyKnown *bool           `json:"occupancy_known,omitempty"`
	PreTokens      json.RawMessage `json:"pre_tokens,omitempty"`
	Recorded       *bool           `json:"recorded,omitempty"`
	ReviewAnchor   *bool           `json:"review_anchor,omitempty"`
	Trigger        json.RawMessage `json:"trigger,omitempty"`
}

// Tokens are normalized token counts. A record without usage has no counts
// at all, which is not the same as zero counts.
type Tokens struct {
	CacheWriteInputTokens *int64 `json:"cache_write_input_tokens,omitempty"`
	CachedInputTokens     *int64 `json:"cached_input_tokens,omitempty"`
	InputTokens           *int64 `json:"input_tokens,omitempty"`
	OutputTokens          *int64 `json:"output_tokens,omitempty"`
	ReasoningOutputTokens *int64 `json:"reasoning_output_tokens,omitempty"`
	TotalTokens           *int64 `json:"total_tokens,omitempty"`
}

// Usage is one recorded model call or cumulative usage delta.
type Usage struct {
	Basis          string          `json:"basis"`
	DeltaStatus    string          `json:"delta_status,omitempty"`
	ID             string          `json:"id"`
	LastNative     json.RawMessage `json:"last_native,omitempty"`
	Model          string          `json:"model"`
	Native         json.RawMessage `json:"native"`
	Ref            *Ref            `json:"ref"`
	SessionID      string          `json:"session_id"`
	Snapshot       json.RawMessage `json:"snapshot,omitempty"`
	Source         string          `json:"source"`
	Timestamp      time.Time       `json:"timestamp,omitzero"`
	Tokens         Tokens          `json:"tokens"`
	Turn           json.RawMessage `json:"turn,omitempty"`
	UnpricedReason string          `json:"unpriced_reason,omitempty"`
}

// Synthetic reports a zero-token <synthetic> record, which Claude Code
// writes for an API error: it is not a model call and costs nothing.
func (u Usage) Synthetic() bool {
	return u.Model == "<synthetic>" && (u.Tokens.TotalTokens == nil || *u.Tokens.TotalTokens == 0)
}

// Empty reports a record with no token counts at all.
func (t Tokens) Empty() bool {
	return t.CacheWriteInputTokens == nil && t.CachedInputTokens == nil && t.InputTokens == nil && t.OutputTokens == nil && t.ReasoningOutputTokens == nil && t.TotalTokens == nil
}

// Empty reports a signal with no recorded fields.
func (s ContextSignal) Empty() bool {
	return s.AboveThreshold == nil && s.ReviewAnchor == nil && s.Basis == "" && s.Code == "" && s.ContextLimit == nil && s.Fraction == nil && s.InputTokens == nil && s.Kind == "" && s.OccupancyKnown == nil && len(s.PreTokens) == 0 && s.Recorded == nil && len(s.Trigger) == 0
}

// Add sums src into t; a count stays absent until some record has it.
func (t *Tokens) Add(src Tokens) {
	add := func(dst **int64, n *int64) {
		if n == nil {
			return
		}
		if *dst == nil {
			*dst = new(int64)
		}
		**dst += *n
	}
	add(&t.CacheWriteInputTokens, src.CacheWriteInputTokens)
	add(&t.CachedInputTokens, src.CachedInputTokens)
	add(&t.InputTokens, src.InputTokens)
	add(&t.OutputTokens, src.OutputTokens)
	add(&t.ReasoningOutputTokens, src.ReasoningOutputTokens)
	add(&t.TotalTokens, src.TotalTokens)
}
