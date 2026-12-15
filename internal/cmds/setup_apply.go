package cmds

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/claudeplugin"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/ui"
)

// applySteps are the steps that carry out confirmed choices, and what setup
// says after them: where the person goes next. A step that fails says what to
// run by hand and does not stop the steps after it; only failing to save does.
func applySteps(g *globals, c, before setupChoices, agents []agent.Presence) ([]setupStep, func(width int) string) {
	w := g.stateDir()
	plugin, started, reviewing := false, false, false
	// A first run saves every choice on the summary. After that setup saves
	// only what the person changed, so a setting they never saw stays as it is.
	saveSelection := !before.Saved || !sameSelection(c.Plan, before.Plan)
	saveTelemetry := c.TelemetryEnv == "" && (!before.Saved || c.Telemetry != before.Telemetry)
	pluginLabel, pluginUndone := "Adding the Dram plugin to Claude Code", "Dram plugin not added to Claude Code"
	if !c.Plugin {
		pluginLabel, pluginUndone = "Removing the Dram plugin from Claude Code", "Dram plugin not removed from Claude Code"
	}
	scheduleLabel, scheduleUndone := "Turning on automatic reviews", "Automatic reviews not turned on"
	switch {
	case c.Reviews && before.Reviews && c.Every == before.Every:
		scheduleLabel, scheduleUndone = "Updating automatic reviews", "Automatic reviews not updated"
	case c.Reviews && before.Reviews:
		scheduleLabel, scheduleUndone = "Changing how often Dram reviews", "Review interval not changed"
	case !c.Reviews:
		scheduleLabel, scheduleUndone = "Turning off automatic reviews", "Automatic reviews not turned off"
	}
	reviewLabel, reviewUndone := "Starting your first review", "First review not started"
	if before.Saved {
		reviewLabel, reviewUndone = "Starting a review", "Review not started"
	}
	// The order matters: starting a review reads whether turning the schedule
	// on already started one.
	steps := []setupStep{
		{
			label: "Saving your settings", undone: "Settings not saved", done: "Saved your settings", atomic: true,
			skip: func() bool { return !saveSelection && !saveTelemetry },
			run: func(context.Context) error {
				if saveSelection {
					if _, err := saveSetup(w, c.Plan); err != nil {
						return err
					}
				}
				if saveTelemetry {
					if err := config.UpdateSettings(w.Path, func(s *config.Settings) error {
						s.Telemetry = "off"
						if c.Telemetry {
							s.Telemetry = "on"
						}
						return nil
					}); err != nil {
						return err
					}
				}
				if before.Saved {
					ui.Success("Saved your settings")
				}
				return nil
			},
		},
		{
			label: pluginLabel, undone: pluginUndone,
			skip: func() bool { return c.claude() == nil || (!c.Plugin && !before.Plugin) },
			run:  func(ctx context.Context) error { plugin = applyPlugin(ctx, c, before); return nil },
		},
		{
			label: scheduleLabel, undone: scheduleUndone,
			skip: func() bool { return !c.Reviews && !before.Reviews },
			run:  func(ctx context.Context) error { started = applySchedule(ctx, g, c, before); return nil },
		},
		{
			label: reviewLabel, undone: reviewUndone, atomic: true,
			skip: func() bool { return !reviewDue(c, before, started) },
			run:  func(ctx context.Context) error { reviewing = applyReview(ctx, g, before, started); return nil },
		},
	}
	return steps, func(width int) string {
		g.track(setupCompleted(agents, c.Reviews))
		return clearStopped(w.Path) + setupEnding(before.Saved, plugin, reviewing, width)
	}
}

// scheduleOff and installSelf reach the operating system's scheduler and the
// installed copy of this executable; tests replace them.
var (
	scheduleOff = schedule.Off
	installSelf = schedule.InstallSelf
)

// refreshSetup brings what an earlier setup installed up to this build, for a
// person who reran the installer and kept their choices.
func refreshSetup(ctx context.Context, c setupChoices) {
	applyPlugin(ctx, c, c)
	if c.Reviews && ctx.Err() == nil {
		if _, err := installSelf(ctx); err != nil {
			ui.Warnf("Automatic reviews still use the earlier version of %s: %v", config.CommandName, err)
		}
	}
}

// pluginBundle, installPlugin, removePlugin and pluginEnabled reach the
// release folder and Claude Code; tests replace them.
var (
	pluginBundle  = claudeplugin.FindBundle
	installPlugin = func(ctx context.Context, binary, root, bundle string) (*collected.PluginInstallResult, error) {
		return claudeplugin.Claude{Binary: binary, ConfigDir: root}.Install(ctx, bundle)
	}
	removePlugin = func(ctx context.Context, binary, root string) error {
		return claudeplugin.Claude{Binary: binary, ConfigDir: root}.Remove(ctx)
	}
	pluginEnabled = func(ctx context.Context, binary, root string) bool {
		return claudeplugin.Claude{Binary: binary, ConfigDir: root}.Enabled(ctx)
	}
)

