package collected

// SetupResult is the settings setup saved, and the background run it installed.
type SetupResult struct {
	Configured bool              `json:"configured"`
	Name       string            `json:"name"`
	NextStep   string            `json:"next_step"`
	Schedule   *ScheduleOnResult `json:"schedule,omitzero"`
	// ScheduleSkipped says why setup --yes left the background run off on a
	// machine that cannot schedule one.
	ScheduleSkipped string `json:"schedule_skipped,omitempty"`
	StateDir        string `json:"state_dir"`
	Telemetry       string `json:"telemetry,omitempty"`
}
