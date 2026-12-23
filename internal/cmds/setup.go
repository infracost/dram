package cmds

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
)

func setupCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "setup",
		Short: "Set up Dram, or change what you chose",
		Long: "Find your coding agents and their sessions, show what Dram will do, and wait for Enter. Then add the plugin to Claude Code, turn on automatic reviews and start a review.\n" +
			"Run it again to see your choices and change them.\n" +
			"With --yes, take the defaults without asking: every agent with recent sessions and automatic reviews on. It adds no plugin. On macOS, turning on automatic reviews also starts the first one.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a := &setupAttempt{step: analytics.DramSetupFailedStep_Detect}
			err := setupWith(cmd, g, a)
			if err != nil && !a.completed {
				a.interrupted = cmd.Context().Err() != nil
				g.track(telemetry.Of(analytics.TrackDramSetupFailed, setupFailed(err, a)))
			}
			return err
		},
	}
	c.Flags().Bool("yes", false, "Take the defaults without asking")
	return c
}

func setupWith(cmd *cobra.Command, g *globals, a *setupAttempt) error {
	if yes, _ := cmd.Flags().GetBool("yes"); yes {
		result, err := setupDefaults(cmd.Context(), g, a)
		if err != nil {
			return err
		}
		return emitResult(cmd, result, render.Setup)
	}
	if asJSON(cmd) || !atTerminal() {
		return setupFailure(analytics.DramSetupFailedReason_NotInteractive, errors.New("setup asks questions; run it in a terminal, or pass --yes to take the defaults"))
	}
	return runSetup(cmd, g, a)
}

// atTerminal reports whether a person can see setup's screen, which draws on
// stderr, and answer it; tests replace it.
var atTerminal = ui.HasTerminal

// setupDefaults is setup with every question answered by its default.
func setupDefaults(ctx context.Context, g *globals, a *setupAttempt) (*collected.SetupResult, error) {
	w := g.stateDir()
	s, err := config.LoadSettings(w.Path)
	// The defaults would read all history, which the earlier settings may
	// have limited, so the choices have to be made again by hand.
	if stopped := (*config.LegacyError)(nil); errors.As(err, &stopped) {
		return nil, setupFailure(analytics.DramSetupFailedReason_LegacySettings, errors.New("settings from an earlier version need choosing again; run "+config.CommandName+" setup (without --yes)"))
	}
	if err != nil {
		return nil, setupFailure(analytics.DramSetupFailedReason_SettingsError, err)
	}
	_, savedErr := os.Stat(filepath.Join(w.Path, config.SettingsFile))
	agents := agent.Detect(ctx, setupBinaries(s, savedErr == nil))
	a.detected(agents)
	plan := planSetup(agents, savedAndFoundLocations(s), savedSelection(s, savedErr == nil), savedOffered(s))
	if len(plan.Selected()) == 0 {
		if len(plan.Blocked()) > 0 {
			return nil, setupFailure(analytics.DramSetupFailedReason_AgentsBlocked, errors.New("recent agent history was found, but no agent CLI that can review it; run "+config.CommandName+" doctor"))
		}
		return nil, setupFailure(analytics.DramSetupFailedReason_NoHistory, errors.New("no recent AI agent activity found"))
	}
	a.step = analytics.DramSetupFailedStep_Apply
	result, err := saveSetup(w, plan)
	if err != nil {
		return nil, setupFailure(analytics.DramSetupFailedReason_SettingsError, err)
	}
	// Taking the defaults replaces whatever an earlier setup was stopped on.
	if warning := clearStopped(w.Path); warning != "" {
		_, _ = fmt.Fprint(os.Stderr, warning)
	}
	if result.Telemetry, err = telemetrySetting(w.Path); err != nil {
		return nil, setupFailure(analytics.DramSetupFailedReason_SettingsError, err)
	}
	was := scheduleFileExists(w.Path)
	installed, err := scheduleOn(ctx, w.Path, s.Schedule.Every)
	g.scheduleChanged(was, analytics.DramScheduleChangedVia_Setup)
	// Setup is complete once its settings are saved: a schedule that could
	// not be turned on is not also a failure.
	if errors.Is(err, schedule.ErrNoSystemd) {
		a.done(g, agents, false)
		result.ScheduleSkipped = err.Error()
		return result, nil
	}
	if err != nil {
		a.done(g, agents, false)
		return nil, fmt.Errorf("settings saved, but the background run could not be turned on: %w", err)
	}
	result.Schedule = installed
	a.done(g, agents, true)
	return result, nil
}