// applyPlugin adds or removes the Claude Code plugin to match the choice, in
// every folder it belongs in, and reports whether the plugin is in place
// afterward. One folder failing doesn't stop the others.
func applyPlugin(ctx context.Context, c, before setupChoices) bool {
	a := c.claude()
	if a == nil {
		return false
	}
	roots, profiles := pluginRoots(a), len(shownLocations(*a)) > 1
	if !c.Plugin {
		if !before.Plugin {
			return false
		}
		left := false
		for _, root := range roots {
			where, prefix := pluginAt(root, profiles)
			if err := removePlugin(ctx, a.Presence.Binary, root); err != nil {
				ui.Warn("The Dram plugin couldn't be removed from " + where + reasonFor(err))
				ui.Hint(5, "Remove it yourself with "+ui.Code(prefix+"claude plugin uninstall "+claudeplugin.ID))
				left = true
				continue
			}
			ui.Success("Removed the Dram plugin from " + where)
		}
		return left
	}
	bundle, err := pluginBundle()
	if err != nil {
		ui.Warn("The Dram plugin couldn't be added to Claude Code" + reasonFor(err))
		return false
	}
	added := true
	for _, root := range roots {
		where, prefix := pluginAt(root, profiles)
		r, err := installPlugin(ctx, a.Presence.Binary, root, bundle)
		if err != nil {
			ui.Warn("The Dram plugin couldn't be added to " + where + reasonFor(err))
			ui.Hint(5, "Add it yourself with "+ui.Code(prefix+"claude plugin marketplace add "+bundle)+" and then "+ui.Code(prefix+"claude plugin install "+claudeplugin.ID))
			added = false
			continue
		}
		// A plugin that was already there is only refreshed to this build's
		// copy, which is not news.
		if !before.Plugin {
			ui.Success("Added the Dram plugin to " + where)
		}
		if r.Disabled {
			ui.Warn("The Dram plugin is turned off in " + where)
			ui.Hint(5, "Turn it on with "+ui.Code(prefix+"claude plugin enable "+claudeplugin.ID))
			added = false
		}
	}
	return added
}

// pluginAt names the Claude Code at root and gives what a claude command
// needs in front of it to reach that folder. With several profiles the name
// carries the folder, and a folder other than Claude Code's default is
// reached by naming it.
func pluginAt(root string, profiles bool) (where, prefix string) {
	where = "Claude Code"
	if profiles {
		where += " (" + fsutil.Tilde(root) + ")"
	}
	if !claudeplugin.IsDefaultDir(root) {
		dir := fsutil.Tilde(root)
		if strings.ContainsAny(dir, " \t") {
			dir = strconv.Quote(root)
		}
		prefix = agent.ConfigEnv[config.Claude] + "=" + dir + " "
	}
	return where, prefix
}

// reasonFor is why a claude command failed, to follow a warning, when it is
// short enough to read as a reason. Claude Code can answer with far more than
// a line, and the command in the hint shows all of it.
func reasonFor(err error) string {
	reason := firstLineOf(err.Error())
	if reason == "" || ansi.StringWidth(reason) > contentWidth(setupWidth()) {
		return ""
	}
	return ": " + reason
}

// applySchedule turns automatic reviews on or off to match the choice, and
// reports whether doing so started a review.
func applySchedule(ctx context.Context, g *globals, c, before setupChoices) bool {
	w := g.stateDir()
	started := false
	switch {
	case c.Reviews && before.Reviews && c.Every == before.Every:
		// The timer runs the installed copy; refresh it so reviews use this
		// build.
		if _, err := installSelf(ctx); err != nil {
			ui.Warnf("Automatic reviews are on, but still use the earlier version of %s: %v", config.CommandName, err)
		}
	case c.Reviews:
		result, err := scheduleOn(ctx, w.Path, c.Every)
		switch {
		case err != nil && before.Reviews:
			ui.Warnf("Couldn’t change the automatic review interval: %v", err)
			ui.Hint(5, "Try again with "+ui.Code(config.CommandName+" schedule on --every "+c.Every.String()))
		case errors.Is(err, schedule.ErrNoSystemd):
			ui.Warn("Automatic reviews couldn't be turned on: " + err.Error())
			ui.Hint(5, "Dram reviews when you run "+ui.Code(config.CommandName+" run"))
		case err != nil:
			ui.Warnf("Automatic reviews couldn't be turned on: %v", err)
			ui.Hint(5, "Try again with "+ui.Code(config.CommandName+" schedule on"))
		default:
			// Save a new interval only once the scheduler has accepted it.
			if c.Every != before.Every {
				if err := config.UpdateSettings(w.Path, func(s *config.Settings) error {
					s.Schedule.Every = c.Every
					return nil
				}); err != nil {
					ui.Warnf("Couldn’t save the new review interval: %v", err)
				}
			}
			ui.Success("Dram will review new sessions " + everyPhrase(c.Every))
			if !result.ExecutableOnPath {
				dir := filepath.Dir(result.Executable)
				ui.Warn(fsutil.Tilde(dir) + " is not on your PATH")
				ui.Hint(5, "Add "+ui.Code(`export PATH="`+dir+`:$PATH"`)+" to your shell profile to run "+ui.Code(config.CommandName)+" by name")
			}
			// launchd starts a job as it loads it; the other schedulers wait
			// for the first interval.
			started = result.Platform == "darwin"
		}
	case before.Reviews:
		if _, err := scheduleOff(ctx, w.Path); err != nil {
			ui.Warnf("Automatic reviews couldn't be turned off: %v", err)
			ui.Hint(5, "Try again with "+ui.Code(config.CommandName+" schedule off"))
		} else {
			ui.Success("Turned off automatic reviews")
		}
	}
	return started
}

