package collected

import (
	"encoding/json"
	"slices"
	"time"
)

// Activity is the collected, deterministic part of a report: sessions in the
// window, coverage and accounting diagnostics, the API-equivalent estimate,
// and the workflows and git outcomes found locally.
type Activity struct {
	APICost       *APICost       `json:"api_cost,omitempty"`
	CacheRebuilds *CacheRebuilds `json:"cache_rebuilds,omitempty"`
	Catalog       *CatalogRecord `json:"catalog,omitempty"`
	Coverage      *Coverage      `json:"coverage,omitempty"`
	Diagnostics   *Diagnostics   `json:"diagnostics,omitempty"`
	GitAcceptance *GitAcceptance `json:"git_acceptance,omitempty"`
	// GitFetch says repositories were fetched before kept commits were
	// checked, which changes git acceptance.
	GitFetch      bool       `json:"git_fetch,omitempty"`
	Measures      *Measures  `json:"measures,omitempty"`
	ParserVersion string     `json:"parser_version,omitempty"`
	Personal      *Personal  `json:"personal,omitempty"`
	Plans         []Plan     `json:"plans,omitzero"`
	Sessions      []Session  `json:"sessions,omitzero"`
	Tasks         *Tasks     `json:"tasks,omitempty"`
	Window        Window     `json:"window"`
	Workflows     *Workflows `json:"workflows,omitempty"`
	Workspace     string     `json:"workspace,omitempty"`
	// CommandOnly are the sessions that only ran a built-in slash command,
	// such as a script running /usage over and over, by command and where.
	// They have no other record, so they are counted rather than listed.
	CommandOnly []CommandOnly `json:"command_only,omitzero"`
}

// CommandOnly counts the sessions in one place that only ran one built-in
// command.
type CommandOnly struct {
	Command  string    `json:"command"`
	Source   string    `json:"source"`
	Root     string    `json:"root,omitempty"`
	Cwd      string    `json:"cwd"`
	Sessions int       `json:"sessions"`
	Last     time.Time `json:"last"`
	// Days counts the sessions by the UTC day each last wrote, as
	// "2006-01-02".
	Days map[string]int `json:"days,omitzero"`
}

// Session is one transcript with its candidate work records.
type Session struct {
	ContextSampleIDs []string `json:"context_sample_ids,omitzero"`
	Facts            []Fact   `json:"facts,omitzero"`
	// SessionFacts are merged from every loaded file of the session.
	SessionFacts *SessionFacts `json:"session_facts,omitempty"`
	Meta         SessionMeta   `json:"meta"`
	// Started is the earliest timestamp in the whole transcript, before the
	// window clips it, copied records of a resumed session included.
	Started     time.Time    `json:"started,omitzero"`
	Title       string       `json:"title"`
	Tokens      Tokens       `json:"tokens"`
	WorkRecords []WorkRecord `json:"work_records"`
	// StartsBeforeWindow and EndsAfterWindow are set when the session has
	// records before or after the window, which collection left out.
	StartsBeforeWindow bool `json:"starts_before_window,omitempty"`
	EndsAfterWindow    bool `json:"ends_after_window,omitempty"`
	// SharesRecords is set when some of the session's records were already
	// collected from another file, as a resumed or forked session copies them.
	SharesRecords bool `json:"shares_records,omitempty"`
}

// SessionMeta is what the parser recorded about a session. Values copied
// verbatim from agent logs keep their original JSON.
type SessionMeta struct {
	Commands        []string        `json:"commands,omitzero"`
	Cwd             string          `json:"cwd"`
	Entrypoint      json.RawMessage `json:"entrypoint,omitempty"`
	ForkedFromID    json.RawMessage `json:"forked_from_id,omitempty"`
	GitBranches     []string        `json:"git_branches,omitzero"`
	Models          []string        `json:"models,omitzero"`
	Origin          json.RawMessage `json:"origin,omitempty"`
	Originator      json.RawMessage `json:"originator,omitempty"`
	Path            string          `json:"path,omitempty"`
	Root            string          `json:"root,omitempty"`
	RootKind        *string         `json:"root_kind,omitempty"`
	SessionID       string          `json:"session_id"`
	Skills          []string        `json:"skills,omitzero"`
	Source          string          `json:"source,omitempty"`
	SourceSessionID string          `json:"source_session_id,omitempty"`
	Subagent        bool            `json:"subagent"`
	WorkOrg         string          `json:"work_org,omitempty"`
}

// WorkRecord is a candidate unit of work: a human request and what followed.
type WorkRecord struct {
	EvidenceIDs []string `json:"evidence_ids"`
	ID          string   `json:"id"`
	Intent      string   `json:"intent"`
	Tokens      *Tokens  `json:"tokens"`
}

// Coverage describes which history was found and read.
type Coverage struct {
	IncludedEvidenceEvents int         `json:"included_evidence_events"`
	IncludedSessions       int         `json:"included_sessions"`
	Inventory              []Inventory `json:"inventory"`
}

// InventoryStatus is what was found at a history location. Locations that
// were read but are not usable carry a note instead.
type InventoryStatus string

const (
	InventoryAccessible      InventoryStatus = "accessible"
	InventoryMissing         InventoryStatus = "missing"
	InventoryPermissionError InventoryStatus = "PermissionError"
)

