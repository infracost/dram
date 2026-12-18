package cmds

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
	"github.com/infracost/dram/version"
	"github.com/spf13/cobra"
)

// setupChoices is everything a person confirms on setup's one screen. Each
// has a default, so Enter alone is a complete answer.
type setupChoices struct {
	Plan setupPlan
	// Logins labels each history folder with the email signed in there now.
	Logins map[string]string
	// Plugin adds Dram to Claude Code, the one agent that shows results.
	Plugin bool
	// PluginIn are the Claude Code folders that have the plugin now.
	PluginIn []string
	// NoBundle is true when this dram came without the plugin's files, as
	// from go install, so setup has no plugin to add.
	NoBundle bool
	// Reviews turns on automatic reviews, Every apart.
	Reviews   bool
	Every     time.Duration
	Telemetry bool
	// TelemetryEnv names the environment variable that turns telemetry off
	// whatever is chosen here.
	TelemetryEnv string
	// Saved is true when setup has run before, so the screen shows current
	// choices instead of a plan.
	Saved bool
	// ReviewDue is true on a rerun whose changes start a review, so the
	// screen lists it. The program keeps it current.
	ReviewDue bool
}

// offersPlugin reports whether setup has a plugin to add or to remove.
func (c setupChoices) offersPlugin() bool {
	return c.claude() != nil && (!c.NoBundle || len(c.PluginIn) > 0)
}

// claude is Claude Code's entry in the plan, or nil when it can't run.
func (c setupChoices) claude() *setupAgent {
	for i := range c.Plan.Agents {
		if a := &c.Plan.Agents[i]; a.Presence.Agent == config.Claude && a.Usable() {
			return a
		}
	}
	return nil
}

// same reports whether two sets of choices would apply identically.
func (c setupChoices) same(o setupChoices) bool {
	return c.Plugin == o.Plugin && c.Reviews == o.Reviews && c.Every == o.Every && c.Telemetry == o.Telemetry && sameSelection(c.Plan, o.Plan)
}

