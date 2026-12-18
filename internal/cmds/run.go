package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/auth"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/tui"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
)

func runCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "run",
		Short: "Run the installed packs over your sessions",
		Long: "Read your local agent logs and run the checks the installed packs name, then save what they found.\n" +
			"At most once a day it then refreshes recommendations, which can send a summary of your recent sessions and your agent setup to your agent's model.\n" +
			"--no-save and --local-pack skip that and call no model.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			refreshLogin(cmd.Context())
			if scheduled, _ := cmd.Flags().GetBool("scheduled"); scheduled {
				return scheduledRun(cmd, g)
			}
			return runNow(cmd, g)
		},
	}
	f := c.Flags()
	f.Int("days", 0, "Days of history to read, ending at the newest activity (default: the days setting, 7)")
	f.String("since", "", "Read from this date (YYYY-MM-DD or a full timestamp)")
	f.String("until", "", "Read up to and including this date")
	f.StringArray("source", nil, "Only read this history source: claude, codex or copilot (repeatable)")
	f.String("workspace", "", "Only read sessions under this directory")
	f.Bool("plain", false, "Print the result instead of browsing what it found")
	f.Bool("preview", false, "Show which packs and patterns would run over which sessions, then stop")
	f.String("local-pack", "", "Also load the pack in this directory over any with its id. Marked local on the card; calls no model")
	f.Bool("no-save", false, "Print the result without saving it or refreshing recommendations")
	f.Bool("scheduled", false, "Run as the background schedule does")
	_ = f.MarkHidden("scheduled")
	return c
}

// runConfig is the run configuration the settings and run's flags describe,
// validated. Without --days, --since or --until a run reads the days setting.
func runConfig(cmd *cobra.Command, state string, s *config.Settings) (config.RunConfig, error) {
	f := cmd.Flags()
	cfg := s.RunConfig()
	if f.Changed("days") {
		days, _ := f.GetInt("days")
		if days < 1 {
			return cfg, fmt.Errorf("--days must be at least 1")
		}
		cfg.Days = days
	}
	for flag, at := range map[string]*time.Time{"since": &cfg.Start, "until": &cfg.End} {
		v, _ := f.GetString(flag)
		if v == "" {
			continue
		}
		stamp, err := runDate(v, flag == "until")
		if err != nil {
			return cfg, fmt.Errorf("--%s: %w", flag, err)
		}
		*at = stamp
	}
	if f.Changed("source") {
		sources, _ := f.GetStringArray("source")
		cfg.Sources = []string{}
		for _, s := range sources {
			for _, item := range strings.Split(s, ",") {
				cfg.Sources = append(cfg.Sources, strings.TrimSpace(item))
			}
		}
	}
	if v, _ := f.GetString("workspace"); v != "" {
		cfg.Workspace = fsutil.Absolute(v)
	}
	return cfg, cfg.Validate(state)
}

// runDate accepts a date, read in local time, or a full timestamp. A date
// given as an end covers that whole day.
func runDate(v string, end bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, nil
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("use YYYY-MM-DD or a full timestamp such as 2026-09-01T00:00:00Z")
	}
	if end {
		t = t.AddDate(0, 0, 1).Add(-time.Second)
	}
	return t, nil
}

