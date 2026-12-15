package collected

import "time"

// ScheduleOnResult is what schedule on reports.
type ScheduleOnResult struct {
	Command          []string `json:"command"`
	Domain           string   `json:"domain,omitempty"`
	Executable       string   `json:"executable"`
	ExecutableCopied bool     `json:"executable_copied"`
	ExecutableOnPath bool     `json:"executable_on_path"`
	Files            []string `json:"files"`
	Installed        bool     `json:"installed"`
	IntervalSeconds  int64    `json:"interval_seconds"`
	Log              string   `json:"log"`
	Mechanism        string   `json:"mechanism"`
	Note             string   `json:"note,omitempty"`
	Platform         string   `json:"platform"`
	Task             string   `json:"task,omitempty"`
}

// ScheduleInstallation is the installed.json record of an installed schedule.
type ScheduleInstallation struct {
	Command         []string  `json:"command"`
	InstalledAt     time.Time `json:"installed_at"`
	IntervalSeconds int64     `json:"interval_seconds"`
	Mechanism       string    `json:"mechanism"`
}

// ScheduleOffResult is what schedule off removed.
type ScheduleOffResult struct {
	Platform string   `json:"platform"`
	Removed  []string `json:"removed"`
}

// ScheduleStatus combines the scheduler's view with the recorded files.
type ScheduleStatus struct {
	AgentPauses     []AgentPause          `json:"agent_pauses,omitzero"`
	Installation    *ScheduleInstallation `json:"installation,omitempty"`
	Installed       bool                  `json:"installed"`
	LastRun         *ScheduledRun         `json:"last_run,omitempty"`
	NextRun         string                `json:"next_run,omitempty"`
	Platform        string                `json:"platform"`
	SchedulerLoaded bool                  `json:"scheduler_loaded"`
	StateDir        string                `json:"state_dir"`
}

// ScheduledRunStatus is how a scheduled run ended.
type ScheduledRunStatus string

const (
	ScheduledRunComplete ScheduledRunStatus = "complete"
	ScheduledRunPartial  ScheduledRunStatus = "partial"
	ScheduledRunFailed   ScheduledRunStatus = "failed"
)

// ScheduledRun is the last-run.json record of one scheduled run.
type ScheduledRun struct {
	AgentPauses []AgentPause       `json:"agent_pauses,omitzero"`
	Error       string             `json:"error,omitempty"`
	Findings    *int               `json:"findings,omitempty"`
	FinishedAt  time.Time          `json:"finished_at"`
	StartedAt   time.Time          `json:"started_at"`
	Status      ScheduledRunStatus `json:"status"`
}