// sameSelection reports whether two plans review the same history folders.
func sameSelection(a, b setupPlan) bool {
	roots := func(p setupPlan) []string {
		selected := p.Selected()
		out := make([]string, 0, len(selected))
		for _, l := range selected {
			out = append(out, l.Source+"\x00"+l.Root)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(roots(a), roots(b))
}

// editChoices, when set, changes the choices in place of the settings view;
// tests set it.
var editChoices func(*setupChoices) error

// runSetup is interactive setup: find the agents, show what Dram will do, wait
// for Enter, then do it.
func runSetup(cmd *cobra.Command, g *globals, a *setupAttempt) error {
	ctx := cmd.Context()
	out := cmd.ErrOrStderr()
	_, savedErr := os.Stat(filepath.Join(g.state, config.SettingsFile))
	saved := savedErr == nil
	// A first setup stopped partway has saved its settings, and is still a
	// first run to the person finishing it.
	stopped := loadStopped(g.stateDir().Path)
	if stopped != nil && stopped.FirstRun {
		saved = false
	}
	title, description := "", ""
	if !saved {
		title = "Get more done on the same budget."
		description = "Dram finds shortcuts for work you repeat and builds your mastery and efficiency."
	}
	width := setupWidth()
	_, _ = fmt.Fprintln(out, "\n"+setupHeader(ui.Mark(releaseVersion(), width), title, description, width))

	before, choices, agents, err := findChoices(ctx, g, saved)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errSetupCancelled
	}
	a.detected(agents)
	if len(choices.Plan.Selected()) == 0 {
		reason := analytics.DramSetupFailedReason_NoHistory
		if len(choices.Plan.Blocked()) > 0 {
			reason = analytics.DramSetupFailedReason_AgentsBlocked
		}
		return setupFailure(reason, nothingToReview(out, choices.Plan))
	}
	if !saved {
		choices.Plugin, choices.Reviews = choices.offersPlugin(), true
	}
	if stopped != nil {
		choices = stopped.resume(choices)
	}

	a.step = analytics.DramSetupFailedStep_Confirm
	program := newSetupProgram(ctx, g, choices, before, agents)
	if err := runProgram(program); err != nil {
		return err
	}
	_, _ = fmt.Fprint(out, program.said)
	return setupProgramResult(g, a, program, saved)
}

// setupProgramResult is the program's error, marked with why setup stopped.
// A first setup left on its summary is sent as cancelled, though it returns
// no error.
func setupProgramResult(g *globals, a *setupAttempt, p *setupProgram, saved bool) error {
	if p.framed {
		a.step = analytics.DramSetupFailedStep_Apply
	}
	switch {
	case p.completed:
		a.completed = true
	case p.stopped:
		return setupFailure(analytics.DramSetupFailedReason_Cancelled, p.err)
	case p.err == nil && !saved:
		g.track(telemetry.Of(analytics.TrackDramSetupFailed, setupFailed(errSetupCancelled, a)))
	}
	return p.err
}

// releaseVersion is a release's version, or "" for a build from source,
// whose version is nothing a new person needs to see.
func releaseVersion() string {
	if v := telemetry.VersionOf(version.Version); v != telemetry.VersionDev {
		return string(v)
	}
	return ""
}

// findChoices looks for agents and sessions and returns what is in place now
// and what setup proposes. saved says whether this is a rerun, which decides
// the wording and what is read back from the settings. On a rerun the two
// differ by the folders found since the last setup: the proposal ticks them,
// and what is in place doesn't have them, so confirming saves them. The
// plugin and the schedule are looked for on a first run too, since either can
// be installed by hand before setup.
func findChoices(ctx context.Context, g *globals, saved bool) (before, proposed setupChoices, agents []agent.Presence, err error) {
	state := g.state
	settings, carried, err := setupSettings(state)
	if err != nil {
		return setupChoices{}, setupChoices{}, nil, err
	}
	c := setupChoices{Saved: saved, Logins: map[string]string{}, Every: settings.Schedule.Every}
	_, bundleErr := pluginBundle()
	c.NoBundle = bundleErr != nil
	err = ui.RunWithSpinnerErr(ctx, "Finding your coding agents…", func(ctx context.Context) error {
		agents = agent.Detect(ctx, setupBinaries(settings, saved))
		c.Plan = planSetup(agents, savedAndFoundLocations(settings), savedSelection(settings, saved), savedOffered(settings))
		if carried {
			c.Plan.askAgain(settings.Sources)
		}
		for _, a := range c.Plan.Agents {
			shown := shownLocations(a)
			if len(shown) < 2 {
				continue
			}
			for _, l := range shown {
				c.Logins[l.Root] = agent.Login(l.Source, l.Root)
			}
		}
		c.Reviews = scheduleInstalled(ctx, g.stateDir())
		if a := c.claude(); a != nil {
			for _, root := range pluginFolders(a) {
				if pluginEnabled(ctx, a.Presence.Binary, root) {
					c.PluginIn = append(c.PluginIn, root)
				}
			}
			c.Plugin = len(c.PluginIn) > 0
		}
		return nil
	})
	if err != nil {
		return c, c, nil, err
	}
	status := telemetry.Resolve(settings.Telemetry, os.Getenv)
	// With no answer saved, nothing is sent. A first run proposes on, which
	// Enter then saves; a rerun shows what is true, which is off.
	c.Telemetry = status.Mode == telemetry.On || (!saved && status.Mode == telemetry.Unanswered)
	if status.Mode == telemetry.Off && status.Reason != "telemetry" {
		c.TelemetryEnv = status.Reason
	}
	before = c
	if saved {
		before.Plan = savedOnly(c.Plan, savedSelection(settings, saved))
	}
	return before, c, agents, nil
}

// savedOnly is p with only the saved folders ticked: what the last setup
// left in place, without the folders found since.
func savedOnly(p setupPlan, saved map[string][]string) setupPlan {
	out := clonePlan(p)
	for i := range out.Agents {
		a := &out.Agents[i]
		selected := map[string]bool{}
		if a.Usable() {
			for _, l := range a.Locations {
				if slices.Contains(saved[a.Presence.Agent], l.Root) {
					selected[l.Root] = true
				}
			}
		}
		a.Selected = selected
	}
	return out
}

func clonePlan(p setupPlan) setupPlan {
	out := setupPlan{Agents: slices.Clone(p.Agents)}
	for i, a := range out.Agents {
		selected := map[string]bool{}
		for root, on := range a.Selected {
			selected[root] = on
		}
		out.Agents[i].Selected = selected
	}
	return out
}

// nothingToReview explains a machine setup can do nothing with, and what to
// do about it.
func nothingToReview(out io.Writer, plan setupPlan) error {
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format+"\n", args...) }
	line("")
	var blocked []setupAgent
	for _, a := range plan.Agents {
		if !a.Usable() && len(shownLocations(a)) > 0 {
			blocked = append(blocked, a)
		}
	}
	if len(blocked) > 0 {
		for _, a := range blocked {
			line("  Dram found recent %s sessions, but can't use %s to", render.AgentName(a.Presence.Agent), render.AgentName(a.Presence.Agent))
			line("  review them.")
			line("")
			line("  %s", unusableFix(a.Presence))
		}
	} else {
		line("  Dram found no Claude Code, Codex, or Copilot sessions from the last")
		line("  30 days on this machine.")
		line("")
		line("  Run %s after your next session.", ui.Code(config.CommandName+" setup"))
	}
	line("")
	return ErrReported
}

