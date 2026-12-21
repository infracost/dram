package collected

import "time"

// FactKind is what a session fact observed.
type FactKind string

const (
	FactHookRun          FactKind = "hook_run"
	FactPermissionMode   FactKind = "permission_mode"
	FactPlanMode         FactKind = "plan_mode"
	FactApprovalRequest  FactKind = "approval_request"
	FactApprovalDecision FactKind = "approval_decision"
	FactInterruption     FactKind = "interruption"
	FactWorktree         FactKind = "worktree"
)

// Actor is who made an approval decision or an interruption.
type Actor string

const (
	ActorHuman   Actor = "human"
	ActorPolicy  Actor = "policy"
	ActorUnknown Actor = "unknown"
)

// Hook phases. A host that logs a hook's start and finish apart gives each
// record a phase; collection links the pair into one run.
const (
	HookStart  = "start"
	HookFinish = "finish"
)

// Fact is one observation of how the host ran a session: a hook run, a
// permission mode or approval policy, plan state, an approval or an
// interruption. A field the host did not record is empty, which means
// unknown. Facts are kept apart from transcript events and never reach
// work records or review chunks.
type Fact struct {
	Actor  Actor  `json:"actor,omitempty"`
	CallID string `json:"call_id,omitempty"`
	// Decision is approved or rejected.
	Decision string `json:"decision,omitempty"`
	// Hook is the host's name for the hook, never its command or output.
	Hook      string    `json:"hook,omitempty"`
	ID        string    `json:"id"`
	Kind      FactKind  `json:"kind"`
	Link      string    `json:"link,omitempty"`
	Mode      string    `json:"mode,omitempty"`
	Outcome   string    `json:"outcome,omitempty"`
	Phase     string    `json:"phase,omitempty"`
	Plan      *bool     `json:"plan,omitempty"`
	Ref       *Ref      `json:"ref"`
	Timestamp time.Time `json:"timestamp,omitzero"`
	Tool      string    `json:"tool,omitempty"`
	Trigger   string    `json:"trigger,omitempty"`
	Turn      string    `json:"turn,omitempty"`
	// Worktree says whether the session's directory was a git worktree, as
	// the host recorded it.
	Worktree *bool `json:"worktree,omitempty"`
}
