package cmds

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
)

// This file is setup without a terminal, for an agent or a script. Setup
// prints one document: what it found, the settings that say what should be
// so, and what is so on the machine now. Where the last two differ, setup has
// a change to make. `setup --apply` takes the settings back, saves them,
// makes the machine match and prints the document again.

// setupDocument is what setup prints without a terminal.
type setupDocument struct {
	// Found is what setup found on the machine. It is never read back.
	Found documentFound `json:"found"`
	// Settings is a piece of the settings file under its own names: the
	// defaults before the first setup, and what is saved after it.
	Settings documentSettings `json:"settings"`
	// Machine is what is so now, under the names Settings uses.
	Machine documentMachine `json:"machine"`
	// Problems are the changes --apply could not make.
	Problems []documentProblem `json:"problems,omitempty"`
}

type documentFound struct {
	PeriodDays int             `json:"period_days"`
	Agents     []documentAgent `json:"agents"`
}

type documentAgent struct {
	Agent string `json:"agent"`
	Name  string `json:"name"`
	// Usable is false for an agent whose sessions were found and whose CLI
	// can't run reviews.
	Usable   bool              `json:"usable"`
	Profiles []documentProfile `json:"profiles"`
}

type documentProfile struct {
	Folder   string `json:"folder"`
	Login    string `json:"login,omitempty"`
	Sessions int    `json:"sessions"`
}

type documentSettings struct {
	Agents    map[string]documentLocations `json:"agents"`
	Plugin    string                       `json:"plugin"`
	Schedule  documentSchedule             `json:"schedule"`
	Telemetry string                       `json:"telemetry"`
}

type documentLocations struct {
	Locations []string `json:"locations"`
}

type documentSchedule struct {
	Automatic string `json:"automatic"`
	Every     string `json:"every"`
}

type documentMachine struct {
	Plugin   string `json:"plugin"`
	Schedule struct {
		Automatic string `json:"automatic"`
	} `json:"schedule"`
}

// documentProblem is one change setup could not make: the setting the
// machine still differs on, or the action that failed, with the reason and
// the fix setup gives in a terminal.
type documentProblem struct {
	Setting string `json:"setting,omitempty"`
	Action  string `json:"action,omitempty"`
	Reason  string `json:"reason"`
	Fix     string `json:"fix,omitempty"`
}