// Inventory is one history location and what was found there.
type Inventory struct {
	Bytes  *int64          `json:"bytes,omitempty"`
	Files  *int64          `json:"files"`
	Kind   *string         `json:"kind,omitempty"`
	Root   string          `json:"root"`
	Source string          `json:"source"`
	Status InventoryStatus `json:"status"`
}

// Diagnostics are accounting checks on the collected history.
type Diagnostics struct {
	CacheHits       int          `json:"cache_hits"`
	OutOfScopeFiles int          `json:"out_of_scope_files"`
	ParsedFiles     int          `json:"parsed_files"`
	SkippedOldFiles int          `json:"skipped_old_files"`
	Unreadable      []Unreadable `json:"unreadable"`
}

// ParseIssue is a transcript line the parser skipped or qualified.
type ParseIssue struct {
	Kind    string `json:"kind,omitempty"`
	Line    *int64 `json:"line,omitempty"`
	Message string `json:"message,omitempty"`
	Path    string `json:"path"`
	Reason  string `json:"reason,omitempty"`
	Request *int   `json:"request,omitempty"`
}

// Unreadable is a history file that could not be read or parsed.
type Unreadable struct {
	Error string `json:"error"`
	Path  string `json:"path"`
}

// GitAcceptance is what local repositories show about commits made in sessions.
type GitAcceptance struct {
	Commits      []GitCommit     `json:"commits"`
	Repositories []GitRepository `json:"repositories"`
}

// GitRepository is a local repository and the default-branch ref it was read at.
type GitRepository struct {
	Error          string    `json:"error"`
	Name           string    `json:"name"`
	Ref            string    `json:"ref"`
	RefCommittedAt time.Time `json:"ref_committed_at,omitzero"`
	RepoID         string    `json:"repo_id"`
}

// GitCommit is one commit linked to a session and what became of it.
type GitCommit struct {
	Commit             string       `json:"commit"`
	CommittedAt        time.Time    `json:"committed_at,omitzero"`
	EvidenceID         string       `json:"evidence_id"`
	LinesAdded         *int         `json:"lines_added,omitempty"`
	LinesSurviving     *int         `json:"lines_surviving,omitempty"`
	Link               string       `json:"link"`
	Merge              string       `json:"merge,omitempty"`
	MergedCommit       string       `json:"merged_commit,omitempty"`
	Reason             *string      `json:"reason,omitempty"`
	Ref                string       `json:"ref"`
	Repo               string       `json:"repo"`
	RepoID             string       `json:"repo_id"`
	RevertedBy         string       `json:"reverted_by,omitempty"`
	SessionEvidenceIDs []string     `json:"session_evidence_ids"`
	SessionID          string       `json:"session_id"`
	Status             CommitStatus `json:"status"`
	SurvivalPercent    *int         `json:"survival_percent,omitempty"`
	VerifiedInSession  bool         `json:"verified_in_session"`
}

// CommitStatus is what became of a session's commit.
type CommitStatus string

const (
	CommitUnassessed  CommitStatus = "unassessed"
	CommitAccepted    CommitStatus = "accepted"
	CommitReverted    CommitStatus = "reverted"
	CommitLowSurvival CommitStatus = "low_survival"
)

// Workflows are recurring work found across days.
type Workflows struct {
	Workflows []Workflow `json:"workflows"`
}

// Workflow is one saved skill, command or repeated request and its runs.
type Workflow struct {
	CheckedRuns           int            `json:"checked_runs"`
	CorrectionRatePercent int            `json:"correction_rate_percent"`
	Days                  int            `json:"days"`
	EvidenceIDs           []string       `json:"evidence_ids"`
	ID                    string         `json:"id"`
	Kind                  string         `json:"kind"`
	Label                 string         `json:"label,omitempty"`
	RunDetails            []*WorkflowRun `json:"run_details"`
	Runs                  int            `json:"runs"`
	SavedArtifact         bool           `json:"saved_artifact"`
	SuccessfulDays        int            `json:"successful_days"`
	UnattendedRuns        int            `json:"unattended_runs,omitempty"`
	UnresolvedErrorRuns   int            `json:"unresolved_error_runs"`
}

// WorkflowRun is one session that ran a workflow.
type WorkflowRun struct {
	Corrections     int       `json:"corrections"`
	Day             string    `json:"day"`
	EvidenceIDs     []string  `json:"evidence_ids"`
	Headless        bool      `json:"headless"`
	Retry           bool      `json:"retry"`
	SessionID       string    `json:"session_id"`
	StartedAt       time.Time `json:"started_at,omitzero"`
	Success         bool      `json:"success"`
	ToolResults     int       `json:"tool_results"`
	Unattended      bool      `json:"unattended,omitempty"`
	UnresolvedError bool      `json:"unresolved_error"`
}

// Plan is the plan an agent is signed in with when the report is made.
type Plan struct {
	Agent   string `json:"agent"`
	Billing string `json:"billing"`
	Name    string `json:"name"`
}

// Personal is the work left out of the review because it counts as
// personal: its sessions' cost is still in the cost rows under these session IDs.
type Personal struct {
	SessionIDs []string `json:"session_ids"`
	Sessions   int      `json:"sessions"`
}

// IsPersonal reports whether sessionID is a personal session left out of the
// review.
func (a *Activity) IsPersonal(sessionID string) bool {
	return a != nil && a.Personal != nil && slices.Contains(a.Personal.SessionIDs, sessionID)
}
