package collected

import "time"

// Observation is one fact a transcript line recorded about its session's
// setup: a linked worktree at launch, or an instruction file loaded or read.
type Observation struct {
	At time.Time `json:"at,omitzero"`
	// ID is the provider's record id, or the line's hash when it has none,
	// so the copy a resumed or forked file holds has the same id.
	ID   string          `json:"id"`
	Kind ObservationKind `json:"kind"`
	Path string          `json:"path,omitempty"`
	// Value is the worktree answer, yes or no.
	Value string `json:"value,omitempty"`
}

// ObservationKind is what an Observation records.
type ObservationKind string

const (
	ObservedWorktree ObservationKind = "worktree"
	ObservedLoad     ObservationKind = "load"
	ObservedRead     ObservationKind = "read"
)

// Worktree answers.
const (
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown"
)

// SessionFacts is where a session started and which instruction files it
// loaded or read. No instruction files means none were observed, not none
// were used.
type SessionFacts struct {
	InstructionFiles []InstructionFile `json:"instruction_files,omitzero"`
	Worktree         string            `json:"worktree"`
}

// InstructionFile is one instruction file the harness loaded, the agent
// read, or both.
type InstructionFile struct {
	Load bool   `json:"load,omitempty"`
	Path string `json:"path"`
	Read bool   `json:"read,omitempty"`
}