// settingsInput is the settings handed to --apply. A name left out keeps its
// value, which only a setup that has run before allows.
type settingsInput struct {
	Agents   *map[string]documentLocations `json:"agents"`
	Plugin   *string                       `json:"plugin"`
	Schedule *struct {
		Automatic *string `json:"automatic"`
		Every     *string `json:"every"`
	} `json:"schedule"`
	Telemetry *string `json:"telemetry"`
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// printSetupDocument is setup without a terminal: it prints the document and
// changes nothing.
func printSetupDocument(cmd *cobra.Command, g *globals) error {
	wanted, before, _, err := documentChoices(cmd.Context(), g)
	if err != nil {
		return err
	}
	return writeDocument(cmd.OutOrStdout(), newDocument(wanted, before))
}

// applySetupDocument saves the settings read from path, or from standard
// input for "-", makes the machine match them and prints the document again.
func applySetupDocument(cmd *cobra.Command, g *globals, path string) error {
	ctx := cmd.Context()
	input, err := readSettingsInput(cmd.InOrStdin(), path)
	if err != nil {
		return err
	}
	wanted, before, agents, err := documentChoices(ctx, g)
	if err != nil {
		return err
	}
	c, err := input.choices(wanted, !before.Saved)
	if err != nil {
		return err
	}
	if len(c.Plan.Selected()) == 0 {
		return errors.New("the settings name no sessions to review; give at least one folder under agents")
	}
	steps, ending := applySteps(g, c, before, agents)
	said := make([]string, len(steps))
	for i, step := range steps {
		if step.skip != nil && step.skip() {
			continue
		}
		var out bytes.Buffer
		restore := ui.CaptureOutput(&out)
		restoreConfig := config.CaptureMessages(ui.Warn)
		err := step.run(ctx)
		restoreConfig()
		restore()
		if err != nil {
			return err
		}
		said[i] = out.String()
	}
	_ = ending(setupWidth())

	wanted, now, _, err := documentChoices(ctx, g)
	if err != nil {
		return err
	}
	doc := newDocument(wanted, now)
	doc.Problems = documentProblems(doc, c, said)
	if err := writeDocument(cmd.OutOrStdout(), doc); err != nil {
		return err
	}
	if len(doc.Problems) > 0 {
		return errors.New("setup saved the settings and could not make every change; the document lists each under problems")
	}
	return nil
}

// documentChoices finds what is in place and what the settings want. Before
// the first setup the settings are the defaults a terminal would propose.
// After it they are what is saved, with the plugin and automatic reviews
// taken from the machine when no setup has recorded them.
func documentChoices(ctx context.Context, g *globals) (wanted, before setupChoices, agents []agent.Presence, err error) {
	_, savedErr := os.Stat(filepath.Join(g.state, config.SettingsFile))
	saved := savedErr == nil
	if stopped := loadStopped(g.stateDir().Path); stopped != nil && stopped.FirstRun {
		saved = false
	}
	before, proposed, agents, err := findChoices(ctx, g, saved)
	if err != nil {
		return wanted, before, nil, err
	}
	if !saved {
		proposed.Plugin, proposed.Reviews = proposed.offersPlugin(), true
		return proposed, before, agents, nil
	}
	wanted = before
	if s, err := config.LoadSettings(g.state); err == nil {
		if s.Plugin != "" {
			wanted.Plugin = s.Plugin == "on"
		}
		if s.Schedule.Automatic != "" {
			wanted.Reviews = s.Schedule.Automatic == "on"
		}
	}
	return wanted, before, agents, nil
}

func newDocument(wanted, now setupChoices) setupDocument {
	doc := setupDocument{
		Found:    documentFound{PeriodDays: 30, Agents: []documentAgent{}},
		Settings: documentSettings{Agents: map[string]documentLocations{}, Plugin: onOff(wanted.Plugin), Telemetry: onOff(wanted.Telemetry)},
	}
	doc.Settings.Schedule = documentSchedule{Automatic: onOff(wanted.Reviews), Every: config.Format(wanted.Every)}
	for _, a := range wanted.Plan.Agents {
		shown := shownLocations(a)
		if len(shown) == 0 {
			continue
		}
		found := documentAgent{Agent: a.Presence.Agent, Name: render.AgentName(a.Presence.Agent), Usable: a.Usable(), Profiles: []documentProfile{}}
		for _, l := range shown {
			login, ok := wanted.Logins[l.Root]
			if !ok {
				login = agent.Login(l.Source, l.Root)
			}
			found.Profiles = append(found.Profiles, documentProfile{Folder: l.Root, Login: login, Sessions: l.Recent})
		}
		doc.Found.Agents = append(doc.Found.Agents, found)
		if selected := a.SelectedLocations(); len(selected) > 0 {
			roots := documentLocations{}
			for _, l := range selected {
				roots.Locations = append(roots.Locations, l.Root)
			}
			doc.Settings.Agents[a.Presence.Agent] = roots
		}
	}
	doc.Machine.Plugin = onOff(pluginInPlace(wanted, now))
	doc.Machine.Schedule.Automatic = onOff(now.Reviews)
	return doc
}

// pluginInPlace reports whether every Claude Code folder the settings put the
// plugin in has it.
func pluginInPlace(wanted, now setupChoices) bool {
	a := wanted.claude()
	if a == nil || len(now.PluginIn) == 0 {
		return false
	}
	return !slices.ContainsFunc(pluginRoots(a), func(root string) bool { return !slices.Contains(now.PluginIn, root) })
}

func writeDocument(out io.Writer, doc setupDocument) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(doc)
}

// readSettingsInput reads the settings for --apply: the settings alone, or
// the whole document setup printed, from which it takes the settings.
func readSettingsInput(stdin io.Reader, path string) (settingsInput, error) {
	var raw []byte
	var err error
	if path == "-" {
		raw, err = io.ReadAll(stdin)
	} else {
		raw, err = os.ReadFile(path) // #nosec G304 -- the file the person named
	}
	if err != nil {
		return settingsInput{}, err
	}
	var whole struct {
		Settings json.RawMessage `json:"settings"`
	}
	if json.Unmarshal(raw, &whole) == nil && whole.Settings != nil {
		raw = whole.Settings
	}
	var input settingsInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return settingsInput{}, fmt.Errorf("the settings for --apply can't be read: %w", err)
	}
	return input, nil
}