func runNow(cmd *cobra.Command, g *globals) (err error) {
	ctx := cmd.Context()
	w := g.stateDir()
	var result *store.Run
	var out runOutcome
	started, preview := time.Now(), false
	// Sent for a run that fails before it reads, too; a preview is not a run.
	defer func() {
		if !preview {
			g.trackRun(result, analytics.DramRunCompletedTrigger_Manual, started, err, out)
		}
	}()
	s, err := config.LoadSettings(w.Path)
	if err != nil {
		return classed(analytics.DramRunCompletedErrorClass_Settings, err)
	}
	cfg, err := runConfig(cmd, w.Path, s)
	if err != nil {
		return classed(analytics.DramRunCompletedErrorClass_Settings, err)
	}
	local, _ := cmd.Flags().GetString("local-pack")
	if local != "" {
		local = fsutil.Absolute(local)
	}
	set, err := loadWithLocal(g.state, local)
	if err != nil {
		return classed(analytics.DramRunCompletedErrorClass_Packs, err)
	}
	if preview, _ = cmd.Flags().GetBool("preview"); preview {
		return runPreview(cmd, w, cfg, set)
	}
	o := runOptions(cfg, set)
	o.NoSave, _ = cmd.Flags().GetBool("no-save")
	// A working pack's run, or one that is thrown away, is read as it is:
	// no model refresh and no browser over the saved recommendations.
	asIs := local != "" || o.NoSave
	if !asIs {
		defer markReviewRunning(w.Path, started, cfg.Duration)()
	}
	err = runAIProgress(ctx, cmd, "Reading local AI histories…", func(ctx context.Context) error {
		var read *collected.Report
		result, read, err = checkNow(ctx, w, o)
		out.read = readOf(read)
		if err != nil || asIs {
			return err
		}
		// The model blocks run on the same gate the scheduled run uses, so
		// one run a day proposes and the rest carry forward.
		progress := spinnerProgress(func(line string) { _, _ = fmt.Fprintln(cmd.ErrOrStderr(), line) })
		what, f, recsErr := recsAfterRun(ctx, w, s, cfg.Duration-time.Since(started), progress)
		out.refresh, out.refreshErr = f, recsErr
		if f != nil {
			out.usage, out.byAgent = f.usage, f.byAgent
			g.track(f.life.events...)
			for _, line := range f.sampled {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), ui.Muted(line+"."))
			}
		}
		if recsErr != nil {
			// The code checks are saved; only the propose stage failed, so
			// the run still reports what it found.
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), ui.Caution("Recommendations were not refreshed: "+recsErr.Error()))
		}
		if what == "refreshed" {
			result, err = store.LoadLatest(w.Path)
		}
		return err
	})
	if err != nil {
		return err
	}
	// A run that found something opens the browser over it; one that found
	// nothing draws its own summary, which is what says so.
	plain, _ := cmd.Flags().GetBool("plain")
	if !plain && !asIs && canBrowse(cmd) {
		if l, lErr := recsList(g); lErr == nil && len(l.Active().Items) > 0 {
			g.trackRecsViewed(l.Active(), analytics.DramRecommendationActionedView_Browser, analytics.DramRecommendationsViewedOpenedBy_Run)
			return tui.Browse(cmd.OutOrStdout(), cmd.InOrStdin(), l.Active(), runRead(result), recsActions(g, false))
		}
	}
	return emitRun(cmd, result)
}