// unusableNote is the few words beside an agent whose sessions can't be
// reviewed.
func unusableNote(p agent.Presence) string {
	switch {
	case !p.Installed:
		return "the " + p.Agent + " command wasn't found"
	case p.Missing != "":
		return "needs an update"
	}
	return "couldn't be checked"
}

// unusableFix is the sentence that says how to get an agent's sessions
// reviewed.
func unusableFix(p agent.Presence) string {
	name, again := render.AgentName(p.Agent), ", then run "+ui.Code(config.CommandName+" setup")+" again."
	switch {
	case !p.Installed:
		return "To include " + name + ", install it so the " + ui.Code(p.Agent) + " command works" + again
	case p.Missing != "":
		return "To include " + name + ", update it with " + ui.Code(updateCommands[p.Agent]) + again
	case p.Error != "":
		return name + " couldn't be checked: " + firstLineOf(p.Error) + ". Check that " + ui.Code(p.Agent+" --help") + " runs" + again
	}
	return "To include " + name + ", check that " + ui.Code(p.Agent+" --help") + " runs" + again
}

// setupScreen keeps copy and keyboard actions together. The renderer
// handles sizing and alignment, including long profile labels.
func setupScreen(c setupChoices, width int) string {
	return summaryLayout(c, width).render()
}

func summaryLayout(c setupChoices, width int) setupLayout {
	action := "Set up Dram"
	if c.Saved {
		action = "Save settings"
	}
	return setupLayout{
		width:   width,
		heading: "Sessions to review",
		period:  "Last 30 days",
		rows:    agentRows(c, false),
		title:   "Dram will",
		actions: willDo(c),
		off:     turnedOff(c),
		notes:   standingNotes(c),
		fixes:   agentFixes(c),
		confirm: action,
	}
}

// shownLocations are an agent's history folders worth a row: those with
// recent sessions, and any the person chose.
func shownLocations(a setupAgent) []sessions.LocationActivity {
	shown := []sessions.LocationActivity{}
	for _, l := range a.Locations {
		if l.Active() || a.Selected[l.Root] {
			shown = append(shown, l)
		}
	}
	return shown
}