// reviewDue reports whether setup has a review to start or to announce. A
// rerun that only switched something off has nothing new to review.
func reviewDue(c, before setupChoices, started bool) bool {
	return started || !before.Saved || (c.Reviews && !before.Reviews) || !sameSelection(c.Plan, before.Plan)
}

// applyReview starts a review now, unless turning automatic reviews on already
// started one, and reports whether one is running.
func applyReview(ctx context.Context, g *globals, before setupChoices, started bool) bool {
	if !started {
		// The review runs the installed copy when there is one, so bring it up
		// to this build first. Without one the review runs this executable.
		_, _ = installSelf(ctx)
		if err := startReview(g.stateDir().Path); err != nil {
			ui.Warnf("A review couldn't be started: %v", err)
			ui.Hint(5, "Start one with "+ui.Code(config.CommandName+" run"))
			return false
		}
	}
	if before.Saved {
		ui.Success("Started a review")
	} else {
		ui.Success("Started your first review")
	}
	return true
}

// setupEnding is what setup says last. The terminal can't report a review that
// finishes after setup exits, so a first run points to Claude Code, where the
// plugin can.
func setupEnding(saved, plugin, reviewing bool, width int) string {
	// If the first review failed, leave the retry command as the last word.
	if !saved && !reviewing {
		return "\n"
	}
	if !plugin {
		when := "Run "
		if reviewing {
			when = "After the review, run "
		}
		return "\n" + wrapped(when+ui.Code(config.CommandName+" recommendations")+" for results.", 2, width) + "\n\n"
	}
	if saved {
		return "\n" + wrapped("Your spending and recommendations are in "+ui.Code("/dram")+" in Claude Code.", 2, width) + "\n\n"
	}
	w := contentWidth(width)
	return "\n" + inset(ui.Ruled(w, ui.RuledSection{Title: "What's next"}), 2) + "\n" +
		wrapped("Dram is reviewing your sessions now.", 2, width) + "\n\n" +
		inset(bulleted([]string{
			"Dram will let you know in Claude Code when your recommendations are ready.",
			"In the meantime, you can run " + ui.Code("/dram") + " there to see an overview of your usage.",
			"Prefer the CLI? You can use " + ui.Code(config.CommandName+" recommendations") + " once the review has finished.",
		}, ui.Spirit(ui.GlyphBullet), w), 2) + "\n\n"
}

// pluginRoots are the Claude Code folders the plugin goes into: each selected
// profile, or Claude Code's first folder when none is reviewed, since results
// from the other agents still show there. A Claude Code that has never been
// used has no folder yet, and the plugin goes into the one it will make: the
// one its environment names, or its default.
func pluginRoots(a *setupAgent) []string {
	selected := a.SelectedLocations()
	roots := make([]string, 0, len(selected))
	for _, l := range selected {
		roots = append(roots, l.Root)
	}
	if len(roots) > 0 {
		return roots
	}
	if len(a.Locations) > 0 {
		return []string{a.Locations[0].Root}
	}
	if dir := os.Getenv(agent.ConfigEnv[config.Claude]); dir != "" {
		return []string{dir}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return []string{filepath.Join(home, ".claude")}
	}
	return roots
}

// startReview starts one review that outlives setup, the same one automatic
// reviews run, so it is recorded and logged the same way. Tests replace it.
var startReview = func(state string) error {
	self, err := schedule.SelfInstallPath()
	if _, statErr := os.Stat(self); err != nil || statErr != nil {
		if self, err = os.Executable(); err != nil {
			return err
		}
	}
	dir := config.ServiceDir(state)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "review.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- inside the state directory
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := exec.Command(self, "run", "--scheduled", "--state-dir", state) // #nosec G204 -- this executable
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, io.Writer(log), io.Writer(log)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
