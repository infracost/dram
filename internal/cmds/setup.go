package cmds

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
	"github.com/infracost/dram/version"
	"github.com/spf13/cobra"
)

func setupCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "setup",
		Short: "Set up Dram; --yes takes the defaults",
		Long: "Find your agent CLIs and logs, test each account, save settings and turn on the background run.\n" +
			"With --yes, take every default without asking: all active history locations, no account test or first run, and the schedule on.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			yes, _ := cmd.Flags().GetBool("yes")
			if yes {
				result, err := setupDefaults(cmd.Context(), g)
				if err != nil {
					return err
				}
				return emitResult(cmd, result, render.Setup)
			}
			if asJSON(cmd) || !ui.IsInteractive() {
				return fmt.Errorf("setup asks questions; run it in a terminal, or pass --yes to take the defaults")
			}
			return runSetupWizard(cmd, g)
		},
	}
	c.Flags().Bool("yes", false, "Take the defaults without asking")
	return c
}

// setupDefaults is setup with every question answered by its default.
func setupDefaults(ctx context.Context, g *globals) (*collected.SetupResult, error) {
	w := g.stateDir()
	s, err := config.LoadSettings(w.Path)
	// The defaults would read all history, which the earlier settings may
	// have limited, so the choices have to be made again by hand.
	if stopped := (*config.LegacyError)(nil); errors.As(err, &stopped) {
		return nil, errors.New("settings from an earlier version need choosing again; run " + config.CommandName + " setup (without --yes)")
	}
	if err != nil {
		return nil, err
	}
	_, savedErr := os.Stat(filepath.Join(w.Path, config.SettingsFile))
	agents := agent.Detect(ctx, setupBinaries(s, savedErr == nil))
	plan := planSetup(agents, savedAndFoundLocations(s), savedSelection(s, savedErr == nil), savedOffered(s))
	if len(plan.Selected()) == 0 {
		if len(plan.Blocked()) > 0 {
			return nil, errors.New("recent agent history was found, but no agent CLI that can review it; run " + config.CommandName + " doctor")
		}
		return nil, errors.New("no recent AI agent activity found")
	}
	result, err := saveSetup(w, plan)
	if err != nil {
		return nil, err
	}
	if result.Telemetry, err = telemetrySetting(w.Path); err != nil {
		return nil, err
	}
	installed, err := scheduleOn(ctx, w.Path, s.Schedule.Every)
	if errors.Is(err, schedule.ErrNoSystemd) {
		g.track(setupCompleted(agents, false))
		result.ScheduleSkipped = err.Error()
		return result, nil
	}
	if err != nil {
		g.track(setupCompleted(agents, false))
		return nil, fmt.Errorf("settings saved, but the background run could not be turned on: %w", err)
	}
	result.Schedule = installed
	g.track(setupCompleted(agents, true))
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

// telemetrySetting is the saved answer to the usage data question, or
// "unanswered". setup --yes reports it and never answers it.
func telemetrySetting(state string) (string, error) {
	s, err := config.LoadSettings(state)
	if err != nil {
		return "", err
	}
	if answer := s.Telemetry; answer != "" {
		return answer, nil
	}
	return "unanswered", nil
}

// askTelemetry asks the usage data question unless it was answered. Enter
// takes yes; Esc leaves it unanswered and saves nothing.
func askTelemetry(state string) error {
	if answer, err := telemetrySetting(state); err != nil || answer != "unanswered" {
		return err
	}
	on := true
	fmt.Println()
	err := ui.Prompt(huh.NewConfirm().
		Title("Send telemetry to Infracost? (Y/n)").
		Description(telemetry.Prompt).
		Affirmative("Yes").
		Negative("No").
		Value(&on))
	if errors.Is(err, huh.ErrUserAborted) {
		return nil
	}
	if err != nil {
		return err
	}
	return config.UpdateSettings(state, func(s *config.Settings) error {
		s.Telemetry = cmp.Or(s.Telemetry, map[bool]string{true: "on", false: "off"}[on])
		return nil
	})
}

// setupCompleted describes a finished setup: which agents can review and
// whether the background run is on.
func setupCompleted(agents []agent.Presence, scheduled bool) telemetry.SetupCompleted {
	e := telemetry.SetupCompleted{ScheduleOn: scheduled}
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
	return &collected.SetupResult{Configured: true, StateDir: w.Path, Name: s.Name, NextStep: config.CommandName + " run"}, nil
}

// runSetupWizard runs interactive setup: detect agents, choose history, test
// each account, save, schedule and offer a first pass.
func runSetupWizard(cmd *cobra.Command, g *globals) error {
	statePath := g.state
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprint(out, "\n"+ui.Banner(version.Version))

	ctx := cmd.Context()
	w := g.stateDir()
	settings, carried, err := setupSettings(statePath)
	if err != nil {
		return err
	}
	_, savedErr := os.Stat(filepath.Join(statePath, config.SettingsFile))
	hasSaved := savedErr == nil
	binaries := setupBinaries(settings, hasSaved)
	var agents []agent.Presence
	_, _ = fmt.Fprintln(out)
	if err := ui.RunWithSpinnerErr(ctx, "Looking for AI coding agents…", func(ctx context.Context) error {
		agents = agent.Detect(ctx, binaries)
		return nil
	}); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errSetupCancelled
	}
	for _, a := range agents {
		renderPresenceProblem(a)
	}

	var locations []sessions.LocationActivity
	_, _ = fmt.Fprintln(out)
	if err := ui.RunWithSpinnerErr(ctx, "Checking recent activity…", func(context.Context) error {
		locations = savedAndFoundLocations(settings)
		return nil
	}); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errSetupCancelled
	}
	plan := planSetup(agents, locations, savedSelection(settings, hasSaved), savedOffered(settings))
	if carried {
		plan.askAgain(settings.Sources)
	}
	for i := range plan.Agents {
		if a := &plan.Agents[i]; a.Usable() && a.Ask {
			if err := chooseLocations(a); err != nil {
				return err
			}
		}
	}
	ui.Heading("Your AI coding agents")
	for i := range plan.Agents {
		a := &plan.Agents[i]
		if !a.Usable() {
			recent := 0
			for _, l := range a.Locations {
				if l.Active() {
					recent += l.Recent
				}
			}
			if recent > 0 {
				ui.Warnf("%s: %s found, but the agent couldn't be run", agentLabel(a.Presence.Agent), recentSessions(recent))
			}
			continue
		}
		renderAgent(a)
		for _, l := range a.Locations {
			if l.Active() && !a.Selected[l.Root] {
				_, _ = fmt.Fprintf(out, "  %s  %s %s\n", ui.MarkSkip(), agentLabel(l.Source), ui.Muted(fsutil.Tilde(l.Root)+" not included ("+recentSessions(l.Recent)+")"))
			}
		}
	}
	if len(plan.Selected()) == 0 {
		if blocked := plan.Blocked(); len(blocked) > 0 {
			names := []string{}
			for _, a := range blocked {
				names = append(names, render.AgentName(a.Presence.Agent))
			}
			_, _ = fmt.Fprint(out, "\n"+ui.InstructionsCard("No agent available to review your history",
				"Recent "+strings.Join(names, " and ")+" sessions were found, but setup could not run "+strings.Join(names, " or ")+" (see AI coding agents above).\n\n"+
					"Fix the agent and run "+ui.Code(config.CommandName+" setup")+" again, or point setup at a working executable with "+ui.Code(config.CommandName+" config set agents.claude.binary PATH")+"."))
			return errors.New("no usable agent for the recent history found")
		}
		_, _ = fmt.Fprint(out, "\n"+ui.InstructionsCard("No recent AI agent activity found",
			"Setup found no Claude Code, Codex or Copilot sessions from the last 30 days on this machine.\n\n"+
				"Use an agent for a while and run "+ui.Code(config.CommandName+" setup")+" again, or point setup at your history with "+ui.Code(config.CommandName+" config set agents.claude.locations PATH")+"."))
		return errors.New("no recent AI agent activity found")
	}

	workChosen, err := chooseWork(ctx, settings, plan.Selected())
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errSetupCancelled
	}

	outcome := setupOutcome{}
	if _, err := saveSetup(w, plan); err != nil {
		return err
	}
	if err := config.UpdateSettings(statePath, func(s *config.Settings) error { return saveWork(s, workChosen) }); err != nil {
		return err
	}
	if err := askTelemetry(statePath); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errSetupCancelled
	}
	scheduled := scheduleInstalled(ctx, w, hasSaved)
	install, every := false, settings.Schedule.Every
	if err := scheduleSteps(ctx, w, scheduled, &outcome, func() error {
		ui.Section("First review")
		_, err := runSetupStep("Review a sample of your sessions now?", false, func() error {
			return firstRun(cmd, g, &outcome)
		})
		return err
	}, func() (bool, time.Duration, error) {
		interval := every.Seconds()
		if !scheduled {
			ran, err := runSetupStep("Turn on the background run?", true, func() error {
				return chooseInterval(&interval)
			})
			if err != nil {
				return false, 0, err
			}
			install = ran
		}
		every = time.Duration(interval) * time.Second
		return install, every, config.UpdateSettings(statePath, func(s *config.Settings) error { s.Schedule.Every = every; return nil })
	}); err != nil {
		return err
	}
	g.track(setupCompleted(agents, outcome.Scheduled))
	_, _ = fmt.Fprint(out, "\n"+ui.DoneCard(setupDoneContent(outcome.nextSteps())))
	return nil
}