// Use file counts from discovery. Session contents are read after confirmation.
// folded gives an agent with several profiles one row in place of one for
// each, for a window too short to show them all; the settings still list them.
func agentRows(c setupChoices, folded bool) []setupRow {
	var rows []setupRow
	for _, a := range c.Plan.Agents {
		shown := shownLocations(a)
		if folded && len(shown) > 1 {
			rows = append(rows, foldedRow(a, shown))
			continue
		}
		for _, l := range shown {
			row := setupRow{name: render.AgentName(a.Presence.Agent), count: text.Plural(l.Recent, "session")}
			if !a.Usable() {
				row.note = unusableNote(a.Presence)
			} else if !a.Selected[l.Root] {
				row.note = row.count + " excluded"
			}
			if len(shown) > 1 {
				row.login = c.Logins[l.Root]
				row.folder = fsutil.Tilde(l.Root)
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// foldedRow is one row for all of an agent's profiles: how many are
// reviewed, and their sessions together.
func foldedRow(a setupAgent, shown []sessions.LocationActivity) setupRow {
	selected, recent, all := 0, 0, 0
	for _, l := range shown {
		all += l.Recent
		if a.Selected[l.Root] {
			selected++
			recent += l.Recent
		}
	}
	profiles := text.Plural(len(shown), "profile")
	if selected > 0 && selected < len(shown) {
		profiles = fmt.Sprintf("%d of %s", selected, profiles)
	}
	row := setupRow{name: render.AgentName(a.Presence.Agent) + " (" + profiles + ")", count: text.Plural(recent, "session")}
	switch {
	case !a.Usable():
		row.note = unusableNote(a.Presence)
	case selected == 0:
		row.note = text.Plural(all, "session") + " excluded"
	}
	return row
}

// everyPhrase is an interval as a person says it: "every 6 hours".
func everyPhrase(d time.Duration) string {
	unit := func(n int64, noun string) string {
		if n == 1 {
			return "every " + noun
		}
		return fmt.Sprintf("every %d %ss", n, noun)
	}
	switch seconds := int64(d / time.Second); {
	case seconds%86400 == 0:
		return unit(seconds/86400, "day")
	case seconds%3600 == 0:
		return unit(seconds/3600, "hour")
	}
	return unit(int64(d/time.Minute), "minute")
}

// willDo describes the first install or the settings on a return visit.
func willDo(c setupChoices) []string {
	var items []string
	if c.Plugin {
		where := "Claude Code"
		if a := c.claude(); len(shownLocations(*a)) > 1 {
			where += " (" + text.Plural(len(pluginRoots(a)), "profile") + ")"
		}
		if c.Saved {
			items = append(items, "Show your budget and recommendations in "+where+" with the Dram plugin")
		} else {
			items = append(items, "Install the Dram plugin in "+where)
		}
	}
	switch {
	case !c.Saved:
		items = append(items, "Start your first review in the background")
	case c.ReviewDue:
		items = append(items, "Start a review in the background")
	}
	if c.Reviews {
		items = append(items, "Automatically review new sessions "+everyPhrase(c.Every))
	}
	if !c.Plugin {
		items = append(items, "Show results with "+ui.Code(config.CommandName+" recommendations"))
	}
	return items
}

// turnedOff names each default the person has switched off.
func turnedOff(c setupChoices) []string {
	off := []string{}
	if !c.Plugin && c.offersPlugin() {
		off = append(off, "the Claude Code plugin")
	}
	if !c.Reviews {
		off = append(off, "automatic reviews")
	}
	switch {
	case c.TelemetryEnv != "":
		off = append(off, "telemetry ("+c.TelemetryEnv+" is set)")
	case !c.Telemetry:
		off = append(off, "telemetry")
	}
	return off
}

// standingNotes are the facts a person weighs before pressing Enter: where
// their sessions go, what a review costs them and what Infracost learns.
func standingNotes(c setupChoices) []string {
	notes := []string{"Reviews send excerpts to your agents’ models and count against your budget."}
	if c.Telemetry {
		notes = append(notes, "By default, Infracost (makers of Dram) receives anonymous telemetry, but never your prompts or code.")
	}
	return notes
}

// agentFixes say how to include each agent Dram found sessions for and
// can't use. They are instructions, so they stay apart from the notes.
func agentFixes(c setupChoices) []string {
	var fixes []string
	for _, a := range c.Plan.Agents {
		if !a.Usable() && len(shownLocations(a)) > 0 {
			fixes = append(fixes, unusableFix(a.Presence))
		}
	}
	if c.NoBundle && c.claude() != nil && len(c.PluginIn) == 0 {
		fixes = append(fixes, "This copy of Dram came without the Claude Code plugin. To add it, install a release, or build from source with "+ui.Code("make install")+". Then run "+ui.Code(config.CommandName+" setup")+" again.")
	}
	return fixes
}
