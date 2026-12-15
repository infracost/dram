package config

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/shopspring/decimal"
)

// RunConfig is what one run reads and how: the settings with
// the run's flags applied. It is built once, checked with Validate and
// passed by value.
type RunConfig struct {
	// Name is shown on reports.
	Name string `json:"name"`
	// Days is how much history a run reads, ending at End or at the newest
	// activity. Start, when set, wins over it.
	Days  int       `json:"days"`
	Start time.Time `json:"start,omitzero"`
	End   time.Time `json:"end,omitzero"`
	// Workspace, when set, keeps only sessions that ran under it.
	Workspace string `json:"workspace,omitempty"`
	// Sources are the histories read; empty reads every source.
	Sources         []string `json:"sources"`
	ExcludeSessions []string `json:"exclude_sessions"`
	// Locations are the history locations each source reads. Once any source
	// has one, only these are read; with none, locations are found.
	Locations map[string][]string `json:"locations,omitempty"`
	Work      Work                `json:"work"`
	// GitFetch fetches local repositories before kept commits are checked.
	GitFetch bool `json:"git_fetch"`
	// Budget is what the reviews of the last 30 days may cost, in USD at
	// API prices.
	Budget decimal.Decimal `json:"budget_usd"`
	// Duration is the time limit of one run.
	Duration time.Duration `json:"duration"`
}

// Work says which sessions are personal: counted in cost, never reviewed.
// With nothing set every session is work.
type Work struct {
	Orgs           []string `json:"orgs"`
	NoRepoPersonal bool     `json:"no_repo_personal"`
	ExcludePaths   []string `json:"exclude_paths"`
}

// Validate checks what the settings cannot check alone: the run's window
// and workspace, and that no history location overlaps the state directory.
func (c RunConfig) Validate(state string) error {
	if c.Days < 1 {
		return fmt.Errorf("days must be positive")
	}
	for _, source := range c.Sources {
		if !slices.Contains(Sources, source) {
			return fmt.Errorf("source must be claude, codex or copilot")
		}
	}
	for source := range c.Locations {
		if !slices.Contains(Sources, source) {
			return fmt.Errorf("unsupported history source: %s", source)
		}
	}
	if !c.Start.IsZero() && !c.End.IsZero() && c.Start.After(c.End) {
		return fmt.Errorf("start must be no later than end")
	}
	if c.Workspace != "" {
		if st, err := os.Stat(c.Workspace); err != nil || !st.IsDir() {
			return fmt.Errorf("workspace must be an existing directory")
		}
	}
	// Roots are resolved through symlinks, so the state directory must be too.
	resolved := fsutil.Absolute(state)
	for _, r := range HistoryRoots(c.Locations) {
		root := fsutil.Absolute(r.Root)
		if fsutil.Inside(root, resolved) || fsutil.Inside(resolved, root) {
			return fmt.Errorf("state directory must not overlap a history location")
		}
	}
	return nil
}