// choices is base with the settings in in. first says no setup has run, when
// the settings must name every choice: nothing is taken by default with
// nobody asked.
func (in settingsInput) choices(base setupChoices, first bool) (setupChoices, error) {
	if first && (in.Agents == nil || in.Plugin == nil || in.Telemetry == nil || in.Schedule == nil || in.Schedule.Automatic == nil || in.Schedule.Every == nil) {
		return base, errors.New("a first setup needs every setting named: agents, plugin, schedule.automatic, schedule.every and telemetry; run " + config.CommandName + " setup to print them")
	}
	c := base
	sw := func(name string, v *string, to *bool) error {
		if v == nil {
			return nil
		}
		if *v != "on" && *v != "off" {
			return fmt.Errorf("%s takes on, off", name)
		}
		*to = *v == "on"
		return nil
	}
	if err := sw("plugin", in.Plugin, &c.Plugin); err != nil {
		return base, err
	}
	if c.TelemetryEnv == "" {
		if err := sw("telemetry", in.Telemetry, &c.Telemetry); err != nil {
			return base, err
		}
	}
	if in.Schedule != nil {
		if err := sw("schedule.automatic", in.Schedule.Automatic, &c.Reviews); err != nil {
			return base, err
		}
		if in.Schedule.Every != nil {
			s := config.Defaults()
			if err := s.Set("schedule.every", *in.Schedule.Every); err != nil {
				return base, err
			}
			c.Every = s.Schedule.Every
		}
	}
	if in.Agents == nil {
		return c, nil
	}
	c.Plan = clonePlan(base.Plan)
	named := map[string]bool{}
	for i := range c.Plan.Agents {
		a := &c.Plan.Agents[i]
		name := a.Presence.Agent
		named[name] = true
		a.Selected = map[string]bool{}
		for _, folder := range (*in.Agents)[name].Locations {
			if !a.Usable() {
				return base, fmt.Errorf("%s can't run reviews on this machine, so its sessions can't be reviewed; run %s doctor", render.AgentName(name), config.CommandName)
			}
			i := slices.IndexFunc(a.Locations, func(l sessions.LocationActivity) bool { return filepath.Clean(l.Root) == filepath.Clean(folder) })
			if i < 0 {
				return base, fmt.Errorf("%s is not a %s folder setup found; run %s setup to print the ones it did", folder, render.AgentName(name), config.CommandName)
			}
			a.Selected[a.Locations[i].Root] = true
		}
	}
	for name := range *in.Agents {
		if !named[name] {
			return base, fmt.Errorf("agents takes %s", strings.Join(config.Agents, ", "))
		}
	}
	return c, nil
}

// documentProblems are the changes the steps could not make: a setting the
// machine still differs on, and a review that did not start. The reason and
// the fix are the ones the step printed.
func documentProblems(doc setupDocument, c setupChoices, said []string) []documentProblem {
	var problems []documentProblem
	if doc.Settings.Plugin != doc.Machine.Plugin {
		p := problemFrom(said[1])
		if c.claude() == nil {
			p = documentProblem{Reason: "Claude Code wasn't found, or is too old to run reviews", Fix: "Install or update Claude Code, then run " + config.CommandName + " setup again"}
		}
		p.Setting = "plugin"
		problems = append(problems, p)
	}
	if doc.Settings.Schedule.Automatic != doc.Machine.Schedule.Automatic {
		p := problemFrom(said[2])
		p.Setting = "schedule.automatic"
		problems = append(problems, p)
	}
	if strings.Contains(ansi.Strip(said[3]), ansi.Strip(ui.MarkWarn())) {
		p := problemFrom(said[3])
		p.Action = "review"
		problems = append(problems, p)
	}
	return problems
}

// problemFrom reads the first warning a step printed and the hints under it.
func problemFrom(said string) documentProblem {
	warn, hint := ansi.Strip(ui.MarkWarn()), ansi.Strip(ui.MarkHint())
	var p documentProblem
	var fixes []string
	for _, line := range strings.Split(ansi.Strip(said), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, warn) && p.Reason == "":
			p.Reason = strings.TrimSpace(strings.TrimPrefix(line, warn))
		case strings.HasPrefix(line, hint):
			fixes = append(fixes, strings.TrimSpace(strings.TrimPrefix(line, hint)))
		}
	}
	p.Fix = strings.Join(fixes, " ")
	if p.Reason == "" {
		p.Reason = "Setup made no change and gave no reason"
	}
	return p
}
