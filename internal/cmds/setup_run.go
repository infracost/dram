package cmds

import (
	"context"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
)

// firstRun runs the installed packs over the first week of sessions and
// records the result in outcome.
func firstRun(cmd *cobra.Command, g *globals, outcome *setupOutcome) error {
	ctx := cmd.Context()
	w := g.stateDir()
	s, err := config.LoadSettings(w.Path)
	if err != nil {
		return err
	}
	cfg := s.RunConfig()
	cfg.Days = min(cfg.Days, firstRunDays)
	if err := cfg.Validate(w.Path); err != nil {
		return err
	}
	set, err := loadPacks(g.state, "")
	if err != nil {
		return err
	}
	o := runOptions(cfg, set)
	o.Config.Duration = min(o.Config.Duration, firstRunLimit)
	started := time.Now()
	defer markReviewRunning(w.Path, started, o.Config.Duration)()
	var run *store.Run
	runErr := ui.RunWithSpinnerErr(ctx, "Reading your sessions…", func(ctx context.Context) error {
		var e error
		run, e = checkNow(ctx, w, o)
		return e
	})
	g.trackRun(run, telemetry.TriggerSetup, started, runErr, collected.RunUsage{})
	if runErr != nil {
		ui.Failf("Run failed: %v", runErr)
		outcome.Problems = true
		return nil
	}
	// A run that matched nothing is still a saved run, so the next steps must
	// not ask for a first report again.
	outcome.Reviewed = true
	if len(run.Opportunities()) == 0 {
		ui.Warn("Nothing to act on yet in the last " + text.Plural(cfg.Days, "day"))
		return nil
	}
	ui.Success("Checked " + text.Plural(run.Sessions, "session") + ", " + text.Plural(len(run.Opportunities()), "recommendation"))
	return nil
}

// firstRunDays is how much history setup's first run reads, and
// firstRunLimit how long it may take.
const (
	firstRunDays  = 7
	firstRunLimit = 10 * time.Minute
)