// emitRun writes the saved run: the store verbatim with --json, else what the
// terminal renderer draws of it.
func emitRun(cmd *cobra.Command, result *store.Run) error {
	if asJSON(cmd) {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	return render.TerminalRenderer{}.Draw(cmd.OutOrStdout(), result)
}

// checkNow is one run that reads the histories and runs the packs' checks.
// It returns what it read too, which is nil when it could not read.
func checkNow(ctx context.Context, w *pipeline.StateDir, o pipeline.RunOptions) (*store.Run, *collected.Report, error) {
	ctx, cancel := o.Bounded(ctx)
	defer cancel()
	p, err := w.Begin(ctx, o)
	if err != nil {
		return nil, nil, err
	}
	defer p.Close()
	r, err := p.Check(ctx)
	return r, p.Input, err
}

// scheduledRun is one bounded background run from the saved settings. It
// exits zero when another run holds the state directory, so schedulers do
// not treat it as a crash. Any other failure is recorded and returned.
func scheduledRun(cmd *cobra.Command, g *globals) error {
	w := g.stateDir()
	started := time.Now()
	failed := func(err error) error {
		g.trackRun(nil, analytics.DramRunCompletedTrigger_Scheduled, started, err, runOutcome{})
		return errors.Join(err, recordScheduledRun(w.Path, started, nil, err))
	}
	s, err := config.LoadSettings(w.Path)
	if err != nil {
		return failed(classed(analytics.DramRunCompletedErrorClass_Settings, err))
	}
	cfg := s.RunConfig()
	if err := cfg.Validate(w.Path); err != nil {
		return failed(classed(analytics.DramRunCompletedErrorClass_Settings, err))
	}
	set, err := loadPacks(g.state, "")
	if err != nil {
		return failed(classed(analytics.DramRunCompletedErrorClass_Packs, err))
	}
	o := runOptions(cfg, set)
	ctx, cancel := o.Bounded(cmd.Context())
	defer cancel()
	p, err := w.Begin(ctx, o)
	if errors.Is(err, fsutil.ErrHeld) {
		schedule.Log(w.Path, "skipped: "+err.Error())
		return nil
	}
	if err != nil {
		return failed(err)
	}
	defer p.Close()
	defer markReviewRunning(w.Path, started, cfg.Duration)()
	run, runErr := p.Check(ctx)
	// The event is sent after the refresh, so it counts the refresh's calls.
	out := runOutcome{read: readOf(p.Input)}
	defer func() { g.trackRun(run, analytics.DramRunCompletedTrigger_Scheduled, started, runErr, out) }()
	if err := recordScheduledRun(w.Path, started, run, runErr); err != nil {
		return err
	}
	// Recommendations refresh after a run that worked, in the time left, so
	// they never hold up the result. Close first: the refresh takes the lock.
	p.Close()
	if runErr == nil {
		what, f, recsErr := recsAfterRun(ctx, w, s, cfg.Duration-time.Since(started), func(string) {})
		out.refresh, out.refreshErr = f, recsErr
		logRecs(w, what, recsErr)
		if f != nil {
			out.usage, out.byAgent = f.usage, f.byAgent
			g.track(f.life.events...)
			for _, line := range f.sampled {
				logRecs(w, line, nil)
			}
		}
	}
	return runErr
}

// minRecsTime is the least time a scheduled run must have left to refresh
// recommendations.
const minRecsTime = time.Minute

// recsInterval is the least time between scheduled refreshes.
const recsInterval = 24 * time.Hour

// logRecs records what the propose stage did in the service log.
func logRecs(w *pipeline.StateDir, what string, err error) {
	if err != nil {
		what = "failed: " + err.Error()
	}
	schedule.Log(w.Path, "recommendations: "+what)
}

// recsAfterRun proposes within left, at most once per recsInterval, held to
// the 7-day pace. It says what happened, and what the refresh did when it
// made one; the code checks are already saved either way.
func recsAfterRun(ctx context.Context, w *pipeline.StateDir, s *config.Settings, left time.Duration, progress func(string)) (string, *refreshOutcome, error) {
	if left < minRecsTime {
		return "skipped, the run used its time", nil, nil
	}
	c, err := propose.LoadCandidates(w.Path)
	if err != nil {
		return "", nil, err
	}
	if c.RefreshedAt != nil && time.Since(*c.RefreshedAt) < recsInterval {
		return "skipped, refreshed in the last day", nil, nil
	}
	bounded := *s
	bounded.Limits.Duration = left
	out, err := refreshRecs(ctx, w, &bounded, progress, true)
	if err != nil {
		return "", &out, err
	}
	return "refreshed", &out, nil
}

// refreshLogin renews an expired Infracost login, so telemetry, which never
// refreshes, stays linked to it. A run that cannot refresh goes on without.
func refreshLogin(ctx context.Context) {
	c, err := auth.New()
	if err == nil {
		err = c.Refresh(ctx)
	}
	if err != nil {
		slog.Debug("login refresh failed", "err", err)
	}
}

// runRead is the browser's title line: the window a run read and how much of
// it, as the card it replaces says.
func runRead(r *store.Run) string {
	if r == nil {
		return ""
	}
	return text.Range(r.Window.Start, r.Window.End) + " " + ui.GlyphSeparator + " " + text.Plural(r.Sessions, "session") + " read"
}