// errSetupCancelled ends setup after an interrupt, before the next question
// puts the terminal in raw mode for the forced exit to leave behind.
var errSetupCancelled = errors.New("setup cancelled")

// runSetupStep asks a Yes/Skip question, with Yes preselected when yes is
// set, and runs fn when the user accepts. Declining, aborting the prompt or a
// non-interactive terminal skip it silently. It reports whether fn ran.
func runSetupStep(title string, yes bool, fn func() error) (bool, error) {
	if !ui.IsInteractive() {
		return false, nil
	}
	confirm := yes
	err := ui.Prompt(huh.NewConfirm().Title(title).Affirmative("Yes").Negative("Skip").Value(&confirm))
	if err != nil && !errors.Is(err, huh.ErrUserAborted) {
		return false, err
	}
	if err != nil || !confirm {
		return false, nil
	}
	return true, fn()
}

func agentLabel(name string) string {
	return ui.IconPrefix(name) + ui.Bold(ui.Branded(name, render.AgentName(name)))
}

// renderPresenceProblem says why an installed agent can't be used; agents
// that work, or aren't installed, are left for the per-agent summary.
func renderPresenceProblem(a agent.Presence) {
	label := agentLabel(a.Agent)
	switch {
	case !a.Installed:
	case a.Missing != "":
		ui.Warnf("%s is installed but too old (missing %s)", label, a.Missing)
		fmt.Print(ui.InstructionsCard("Update "+render.AgentName(a.Agent), upgradeHint(a.Agent)+"\n\nThen run "+ui.Code(config.CommandName+" setup")+" again to include it."))
	case !a.Compatible:
		ui.Warnf("%s could not be checked: %s", label, firstLineOf(a.Error))
	}
}

