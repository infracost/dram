package cmds

import (
	"context"
	"fmt"
	"os"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/spf13/cobra"
)

func scheduleCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "schedule [on|off]",
		Short: "Turn automatic reviews on or off; with no argument, show them",
		Long: "Turn automatic reviews on or off. They run through launchd, systemd or Task Scheduler.\n" +
			"With no argument, show whether it is installed, the next and last run, and paused agents.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return emitResult(cmd, scheduleStatus(cmd.Context(), g.state), render.ScheduleStatus)
		},
	}
	on := &cobra.Command{Use: "on", Short: "Turn on automatic reviews", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		every, err := scheduleEvery(cmd, g.state)
		if err != nil {
			return err
		}
		was := scheduleFileExists(g.state)
		r, err := scheduleOn(cmd.Context(), g.state, every)
		if err != nil {
			return err
		}
		g.scheduleChanged(was, analytics.DramScheduleChangedVia_Command)
		if cmd.Flags().Changed("every") {
			if err := config.UpdateSettings(g.state, func(s *config.Settings) error { s.Schedule.Every = every; return nil }); err != nil {
				return err
			}
		}
		return emitResult(cmd, r, render.ScheduleOn)
	}}
	on.Flags().Duration("every", 0, "Time between runs (default: schedule.every, 6h)")
	off := &cobra.Command{Use: "off", Short: "Turn off automatic reviews; keeps settings and reports", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		was := scheduleFileExists(g.state)
		r, err := schedule.Off(cmd.Context(), g.state)
		if err != nil {
			return err
		}
		g.scheduleChanged(was, analytics.DramScheduleChangedVia_Command)
		return emitResult(cmd, r, render.ScheduleOff)
	}}
	c.AddCommand(on, off)
	return c
}

// scheduleChanged records the schedule flipping from was. Changing the
// interval is no change.
func (g *globals) scheduleChanged(was bool, via analytics.DramScheduleChangedVia) {
	if now := scheduleFileExists(g.state); now != was {
		g.track(telemetry.Of(analytics.TrackDramScheduleChanged, analytics.DramScheduleChangedProperties{On: now, Via: via}))
	}
}

// scheduleEvery is --every, else the saved schedule.every. The settings are
// loaded either way, which moves an earlier version's before the schedule
// looks for them.
func scheduleEvery(cmd *cobra.Command, state string) (time.Duration, error) {
	s, err := config.LoadSettings(state)
	if err != nil {
		return 0, err
	}
	if !cmd.Flags().Changed("every") {
		return s.Schedule.Every, nil
	}
	every, _ := cmd.Flags().GetDuration("every")
	if err := config.Defaults().Set("schedule.every", every.String()); err != nil {
		return 0, fmt.Errorf("--every must be between 15m and 168h")
	}
	return every, nil
}

// scheduleOn copies this binary to its stable location and installs the
// schedule that runs it; tests replace it.
var scheduleOn = func(ctx context.Context, state string, every time.Duration) (*collected.ScheduleOnResult, error) {
	self, err := schedule.InstallSelf(ctx)
	if err != nil {
		return nil, err
	}
	result, err := schedule.On(ctx, state, schedule.Options{Executable: self.Path, Interval: every, Path: os.Getenv("PATH"), Env: telemetryOptOuts()})
	if err != nil {
		return nil, err
	}
	result.Executable, result.ExecutableCopied, result.ExecutableOnPath = self.Path, self.Copied, self.OnPath
	return result, nil
}

// telemetryOptOuts are the variables in this shell that turn telemetry off,
// as NAME=value pairs. The scheduler starts reviews without the person's
// environment, so they are handed to it by name.
func telemetryOptOuts() []string {
	var env []string
	for _, name := range []string{telemetry.EnvDoNotTrack, telemetry.EnvTelemetry} {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	return env
}
