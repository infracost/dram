package cmds

import (
	"fmt"
	"maps"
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