// renderAgent is one line per agent: its version and the sessions that will
// be reviewed, with notes for history setup had to find or save specially.
func renderAgent(a *setupAgent) {
	selected := a.SelectedLocations()
	if len(selected) == 0 {
		if len(a.Locations) > 0 {
			ui.Warnf("%s: no recent sessions, so it won't be reviewed", agentLabel(a.Presence.Agent))
		}
		return
	}
	recent := 0
	for _, l := range selected {
		recent += l.Recent
	}
	line := agentLabel(a.Presence.Agent)
	if a.Presence.Version != "" {
		line += " " + ui.Muted(a.Presence.Version)
	}
	line += ": " + recentSessions(recent)
	if len(selected) > 1 {
		line += fmt.Sprintf(" from %d places", len(selected))
	}
	ui.Success(line)
	for _, l := range selected {
		if l.EnvOnly {
			ui.Hint(5, ui.Muted("Will save "+fsutil.Tilde(l.Root)+" so scheduled runs find it (now only set via "+agent.ConfigEnv[l.Source]+")"))
		}
	}
}

const otherLocation = "\x00other"

// chooseLocations asks which of an agent's history locations to review.
func chooseLocations(a *setupAgent) error {
	for {
		chosen := []string{}
		fmt.Println()
		err := ui.Prompt(locationPicker(a, &chosen))
		if errors.Is(err, huh.ErrUserAborted) {
			return nil
		}
		if err != nil {
			return err
		}
		a.Selected = map[string]bool{}
		other := false
		for _, root := range chosen {
			if root == otherLocation {
				other = true
				continue
			}
			a.Selected[root] = true
		}
		if !other {
			return nil
		}
		l, err := askOtherLocation(a.Presence.Agent)
		if err != nil {
			return err
		}
		if l.Root != "" {
			a.Locations = append(a.Locations, l)
			a.Selected[l.Root] = true
		}
	}
}

// locationPicker lists every location with the current selection ticked.
func locationPicker(a *setupAgent, chosen *[]string) *huh.MultiSelect[string] {
	options := make([]huh.Option[string], 0, len(a.Locations)+1)
	*chosen = (*chosen)[:0]
	for _, l := range a.Locations {
		options = append(options, huh.NewOption(locationOption(l), l.Root))
		if a.Selected[l.Root] {
			*chosen = append(*chosen, l.Root)
		}
	}
	options = append(options, huh.NewOption("Other…", otherLocation))
	// Ticks are applied through Value after Options: huh scrolls to the
	// first preselected option, which would hide everything above it.
	return huh.NewMultiSelect[string]().
		Title("Which " + render.AgentName(a.Presence.Agent) + " history should be reviewed?").
		Description("Space to toggle, Enter to confirm").
		Options(options...).
		Value(chosen)
}

func locationOption(l sessions.LocationActivity) string {
	s := fsutil.Tilde(l.Root) + ", " + fmt.Sprintf("%d recent sessions", l.Recent)
	if !l.Latest.IsZero() {
		s += ", last used " + text.Ago(l.Latest, time.Now())
	}
	if l.EnvOnly {
		s += ", from " + agent.ConfigEnv[l.Source]
	}
	return s
}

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

