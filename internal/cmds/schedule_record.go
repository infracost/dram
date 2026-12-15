package cmds

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/store"
	"github.com/shopspring/decimal"
)

func withRecordedRun(result *collected.ScheduleStatus, state string) *collected.ScheduleStatus {
	var last collected.ScheduledRun
	if fsutil.ReadJSON(filepath.Join(config.ServiceDir(state), "last-run.json"), &last) == nil {
		result.LastRun = &last
	}
	budget, err := pipeline.LoadBudget(state, decimal.Zero)
	if err != nil {
		return result
	}
	pauses := budget.Pauses()
	for _, key := range slices.Sorted(maps.Keys(pauses)) {
		p := pauses[key]
		result.AgentPauses = append(result.AgentPauses, collected.AgentPause{Agent: p.Agent, ResetsAt: p.ResetsAt, Detail: p.Detail})
	}
	return result
}

// reviewMarker is the file a scheduled review leaves in the service directory
// while it works. A reader probing the run lock would hold it for a moment,
// and a review starting in that moment would skip its turn.
const reviewMarker = "review-running.json"

type runningReview struct {
	StartedAt time.Time `json:"started_at"`
	// ExpiresAt is when a marker left by a review that died stops counting.
	ExpiresAt time.Time `json:"expires_at"`
}

// markReviewRunning records that a review began and may take up to limit. The
// returned func clears the record when the review ends.
func markReviewRunning(state string, started time.Time, limit time.Duration) func() {
	path := filepath.Join(config.ServiceDir(state), reviewMarker)
	_ = fsutil.AtomicJSON(path, runningReview{StartedAt: started.UTC(), ExpiresAt: started.Add(limit + time.Minute).UTC()})
	return func() { _ = os.Remove(path) }
}

// reviewRunning reports whether a scheduled review is in progress for the
// state directory.
func reviewRunning(state string) bool {
	var r runningReview
	return fsutil.ReadJSON(filepath.Join(config.ServiceDir(state), reviewMarker), &r) == nil && time.Now().Before(r.ExpiresAt)
}

// recordScheduledRun keeps a compact record of each scheduled run and a
// size-bounded log. The saved runs stay in the runs directory.
func recordScheduledRun(state string, started time.Time, r *store.Run, runErr error) error {
	run := collected.ScheduledRun{StartedAt: started.UTC(), FinishedAt: time.Now().UTC(), Status: collected.ScheduledRunComplete}
	switch {
	case runErr != nil:
		run.Status, run.Error = collected.ScheduledRunFailed, runErr.Error()
	case r != nil:
		findings := len(r.Opportunities())
		run.Findings = &findings
	}
	if err := fsutil.AtomicJSON(filepath.Join(config.ServiceDir(state), "last-run.json"), run); err != nil {
		return err
	}
	line := fmt.Sprintf("%s %s", run.FinishedAt.Format(time.RFC3339), run.Status)
	if run.Findings != nil {
		line += fmt.Sprintf(" findings=%d", *run.Findings)
	}
	if run.Error != "" {
		line += " error=" + run.Error
	}
	return schedule.AppendLog(state, line+"\n")
}
