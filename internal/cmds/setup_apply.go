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
func applySteps(g *globals, c, before setupChoices, agents []agent.Presence) ([]setupStep, func() string) {
	w := g.stateDir()
	plugin, started, reviewing := false, false, false
	hadPlugin, hadReviews := before.Saved && before.Plugin, before.Saved && before.Reviews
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
	case c.Reviews && hadReviews && c.Every == before.Every:
		scheduleLabel, scheduleUndone = "Updating automatic reviews", "Automatic reviews not updated"
	case c.Reviews && hadReviews:
		scheduleLabel, scheduleUndone = "Changing how often Dram reviews", "Review interval not changed"
	case !c.Reviews:
		scheduleLabel, scheduleUndone = "Turning off automatic reviews", "Automatic reviews not turned off"
	}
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
						s.Telemetry = map[bool]string{true: "on", false: "off"}[c.Telemetry]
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
			skip: func() bool { return c.claude() == nil || (!c.Plugin && !hadPlugin) },
			run:  func(ctx context.Context) error { plugin = applyPlugin(ctx, c, before); return nil },
		},
		{
			label: scheduleLabel, undone: scheduleUndone,
			skip: func() bool { return !c.Reviews && !hadReviews },
			run:  func(ctx context.Context) error { started = applySchedule(ctx, g, c, before); return nil },
		},
		{
			label:  map[bool]string{true: "Starting a review", false: "Starting your first review"}[before.Saved],
			undone: map[bool]string{true: "Review not started", false: "First review not started"}[before.Saved],
			atomic: true,
			skip:   func() bool { return !reviewDue(c, before, started) },
			run:    func(context.Context) error { reviewing = applyReview(g, before, started); return nil },
		},
	}
	return steps, func() string {
		g.track(setupCompleted(agents, c.Reviews))
		return clearedStopped(w.Path) + setupEnding(before.Saved, plugin, reviewing)
	}
}

