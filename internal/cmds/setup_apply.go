package cmds

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/claudeplugin"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/ui"
)

// applySteps are the steps that carry out confirmed choices, and what setup
// says after them: where the person goes next. A step that fails says what to
// run by hand and does not stop the steps after it; only failing to save does.
func applySteps(g *globals, c, before setupChoices, agents []agent.Presence) ([]setupStep, func(width int) string) {
	w := g.stateDir()
	plugin, restart, started, reviewing := false, false, false, false
	// scheduled is whether automatic reviews are on once the steps are done,
	// which is what setup reports, whatever was chosen.
	scheduled := before.Reviews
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
			run:  func(ctx context.Context) error { plugin, restart = applyPlugin(ctx, c, before); return nil },
		},
		{
			label: scheduleLabel, undone: scheduleUndone,
			skip: func() bool { return !c.Reviews && !before.Reviews },
			run: func(ctx context.Context) error {
				was := scheduleFileExists(w.Path)
				started, scheduled = applySchedule(ctx, g, c, before)
				g.scheduleChanged(was, analytics.DramScheduleChangedVia_Setup)
				return nil
			},
		},
		{
			label: reviewLabel, undone: reviewUndone, atomic: true,
			skip: func() bool { return !reviewDue(c, before, started) },
			run:  func(ctx context.Context) error { reviewing = applyReview(ctx, g, before, started); return nil },
		},
	}
	return steps, func(width int) string {
		g.setupDone(agents, scheduled)
		return clearStopped(w.Path) + setupEnding(before.Saved, plugin, reviewing, restart, width)
	}
}

// scheduleOff and installSelf reach the operating system's scheduler and the
// installed copy of this executable; tests replace them.
var (
	scheduleOff = schedule.Off
	installSelf = schedule.InstallSelf
)

// refreshSetup brings what an earlier setup installed up to this build, for a
// person who reran the installer and kept their choices. It reports whether
// Claude Code needs a restart to load what changed.
func refreshSetup(ctx context.Context, c setupChoices) (restart bool) {
	_, restart = applyPlugin(ctx, c, c)
	if c.Reviews && ctx.Err() == nil {
		if _, err := installSelf(ctx); err != nil {
			ui.Warnf("Automatic reviews still use the earlier version of %s: %v", config.CommandName, err)
		}
	}
	return restart
}

