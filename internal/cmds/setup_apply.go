package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/ui"
)

// pluginID is the plugin as Claude Code names it: the plugin, then the
// marketplace that lists it.
const pluginID = "dram@dram"

// applySteps are the steps that carry out confirmed choices, and what setup
// says after them: where the person goes next. A step that fails says what to
// run by hand and does not stop the steps after it; only failing to save does.
func applySteps(ctx context.Context, g *globals, c, before setupChoices, agents []agent.Presence) ([]setupStep, func() string) {
	w := g.stateDir()
	plugin, started, reviewing := false, false, false
	hadPlugin, hadReviews := before.Saved && before.Plugin, before.Saved && before.Reviews
	pluginLabel := "Adding the Dram plugin to Claude Code"
	if !c.Plugin {
		pluginLabel = "Removing the Dram plugin from Claude Code"
	}
	scheduleLabel := "Turning on automatic reviews"
	switch {
	case c.Reviews && before.Saved && before.Reviews && c.Every == before.Every:
		scheduleLabel = "Updating automatic reviews"
	case c.Reviews && before.Saved && before.Reviews:
		scheduleLabel = "Changing how often Dram reviews"
	case !c.Reviews:
		scheduleLabel = "Turning off automatic reviews"
	}
	steps := []setupStep{
		{label: "Saving your settings", run: func() error {
			if _, err := saveSetup(w, c.Plan); err != nil {
				return err
			}
			if err := config.UpdateSettings(w.Path, func(s *config.Settings) error {
				s.Telemetry = map[bool]string{true: "on", false: "off"}[c.Telemetry]
				return nil
			}); err != nil {
				return err
			}
			if c.Saved {
				ui.Success("Saved your settings")
			}
			return nil
		}},
		{
			label: pluginLabel,
			skip:  func() bool { return c.claude() == nil || (!c.Plugin && !hadPlugin) },
			run:   func() error { plugin = applyPlugin(ctx, c, before); return nil },
		},
		{
			label: scheduleLabel,
			skip:  func() bool { return !c.Reviews && !hadReviews },
			run:   func() error { started = applySchedule(ctx, g, c, before); return nil },
		},
		{
			label: map[bool]string{true: "Starting a review", false: "Starting your first review"}[before.Saved],
			skip:  func() bool { return !reviewDue(c, before, started) },
			run:   func() error { reviewing = applyReview(g, before, started); return nil },
		},
	}
	return steps, func() string {
		g.track(setupCompleted(agents, c.Reviews))
		return setupEnding(c.Saved, plugin, reviewing)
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
	if c.Reviews {
		if _, err := installSelf(ctx); err != nil {
			ui.Warnf("Automatic reviews still use the earlier version of %s: %v", config.CommandName, err)
		}
	}
}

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
				ui.Warnf("The Dram plugin couldn't be removed from Claude Code: %v", err)
				ui.Hint(5, "Remove it yourself with "+ui.Code("claude plugin uninstall "+pluginID))
				return true
			}
		}
		ui.Success("Removed the Dram plugin from Claude Code")
		return false
	}
	source, err := pluginSource()
	if err == nil {
		for _, root := range roots {
			if err = addPlugin(ctx, a.Presence.Binary, root, source); err != nil {
				break
			}
		}
	}
	if err != nil {
		ui.Warnf("The Dram plugin couldn't be added to Claude Code: %v", err)
		if source != "" {
			ui.Hint(5, "Add it yourself with "+ui.Code("claude plugin marketplace add "+source)+" and then "+ui.Code("claude plugin install "+pluginID))
		}
		return false
	}
	// A plugin that was already there is only refreshed to this build's copy,
	// which is not news.
	if !before.Saved || !before.Plugin {
		ui.Success("Added the Dram plugin to Claude Code")
	}
	return true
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
// from the other agents still show there.
func pluginRoots(a *setupAgent) []string {
	roots := []string{}
	for _, l := range a.SelectedLocations() {
		roots = append(roots, l.Root)
	}
	if len(roots) == 0 && len(a.Locations) > 0 {
		roots = append(roots, a.Locations[0].Root)
	}
	return roots
}

// pluginSource finds the folder Claude Code installs the plugin from, as a
// marketplace: beside this executable in a release bundle or a source
// checkout, or where the install script puts the bundle.
var pluginSource = func() (string, error) {
	candidates := []string{}
	if self, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(self); err == nil {
			self = resolved
		}
		dir := filepath.Dir(self)
		candidates = append(candidates, filepath.Dir(filepath.Dir(dir)), filepath.Dir(dir))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "share", config.CommandName))
	}
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, ".claude-plugin", "marketplace.json")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "plugin", ".claude-plugin", "plugin.json")); err == nil {
				return dir, nil
			}
		}
	}
	return "", errors.New("the plugin's files weren't found beside " + config.CommandName + " or in ~/.local/share/" + config.CommandName)
}

// claudePlugin runs one `claude plugin` command for the Claude Code folder at
// root. Claude Code reads CLAUDE_CONFIG_DIR to find a folder other than its
// default, so the default is addressed by leaving the variable out.
var claudePlugin = func(ctx context.Context, binary, root string, args ...string) (string, error) {
	program, prefix, err := agent.Executable(binary)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, append(append(prefix, "plugin"), args...)...) // #nosec G204 -- the agent executable setup found
	env := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, agent.ConfigEnv[config.Claude]+"=") {
			env = append(env, kv)
		}
	}
	if home, err := os.UserHomeDir(); err != nil || filepath.Clean(root) != filepath.Join(home, ".claude") {
		env = append(env, agent.ConfigEnv[config.Claude]+"="+root)
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("claude plugin %s: %w: %s", strings.Join(args, " "), err, firstLineOf(lastLineOf(string(out))))
	}
	return string(out), nil
}

func lastLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// pluginInstalled reports whether the plugin is installed and enabled in the
// Claude Code folder at root.
func pluginInstalled(ctx context.Context, binary, root string) bool {
	out, err := claudePlugin(ctx, binary, root, "list", "--json")
	if err != nil {
		return false
	}
	var plugins []struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	// Claude Code may print a notice before the list.
	if i := strings.IndexByte(out, '['); i < 0 || json.Unmarshal([]byte(out[i:]), &plugins) != nil {
		return false
	}
	for _, p := range plugins {
		if p.ID == pluginID && p.Enabled {
			return true
		}
	}
	return false
}

// addPlugin installs the plugin from source into the Claude Code folder at
// root, replacing an earlier copy. Claude Code reports some failures only in
// its output, so the install counts once the plugin is listed.
func addPlugin(ctx context.Context, binary, root, source string) error {
	if _, err := claudePlugin(ctx, binary, root, "marketplace", "add", source); err != nil {
		return err
	}
	// A marketplace added from an earlier bundle keeps pointing at the old
	// copy until it is updated; a first install has nothing to update.
	_, _ = claudePlugin(ctx, binary, root, "marketplace", "update", strings.SplitN(pluginID, "@", 2)[1])
	if pluginInstalled(ctx, binary, root) {
		_, _ = claudePlugin(ctx, binary, root, "uninstall", pluginID)
	}
	if _, err := claudePlugin(ctx, binary, root, "install", pluginID); err != nil {
		return err
	}
	if !pluginInstalled(ctx, binary, root) {
		return errors.New("it wasn't listed after installing")
	}
	return nil
}

func removePlugin(ctx context.Context, binary, root string) error {
	if !pluginInstalled(ctx, binary, root) {
		return nil
	}
	_, err := claudePlugin(ctx, binary, root, "uninstall", pluginID)
	return err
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