// clearedStopped deletes the record of a stopped setup now that one has
// finished, and returns a warning line to print if it couldn't.
func clearedStopped(state string) string {
	if err := clearStopped(state); err != nil {
		return "\n  " + ui.MarkWarn() + "  The record of the stopped setup couldn't be deleted: " + err.Error() + "\n"
	}
	return ""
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

// applyPlugin adds or removes the Claude Code plugin to match the choice, and
// reports whether the plugin is in place afterward.
func applyPlugin(ctx context.Context, c, before setupChoices) bool {
	a := c.claude()
	if a == nil {
		return false
	}
	roots := pluginRoots(a)
	if !c.Plugin {
		if !before.Saved || !before.Plugin {
			return false
		}
		for _, root := range roots {
			if err := removePlugin(ctx, a.Presence.Binary, root); err != nil {
				ui.Warnf("The Dram plugin couldn't be removed from Claude Code: %s", firstLineOf(err.Error()))
				ui.Hint(5, "Remove it yourself with "+ui.Code("claude plugin uninstall "+claudeplugin.ID))
				return true
			}
		}
		ui.Success("Removed the Dram plugin from Claude Code")
		return false
	}
	bundle, err := pluginBundle()
	var off []string
	if err == nil {
		for _, root := range roots {
			var r *collected.PluginInstallResult
			if r, err = installPlugin(ctx, a.Presence.Binary, root, bundle); err != nil {
				break
			}
			if r.Disabled {
				off = append(off, root)
			}
		}
	}
	if err != nil {
		ui.Warnf("The Dram plugin couldn't be added to Claude Code: %s", firstLineOf(err.Error()))
		if bundle != "" {
			ui.Hint(5, "Add it yourself with "+ui.Code("claude plugin marketplace add "+bundle)+" and then "+ui.Code("claude plugin install "+claudeplugin.ID))
		}
		return false
	}
	// A plugin that was already there is only refreshed to this build's copy,
	// which is not news.
	if !before.Saved || !before.Plugin {
		ui.Success("Added the Dram plugin to Claude Code")
	}
	for _, root := range off {
		where, command := pluginOff(root, len(shownLocations(*a)) > 1)
		ui.Warn("The Dram plugin is turned off in " + where)
		ui.Hint(5, "Turn it on with "+ui.Code(command))
	}
	return len(off) == 0
}

// pluginOff names the Claude Code whose plugin is turned off and the command
// that turns it on. With several profiles it names the folder, and the
// command reaches a folder other than Claude Code's default by naming it.
func pluginOff(root string, profiles bool) (where, command string) {
	where, command = "Claude Code", "claude plugin enable "+claudeplugin.ID
	if profiles {
		where += " (" + fsutil.Tilde(root) + ")"
	}
	if !claudeplugin.IsDefaultDir(root) {
		dir := fsutil.Tilde(root)
		if strings.ContainsAny(dir, " \t") {
			dir = strconv.Quote(root)
		}
		command = agent.ConfigEnv[config.Claude] + "=" + dir + " " + command
	}
	return where, command
}

// applySchedule turns automatic reviews on or off to match the choice, and
// reports whether doing so started a review.
func applySchedule(ctx context.Context, g *globals, c, before setupChoices) bool {
	w := g.stateDir()
	started := false
	switch {
	case c.Reviews && before.Saved && before.Reviews && c.Every == before.Every:
		// The timer runs the installed copy; refresh it so reviews use this
		// build.
		if _, err := installSelf(ctx); err != nil {
			ui.Warnf("Automatic reviews are on, but still use the earlier version of %s: %v", config.CommandName, err)
		}
	case c.Reviews:
		result, err := scheduleOn(ctx, w.Path, c.Every)
		switch {
		case err != nil && before.Saved && before.Reviews:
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
	case before.Saved && before.Reviews:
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
func applyReview(g *globals, before setupChoices, started bool) bool {
	if !started {
		if err := startReview(g.stateDir().Path); err != nil {
			ui.Warnf("A review couldn't be started: %v", err)
			ui.Hint(5, "Start one with "+ui.Code(config.CommandName+" run"))
			return false
		}
	}
	ui.Success(map[bool]string{true: "Started a review", false: "Started your first review"}[before.Saved])
	return true
}

// setupEnding is what setup says last. The terminal can't report a review that
// finishes after setup exits, so a first run points to Claude Code, where the
// plugin can.
func setupEnding(saved, plugin, reviewing bool) string {
	// If the first review failed, leave the retry command as the last word.
	if !saved && !reviewing {
		return "\n"
	}
	if !plugin {
		when := "Run "
		if reviewing {
			when = "After the review, run "
		}
		return "\n" + wrapped(when+ui.Code(config.CommandName+" recommendations")+" for results.", 2) + "\n\n"
	}
	if saved {
		return "\n" + wrapped("Your spending and recommendations are in "+ui.Code("/dram")+" in Claude Code.", 2) + "\n\n"
	}
	w := contentWidth(setupWidth())
	return "\n" + inset(ui.Ruled(w, ui.RuledSection{Title: "What's next"}), 2) + "\n" +
		wrapped("Dram is reviewing your sessions now.", 2) + "\n\n" +
		inset(bulleted([]string{
			"Dram will let you know in Claude Code when your recommendations are ready.",
			"In the meantime, you can run " + ui.Code("/dram") + " there to see an overview of your usage.",
			"Prefer the CLI? You can use " + ui.Code(config.CommandName+" recommendations") + " once the review has finished.",
		}, ui.Spirit(ui.GlyphBullet), w), 2) + "\n\n"
}

// pluginRoots are the Claude Code folders the plugin goes into: each selected
// profile, or Claude Code's first folder when none is reviewed, since results
// from the other agents still show there. A Claude Code that has never been
// used has no folder yet, and the plugin goes into the one it will make.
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