// askOtherLocation asks for source's history location and scans it.
func askOtherLocation(source string) (sessions.LocationActivity, error) {
	var path string
	var found sessions.LocationActivity
	err := ui.Prompt(huh.NewInput().
		Title(render.SourceName(source) + " history location").
		Description("The directory that contains " + map[string]string{config.Claude: "projects/", config.Codex: "sessions/", config.Copilot: "session-state/"}[source] + "; leave empty to go back").
		Value(&path).
		Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return nil
			}
			found = sessions.ScanPath(source, strings.TrimSpace(s))
			if found.Files == 0 {
				return fmt.Errorf("no %s sessions found there", render.SourceName(source))
			}
			return nil
		}))
	if errors.Is(err, huh.ErrUserAborted) || strings.TrimSpace(path) == "" {
		return sessions.LocationActivity{}, nil
	}
	return found, err
}

func chooseInterval(interval *float64) error {
	choice := fmt.Sprint(int(*interval))
	options := []huh.Option[string]{huh.NewOption("Every 6 hours (recommended)", "21600"), huh.NewOption("Every hour", "3600"), huh.NewOption("Once a day", "86400")}
	err := ui.Prompt(huh.NewSelect[string]().Title("How often?").Options(options...).Value(&choice))
	if err != nil && !errors.Is(err, huh.ErrUserAborted) {
		return err
	}
	_, err = fmt.Sscan(choice, interval)
	return err
}

// scheduleInstalled reports a working existing schedule, so a re-run skips
// the question.
func scheduleInstalled(ctx context.Context, w *pipeline.StateDir, saved bool) bool {
	if !saved {
		return false
	}
	s := scheduleStatus(ctx, w.Path)
	return s.Installed && s.SchedulerLoaded
}

// scheduleSteps runs the first review, then asks about the background run,
// then installs the schedule.
func scheduleSteps(ctx context.Context, w *pipeline.StateDir, scheduled bool, outcome *setupOutcome, first func() error, ask func() (bool, time.Duration, error)) error {
	firstErr := first()
	if ctx.Err() != nil {
		return errSetupCancelled
	}
	ui.Section("Background run")
	install, every, err := ask()
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errSetupCancelled
	}
	switch {
	case scheduled:
		// The schedule runs the installed copy; refresh it so background
		// runs use this build.
		if self, err := schedule.InstallSelf(ctx); err != nil {
			ui.Warnf("Could not update %s: %v", fsutil.Tilde(self.Path), err)
		} else if self.Copied {
			ui.Success("Updated " + fsutil.Tilde(self.Path))
		}
		ui.Success("Background run already on")
		outcome.Scheduled = true
	case install:
		if err := scheduleBackgroundRun(ctx, w, every); err != nil {
			ui.Failf("Scheduling failed: %v", err)
			outcome.Problems = true
		} else {
			outcome.Scheduled = true
		}
	default:
		ui.Skipped("Background runs skipped. " + ui.Muted("To run in the background later, run "+ui.Code(config.CommandName+" schedule on")+"."))
	}
	return firstErr
}

func scheduleBackgroundRun(ctx context.Context, w *pipeline.StateDir, every time.Duration) error {
	var result *collected.ScheduleOnResult
	if err := ui.RunWithSpinnerErr(ctx, "Turning on the background run…", func(ctx context.Context) error {
		var err error
		result, err = scheduleOn(ctx, w.Path, every)
		return err
	}); err != nil {
		return err
	}
	if result.ExecutableCopied {
		ui.Success("Installed to " + fsutil.Tilde(result.Executable))
	}
	if dir := filepath.Dir(result.Executable); !result.ExecutableOnPath {
		ui.Warn(fsutil.Tilde(dir) + " is not on your PATH")
		ui.Hint(5, "Add "+ui.Code(`export PATH="`+dir+`:$PATH"`)+" to your shell profile to run "+ui.Code(config.CommandName)+" by name")
	}
	ui.Successf("Scheduled every %s %s", render.Duration(result.IntervalSeconds), ui.Muted("("+render.Text(result.Mechanism)+")"))
	if result.Note != "" {
		ui.Hint(5, ui.Muted(result.Note))
	}
	return nil
}

// setupDoneContent is the closing card body, listing steps under "What's
// next?".
func setupDoneContent(steps []nextStep) string {
	var b strings.Builder
	b.WriteString(ui.BoldBrand("Setup complete") + "\n\n" + ui.Muted("What's next?") + "\n")
	for _, s := range steps {
		b.WriteString(ui.MarkHint() + " " + ui.Bold(s.command) + " " + ui.Muted(s.text) + "\n")
	}
	return b.String()
}
