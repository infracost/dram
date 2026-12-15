package cmds

import (
	"context"
	"errors"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
)

func (g *globals) trackRun(r *store.Run, trigger telemetry.Trigger, started time.Time, err error, u collected.RunUsage) {
	g.track(runCompletedEvent(r, trigger, time.Since(started), err, u))
}

// runCompletedEvent describes a finished run in buckets, with what the
// model calls this command made used.
func runCompletedEvent(r *store.Run, trigger telemetry.Trigger, took time.Duration, err error, u collected.RunUsage) telemetry.RunCompleted {
	e := telemetry.RunCompleted{
		Trigger: trigger, DurationSeconds: int64(took.Seconds()), SessionCount: telemetry.SessionsZero, StopReason: telemetry.StopNone,
		ModelCalls: u.Calls, EstimatedCalls: u.EstimatedCalls, InputTokens: u.Input, OutputTokens: u.Output,
		CachedTokens: u.CachedInput, CacheWriteTokens: u.CacheWrite, ChargedUSD: u.ChargedUSD.InexactFloat64(),
	}
	if r != nil {
		e.SessionCount = telemetry.SessionBucketOf(r.Sessions)
	}
	switch {
	case errors.Is(err, context.Canceled):
		e.StopReason = telemetry.StopInterrupted
	case errors.Is(err, context.DeadlineExceeded):
		e.StopReason = telemetry.StopTimeLimit
	case err != nil:
		e.StopReason = telemetry.StopError
	}
	return e
}