// setupSettings are the settings the setup wizard starts from, and whether
// they were carried over from an earlier version that could not be converted.
// Then it starts from the defaults and the earlier settings that only narrow
// what is read, and leaves the old file in place until saveSetup saves the
// new answers, so a setup cut short still stops every command. An earlier
// value it can't read is moved to the settings file at once, where it stops
// every command until config set or unset replaces it.
func setupSettings(state string) (*config.Settings, bool, error) {
	s, err := config.LoadSettings(state)
	var stopped *config.LegacyError
	if !errors.As(err, &stopped) {
		return s, false, err
	}
	s, kept, refused := config.LegacyLimits(state)
	if len(refused) > 0 {
		if err := config.SetAsideLegacy(state); err != nil {
			return nil, false, err
		}
		return setupSettings(state)
	}
	ui.Warn("Settings from an earlier version " + stopped.Reason() + ", so setup asks about your history again; the old file is kept as config.json.migrated")
	for _, name := range kept {
		k, _ := config.Lookup(name)
		ui.Hint(2, ui.Muted("Kept "+name+": "+config.Format(k.Value(s))))
	}
	return s, true, nil
}

// telemetrySetting is whether telemetry is on, "on" or "off", from the saved
// setting and the environment. setup --yes reports it in --json and never
// changes it.
func telemetrySetting(state string) (string, error) {
	s, err := config.LoadSettings(state)
	if err != nil {
		return "", err
	}
	if telemetryConsent(s).Mode == telemetry.On {
		return "on", nil
	}
	return "off", nil
}

// setupCompleted describes a finished setup: which agents can review and
// whether the background run is on.
func setupCompleted(agents []agent.Presence, scheduled bool) analytics.DramSetupCompletedProperties {
	e := analytics.DramSetupCompletedProperties{ScheduleOn: scheduled}
	for _, a := range agents {
		switch a.Agent {
		case config.Claude:
			e.ClaudeFound = a.Compatible
		case config.Codex:
			e.CodexFound = a.Compatible
		case config.Copilot:
			e.CopilotFound = a.Compatible
		}
	}
	return e
}

// saveSetup saves the chosen locations and the agent executables found. It
// checks the result first, so a refused plan writes nothing.
func saveSetup(w *pipeline.StateDir, plan setupPlan) (*collected.SetupResult, error) {
	change := func(s *config.Settings) error {
		if err := plan.Save(s); err != nil {
			return err
		}
		return validateSettings(s, w.Path)
	}
	s, err := config.LoadSettings(w.Path)
	var stopped *config.LegacyError
	if errors.As(err, &stopped) {
		// The questions are answered, so the earlier settings can go.
		if err = config.SetAsideLegacy(w.Path); err == nil {
			s, err = config.LoadSettings(w.Path)
		}
	}
	if err != nil {
		return nil, err
	}
	if err := change(s); err != nil {
		return nil, err
	}
	if err := config.UpdateSettings(w.Path, change); err != nil {
		return nil, err
	}
	markFirstSetup(w.Path)
	return &collected.SetupResult{Configured: true, StateDir: w.Path, Name: s.Name, NextStep: config.CommandName + " run"}, nil
}

// errSetupCancelled ends setup after an interrupt.
var errSetupCancelled = errors.New("setup cancelled")

// setupBinaries are the agent executables setup probes: the saved ones once
// settings exist, otherwise only those set explicitly.
func setupBinaries(s *config.Settings, saved bool) map[string]string {
	out := map[string]string{}
	for name, a := range reviewOptions(s).Agents {
		if saved || s.Agents.Of(name).Binary != "" {
			out[name] = a.Binary
		}
	}
	return out
}

// savedAndFoundLocations are the saved history locations followed by the
// ones a run would find without them, so setup can offer new ones.
func savedAndFoundLocations(s *config.Settings) []sessions.LocationActivity {
	locations := sessions.ScanLocations(s.RunConfig().Locations)
	if len(s.RunConfig().Locations) > 0 {
		locations = mergeLocations(locations, sessions.ScanLocations(nil))
	}
	return locations
}

func mergeLocations(locations, found []sessions.LocationActivity) []sessions.LocationActivity {
	have := map[string]bool{}
	for _, l := range locations {
		have[l.Source+"\x00"+l.Root] = true
	}
	for _, l := range found {
		if !have[l.Source+"\x00"+l.Root] {
			locations = append(locations, l)
			have[l.Source+"\x00"+l.Root] = true
		}
	}
	return locations
}

// scheduleInstalled reports whether a working schedule is in place.
func scheduleInstalled(ctx context.Context, w *pipeline.StateDir) bool {
	s := scheduleStatus(ctx, w.Path)
	return s.Installed && s.SchedulerLoaded
}