// pluginBundle, installPlugin, removePlugin, pluginEnabled and pluginUserCopy
// reach the release folder and Claude Code; tests replace them, and
// claudeplugin.Managed.
var (
	pluginUserCopy = func(ctx context.Context, binary, root string) (bool, error) {
		return claudeplugin.Claude{Binary: binary, ConfigDir: root}.UserCopy(ctx)
	}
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

// restartLine is what setup says when Claude Code has a plugin to load.
const restartLine = "If Claude Code is open, restart it to load the Dram plugin."

// applyPlugin adds or removes the Claude Code plugin to match the choice. It
// adds the plugin to every folder it belongs in and removes it from every
// folder that has it, selected or not. inPlace is whether the plugin is there
// afterward, and restart whether Claude Code has a new copy to load. One
// folder failing doesn't stop the others.
func applyPlugin(ctx context.Context, c, before setupChoices) (inPlace, restart bool) {
	a := c.claude()
	if a == nil {
		return false, false
	}
	profiles := len(shownLocations(*a)) > 1 || len(before.PluginIn) > 1
	if !c.Plugin {
		for _, root := range before.PluginIn {
			where, prefix := pluginAt(root, profiles)
			managed := claudeplugin.Managed(root)
			// A copy that can't be checked is removed, in case it is there.
			if has, err := pluginUserCopy(ctx, a.Presence.Binary, root); !managed || has || err != nil {
				if err := removePlugin(ctx, a.Presence.Binary, root); err != nil {
					ui.Warn("The Dram plugin couldn't be removed from " + where + reasonFor(err))
					ui.Hint(5, "Remove it yourself with "+ui.Code(prefix+"claude plugin uninstall "+claudeplugin.ID+" --scope user"))
					inPlace = true
				} else {
					ui.Success("Removed the Dram plugin from " + where)
				}
			}
			if managed {
				ui.Warn("Your organization's Dram plugin stays in " + where)
				inPlace = true
			}
		}
		return inPlace, false
	}
	bundle, bundleErr := pluginBundle()
	inPlace = true
	for _, root := range pluginRoots(a) {
		where, prefix := pluginAt(root, profiles)
		// A user-scope copy beside the organization's could run another dram.
		if claudeplugin.Managed(root) {
			ui.Success("Managed by your organization: the Dram plugin in " + where)
			switch has, err := pluginUserCopy(ctx, a.Presence.Binary, root); {
			case err != nil:
				ui.Warn("Setup couldn't check for your own copy of the Dram plugin in " + where + reasonFor(err))
			case has:
				ui.Warn("Your own copy of the Dram plugin is also in " + where)
				ui.Hint(5, "Remove it with "+ui.Code(prefix+"claude plugin uninstall "+claudeplugin.ID+" --scope user")+" and then "+ui.Code(prefix+"claude plugin marketplace remove dram --scope user"))
			}
			continue
		}
		if bundleErr != nil {
			// A plugin added by hand stays as it is: this dram has no copy to
			// refresh it from.
			if len(before.PluginIn) > 0 {
				continue
			}
			ui.Warn("The Dram plugin couldn't be added to " + where + reasonFor(bundleErr))
			inPlace = false
			continue
		}
		r, err := installPlugin(ctx, a.Presence.Binary, root, bundle)
		if err != nil {
			ui.Warn("The Dram plugin couldn't be added to " + where + reasonFor(err))
			ui.Hint(5, "Add it yourself with "+ui.Code(prefix+"claude plugin marketplace add "+shellWord(bundle))+" and then "+ui.Code(prefix+"claude plugin install "+claudeplugin.ID))
			inPlace = false
			continue
		}
		// A plugin that was already there and is unchanged is not news.
		switch {
		case !slices.Contains(before.PluginIn, root):
			ui.Success("Added the Dram plugin to " + where)
			restart = true
		case r.Action == collected.PluginUpdated:
			ui.Success("Updated the Dram plugin in " + where)
			restart = true
		}
		if r.Disabled {
			ui.Warn("The Dram plugin is turned off in " + where)
			ui.Hint(5, "Turn it on with "+ui.Code(prefix+"claude plugin enable "+claudeplugin.ID))
			inPlace = false
		}
	}
	return inPlace, restart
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
	if claudeplugin.IsDefaultDir(root) {
		return where, ""
	}
	name := agent.ConfigEnv[config.Claude]
	if runtime.GOOS == "windows" {
		return where, "$env:" + name + "=" + shellWord(root) + "; "
	}
	// A shell expands a leading ~ in an assignment, and not inside quotes.
	dir := fsutil.Tilde(root)
	if shellWord(dir) != dir {
		dir = shellWord(root)
	}
	return where, name + "=" + dir + " "
}

// shellWord is s written so a shell reads it as one word when a person
// pastes it: as it is when every character is safe, else in single quotes,
// which neither a POSIX shell nor PowerShell expands anything inside.
func shellWord(s string) string {
	safe := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(`/\._-~+:@%`, r)
	}
	if s != "" && !strings.ContainsFunc(s, func(r rune) bool { return !safe(r) }) {
		return s
	}
	if runtime.GOOS == "windows" {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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

// applySchedule turns automatic reviews on or off to match the choice. It
// reports whether doing so started a review, and whether automatic reviews
// are on afterward.
func applySchedule(ctx context.Context, g *globals, c, before setupChoices) (started, on bool) {
	w := g.stateDir()
	on = before.Reviews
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
			// A scheduler that refuses the new job can drop the old one too.
			if on = scheduleInstalled(ctx, w); !on {
				ui.Warn("Automatic reviews are now off")
			}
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
			started, on = result.Platform == "darwin", true
		}
	case before.Reviews:
		if _, err := scheduleOff(ctx, w.Path); err != nil {
			ui.Warnf("Automatic reviews couldn't be turned off: %v", err)
			ui.Hint(5, "Try again with "+ui.Code(config.CommandName+" schedule off"))
		} else {
			ui.Success("Turned off automatic reviews")
			on = false
		}
	}
	return started, on
}

