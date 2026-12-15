package cmds

import (
	"context"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/schedule"
)

var schedulerStatus = schedule.Status

// scheduleStatus combines the scheduler's view with the last recorded run, so
// a user can tell "not installed", "installed but failing" and "paused".
func scheduleStatus(ctx context.Context, state string) *collected.ScheduleStatus {
	return withRecordedRun(schedulerStatus(ctx, state), state)
}