// reviewDue reports whether setup has a review to start or to announce. A
// first run always has one. A rerun has one only with automatic reviews on,
// when they were just turned on or a folder was added: a review spends the
// person's budget, so switching something off never starts one.
func reviewDue(c, before setupChoices, started bool) bool {
	if started || !before.Saved {
		return true
	}
	return c.Reviews && (!before.Reviews || addsFolder(c.Plan, before.Plan))
}

// addsFolder reports whether plan reviews a folder that before doesn't.
func addsFolder(plan, before setupPlan) bool {
	had := before.Selected()
	return slices.ContainsFunc(plan.Selected(), func(l sessions.LocationActivity) bool {
		return !slices.ContainsFunc(had, func(h sessions.LocationActivity) bool { return h.Source == l.Source && h.Root == l.Root })
	})
}

// selfInstalled reports whether the copy of dram that automatic reviews run
// exists; tests replace it.
var selfInstalled = func() bool {
	self, err := schedule.SelfInstallPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(self)
	return err == nil
}

// applyReview starts a review now, unless turning automatic reviews on already
// started one, and reports whether one is running.
func applyReview(ctx context.Context, g *globals, before setupChoices, started bool) bool {
	if !started {
		// The review runs the installed copy when there is one, so bring it up
		// to this build first. Without one the review runs this executable,
		// and setup doesn't make a copy that nothing would keep current.
		if selfInstalled() {
			if _, err := installSelf(ctx); err != nil {
				ui.Warnf("The review uses the earlier version of %s: %v", config.CommandName, err)
			}
		}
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
func setupEnding(saved, plugin, reviewing, restart bool, width int) string {
	// If the first review failed, leave the retry command as the last word.
	if !saved && !reviewing {
		return "\n"
	}
	if !plugin {
		results := ui.Code(config.CommandName + " recommendations")
		if !reviewing {
			return "\n" + wrapped("Run "+results+" for results.", 2, width) + "\n\n"
		}
		return "\n" + wrapped("Dram is reviewing your sessions in the background. This takes a few minutes; "+results+" shows the results when it's done.", 2, width) + "\n\n"
	}
	if saved {
		ending := "\n" + wrapped("Your spending and recommendations are in "+ui.Code("/dram")+" in Claude Code.", 2, width) + "\n"
		if restart {
			ending += wrapped(restartLine, 2, width) + "\n"
		}
		return ending + "\n"
	}
	w := contentWidth(width)
	bullets := []string{
		"Dram will let you know in Claude Code when your recommendations are ready.",
		"In the meantime, you can run " + ui.Code("/dram") + " there to see an overview of your usage.",
		"Prefer the CLI? You can use " + ui.Code(config.CommandName+" recommendations") + " once the review has finished.",
	}
	if restart {
		bullets = slices.Insert(bullets, 0, restartLine)
	}
	return "\n" + inset(ui.Ruled(w, ui.RuledSection{Title: "What's next"}), 2) + "\n" +
		wrapped("Dram is reviewing your sessions now.", 2, width) + "\n\n" +
		inset(bulleted(bullets, ui.Spirit(ui.GlyphBullet), w), 2) + "\n\n"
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

// pluginFolders are the Claude Code folders setup looks in for the plugin:
// the ones it goes into and every other one found, since a folder the person
// stopped reviewing can still have it.
func pluginFolders(a *setupAgent) []string {
	roots := pluginRoots(a)
	for _, l := range a.Locations {
		if !slices.Contains(roots, l.Root) {
			roots = append(roots, l.Root)
		}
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
