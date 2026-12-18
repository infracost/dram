package cmds

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// twoAgents is a first run's choices on a machine with Claude Code and Codex.
func twoAgents() setupChoices {
	usable := func(name string) agent.Presence {
		return agent.Presence{Agent: name, Binary: "/bin/" + name, Installed: true, Compatible: true}
	}
	return setupChoices{
		Plan: planSetup([]agent.Presence{usable("claude"), usable("codex"), {Agent: "copilot"}}, []sessions.LocationActivity{
			{Source: "claude", Root: "/h/.claude", Files: 300, Recent: 212},
			{Source: "codex", Root: "/h/.codex", Files: 40, Recent: 40},
		}, nil, nil),
		Logins: map[string]string{}, Plugin: true, Reviews: true, Telemetry: true,
		Every: 6 * time.Hour,
	}
}

// The keys a test gives setup that are not letters.
const (
	keyEnter  = '\r'
	keyEscape = 0x1b
)

func screenText(c setupChoices) string { return ansi.Strip(setupScreen(c, 76)) }

func TestSetupScreenOnAFirstRun(t *testing.T) {
	got := screenText(twoAgents())
	previous := -1
	for _, part := range []string{"Sessions to review", "Claude Code", "Codex", "Dram will", "Claude Code", "first review", "every 6 hours", "Infracost", "Set up Dram", "Change settings", "Quit"} {
		index := strings.Index(got[previous+1:], part)
		require.GreaterOrEqual(t, index, 0, "missing or misplaced %q:\n%s", part, got)
		previous += index + 1
	}
	// No frame: three rules, the sections' two and the one over the keys.
	require.False(t, strings.ContainsAny(got, "│╭╰"), got)
	require.Equal(t, 3, strings.Count(got, "\n  ─"), got)
	require.Equal(t, 2, strings.Count(got, "✓"), got)
}

func TestSetupHeader(t *testing.T) {
	mark := "top\nmid\nend"
	wide := setupHeader(mark, "Title", "Description", 76)
	require.Contains(t, wide, "end\n  \n  Title", wide)
	narrow := setupHeader(mark, "Title", "Description", 32)
	require.GreaterOrEqual(t, strings.Index(narrow, "Title"), strings.Index(narrow, "end"), narrow)
}

func TestSetupWidths(t *testing.T) {
	c := twoAgents()
	a := &c.Plan.Agents[0]
	a.Locations = append(a.Locations, sessions.LocationActivity{Source: "claude", Root: "/home/user/" + strings.Repeat("folder", 15), Recent: 1})
	c.Logins[a.Locations[0].Root] = strings.Repeat("user", 12) + "@example.com"
	tests := []struct {
		name  string
		width int
	}{
		{"28 columns", 28},
		{"36 columns", 36},
		{"48 columns", 48},
		{"60 columns", 60},
		{"76 columns", 76},
		{"84 columns", 84},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			screen := setupScreen(c, tt.width)
			for _, line := range strings.Split(screen, "\n") {
				assert.LessOrEqual(t, ansi.StringWidth(line), tt.width+2, "width %d exceeded by %q", tt.width, line)
			}
		})
	}
}

func TestSetupEnding(t *testing.T) {
	tests := []struct {
		name                     string
		saved, plugin, reviewing bool
		want, avoid              string
	}{
		{"first run with the plugin and a review running", false, true, true, "let you know in Claude Code", "minutes"},
		{"first run without the plugin and a review running", false, false, true, "reviewing your sessions in the background", "/dram"},
		{"rerun with the plugin and no review", true, true, false, "/dram", "when the review finishes"},
		{"first run with the plugin and no review", false, true, false, "\n", "/dram"},
		{"first run without the plugin and no review", false, false, false, "\n", "recommendations"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ansi.Strip(setupEnding(tt.saved, tt.plugin, tt.reviewing, false, 76))
			assert.Contains(t, got, tt.want)
			assert.NotContains(t, got, tt.avoid)
		})
	}
}

// An agent with several history folders gets a row for each, labeled with
// the login signed in there now, and a folder left out says so.
func TestSetupScreenListsEachProfile(t *testing.T) {
	c := twoAgents()
	claude := &c.Plan.Agents[0]
	claude.Locations = append(claude.Locations, sessions.LocationActivity{Source: "claude", Root: "/h/.claude-home", Files: 9, Recent: 9})
	c.Logins = map[string]string{"/h/.claude": "pat@work.example", "/h/.claude-home": "pat@home.example"}
	got := screenText(c)
	for _, want := range []string{
		"✓  Claude Code", "212 sessions", "\n     pat@work.example  /h/.claude\n",
		"pat@home.example", "9 sessions excluded", "/h/.claude-home",
		"40 sessions",
		"in Claude Code (1 profile)",
	} {
		require.Contains(t, got, want, "missing %q in:\n%s", want, got)
	}
}

func TestSetupScreenNamesWhatIsTurnedOff(t *testing.T) {
	c := twoAgents()
	c.Plugin, c.Reviews, c.Telemetry, c.TelemetryEnv = false, false, false, "DO_NOT_TRACK"
	got := screenText(c)
	for _, want := range []string{"Off: the Claude Code plugin, automatic reviews, telemetry", "DO_NOT_TRACK"} {
		require.Contains(t, got, want, "missing %q in:\n%s", want, got)
	}
	for _, not := range []string{"Install the Dram plugin", "Infracost", "every 6 hours"} {
		require.NotContains(t, got, not, "still says %q:\n%s", not, got)
	}
}

// Sessions whose agent can't run a review are shown, with what to do, and
// without Claude Code the screen says where results are read.
func TestSetupScreenSaysHowToIncludeAnAgentItCantUse(t *testing.T) {
	c := twoAgents()
	c.Plan.Agents[0].Presence = agent.Presence{Agent: "claude", Installed: true, Missing: "--json-schema"}
	c.Plan.Agents[0].Selected = map[string]bool{}
	c.Plugin = false
	got := screenText(c)
	for _, want := range []string{
		"Claude Code", "needs an update",
		"✓  Codex",
		"To include Claude Code, update it with claude update",
		"Show results with dram recommendations",
	} {
		require.Contains(t, got, want, "missing %q in:\n%s", want, got)
	}
	require.NotContains(t, got, "Off:", "a plugin that can't be added is not a choice turned off:\n%s", got)
}

func TestSetupScreenOnARerunShowsCurrentChoices(t *testing.T) {
	c := twoAgents()
	c.Saved = true
	got := screenText(c)
	for _, want := range []string{"Dram will", "Show your budget and recommendations in Claude Code", "Automatically review new sessions every 6 hours", "[Enter] Save settings"} {
		require.Contains(t, got, want, "missing %q in:\n%s", want, got)
	}
}

func TestEveryPhrase(t *testing.T) {
	tests := []struct {
		name  string
		every time.Duration
		want  string
	}{
		{"six hours", 6 * time.Hour, "every 6 hours"},
		{"one hour", time.Hour, "every hour"},
		{"one day", 24 * time.Hour, "every day"},
		{"thirty minutes", 30 * time.Minute, "every 30 minutes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, everyPhrase(tt.every))
		})
	}
}

// setupMachine is a home folder with recent Claude Code sessions and a claude
// command that passes setup's checks, plus records of everything setup would
// change outside its state directory.
type setupMachine struct {
	state    string
	claude   []string
	schedule int
	reviews  int
	loaded   bool
	offs     int
	// program is the setup program now running, and installing, when set,
	// runs while the plugin is being added.
	program    *setupProgram
	installing func(context.Context) error
}

func newSetupMachine(t *testing.T, keys ...rune) *setupMachine {
	t.Helper()
	base := t.TempDir()
	t.Setenv("HOME", base)
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME", "DO_NOT_TRACK", "DRAM_TELEMETRY"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
	session := filepath.Join(base, ".claude", "projects", "p", "s.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(session), 0o700))
	require.NoError(t, os.WriteFile(session, []byte(`{"type":"user","uuid":"u1","sessionId":"s","message":{"role":"user","content":"Fix the importer"}}`+"\n"), 0o600))
	m := &setupMachine{state: filepath.Join(base, "state")}
	bin := filepath.Join(base, "bin")
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo '2.1.345 (Claude Code)'; exit 0;; *--help*) echo '--model --output-format --safe-mode --no-session-persistence --tools --json-schema'; exit 0;; esac\nexit 1\n"
	require.NoError(t, os.MkdirAll(bin, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o700)) // #nosec G306 -- a test stand-in that must run
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")

	installed := false
	savedTerminal, savedRun, savedEdit := atTerminal, runProgram, editChoices
	savedOn, savedStart, savedStatus := scheduleOn, startReview, schedulerStatus
	savedBundle, savedInstall, savedRemove, savedEnabled := pluginBundle, installPlugin, removePlugin, pluginEnabled
	savedOff, savedSelf, savedSelfInstalled, savedLine := scheduleOff, installSelf, selfInstalled, setupCommandLine
	selfInstalled = func() bool { return false }
	setupCommandLine = func() string { return "dram setup" }
	scheduleOff = func(context.Context, string) (*collected.ScheduleOffResult, error) {
		m.offs++
		m.loaded = false
		return &collected.ScheduleOffResult{}, nil
	}
	installSelf = func(context.Context) (schedule.SelfInstall, error) { return schedule.SelfInstall{}, nil }
	t.Cleanup(func() {
		scheduleOff, installSelf, selfInstalled, setupCommandLine = savedOff, savedSelf, savedSelfInstalled, savedLine
		atTerminal, runProgram, editChoices = savedTerminal, savedRun, savedEdit
		pluginBundle, installPlugin, removePlugin, pluginEnabled = savedBundle, savedInstall, savedRemove, savedEnabled
		scheduleOn, startReview, schedulerStatus = savedOn, savedStart, savedStatus
	})
	atTerminal = func() bool { return true }
	// In place of a terminal: feed the test's keys to the program and run
	// each command it returns, in order.
	runProgram = func(p *setupProgram) error {
		m.program = p
		var waiting []tea.Msg
		var take func(tea.Cmd)
		take = func(cmd tea.Cmd) {
			if cmd == nil {
				return
			}
			switch msg := cmd().(type) {
			case tea.BatchMsg:
				for _, c := range msg {
					take(c)
				}
			case spinner.TickMsg, tea.QuitMsg:
			default:
				waiting = append(waiting, msg)
			}
		}
		for !p.finished {
			var msg tea.Msg
			switch {
			case len(waiting) > 0:
				msg, waiting = waiting[0], waiting[1:]
			case len(keys) == 0:
				require.FailNow(t, "setup asked for more keys than the test gave")
			default:
				msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{keys[0]}}
				switch keys[0] {
				case keyEnter:
					msg = tea.KeyMsg{Type: tea.KeyEnter}
				case keyEscape:
					msg = tea.KeyMsg{Type: tea.KeyEsc}
				}
				keys = keys[1:]
			}
			_, cmd := p.Update(msg)
			take(cmd)
		}
		return nil
	}
	editChoices = func(*setupChoices) error { require.FailNow(t, "the change form opened"); return nil }
	pluginBundle = func() (string, error) { return "/bundle", nil }
	installPlugin = func(ctx context.Context, _, _, bundle string) (*collected.PluginInstallResult, error) {
		m.claude = append(m.claude, "install "+bundle)
		if m.installing != nil {
			if err := m.installing(ctx); err != nil {
				return nil, err
			}
		}
		installed = true
		return &collected.PluginInstallResult{Action: collected.PluginInstalled, Bundle: bundle, Version: "1.0.0"}, nil
	}
	removePlugin = func(context.Context, string, string) error {
		m.claude = append(m.claude, "remove")
		installed = false
		return nil
	}
	pluginEnabled = func(context.Context, string, string) bool { return installed }
	scheduleOn = func(_ context.Context, _ string, every time.Duration) (*collected.ScheduleOnResult, error) {
		m.schedule++
		m.loaded = true
		return &collected.ScheduleOnResult{Platform: "linux", IntervalSeconds: int64(every / time.Second), ExecutableOnPath: true}, nil
	}
	schedulerStatus = func(_ context.Context, _ string) *collected.ScheduleStatus {
		return &collected.ScheduleStatus{Installed: m.loaded, SchedulerLoaded: m.loaded}
	}
	startReview = func(string) error { m.reviews++; return nil }
	return m
}

func (m *setupMachine) setting(t *testing.T, key string) string {
	t.Helper()
	return strings.TrimSpace(mustExecute(t, m.state, "config", "get", key))
}

// Enter on a first run saves every default, adds the plugin, turns on
// automatic reviews and starts a review.
func TestSetupAppliesTheDefaultsOnEnter(t *testing.T) {
	m := newSetupMachine(t, keyEnter)
	mustExecute(t, m.state, "setup")
	got := m.setting(t, "agents.claude.locations")
	require.True(t, strings.HasSuffix(got, string(filepath.Separator)+".claude"), "locations = %q", got)
	require.Equal(t, "on", m.setting(t, "telemetry"), "telemetry")
	require.Contains(t, m.claude, "install /bundle", "plugin calls")
	require.Equal(t, 1, m.schedule, "schedule on %d times, reviews started %d", m.schedule, m.reviews)
	require.Equal(t, 1, m.reviews, "reviews started")
}

// launchd starts a job as it loads it, so setup starts no second review.
func TestSetupLeavesTheFirstReviewToLaunchd(t *testing.T) {
	m := newSetupMachine(t, keyEnter)
	scheduleOn = func(context.Context, string, time.Duration) (*collected.ScheduleOnResult, error) {
		return &collected.ScheduleOnResult{Platform: "darwin", ExecutableOnPath: true}, nil
	}
	mustExecute(t, m.state, "setup")
	require.Zero(t, m.reviews, "started reviews beside launchd's")
}

func TestSetupChangesNothingOnQuit(t *testing.T) {
	m := newSetupMachine(t, 'x', 'q')
	mustExecute(t, m.state, "setup")
	_, err := os.Stat(filepath.Join(m.state, config.SettingsFile))
	require.Error(t, err, "quit saved the settings")
	require.Empty(t, m.claude, "quit called claude")
	require.Zero(t, m.schedule, "quit turned the schedule on")
	require.Zero(t, m.reviews, "quit started a review")
}

// What the form turns off is not done, and telemetry is saved as off.
func TestSetupAppliesWhatTheFormChanged(t *testing.T) {
	m := newSetupMachine(t, 'c', keyEnter)
	editChoices = func(c *setupChoices) error {
		c.Plugin, c.Reviews, c.Telemetry = false, false, false
		return nil
	}
	mustExecute(t, m.state, "setup")
	require.Equal(t, "off", m.setting(t, "telemetry"), "telemetry")
	require.Empty(t, m.claude, "plugin calls")
	require.Zero(t, m.schedule, "schedule on")
	require.Equal(t, 1, m.reviews, "a first run reviews once even with automatic reviews off")
}

// A rerun opens on what is in place. Keeping it starts no review; turning
// the plugin and automatic reviews off removes both and reviews nothing.
func TestSetupRerunStartsFromWhatIsInPlace(t *testing.T) {
	m := newSetupMachine(t, keyEnter, keyEnter, 'c', keyEnter)
	mustExecute(t, m.state, "setup")
	mustExecute(t, m.state, "setup")
	require.Equal(t, 1, m.schedule, "keeping the choices: schedule on %d times, reviews %d", m.schedule, m.reviews)
	require.Equal(t, 1, m.reviews, "keeping the choices: reviews started")
	editChoices = func(c *setupChoices) error {
		require.True(t, c.Saved && c.Plugin && c.Reviews && c.Telemetry, "the rerun did not start from what is in place: %+v", c)
		c.Plugin, c.Reviews = false, false
		return nil
	}
	m.claude = nil
	mustExecute(t, m.state, "setup")
	require.Contains(t, m.claude, "remove", "plugin calls")
	require.Equal(t, 1, m.reviews, "turning things off: reviews started %d, schedule off %d times", m.reviews, m.offs)
	require.Equal(t, 1, m.offs, "turning things off: schedule off")
}

func TestSetupWithNoSessionsSaysSoAndSavesNothing(t *testing.T) {
	m := newSetupMachine(t)
	home, _ := os.UserHomeDir()
	require.NoError(t, os.RemoveAll(filepath.Join(home, ".claude")))
	_, err := execute(t, m.state, "setup")
	require.ErrorIs(t, err, ErrReported)
	_, err = os.Stat(filepath.Join(m.state, config.SettingsFile))
	require.Error(t, err, "settings were saved")
}

// The rules, the rows and the notes share one width, so the right edge is one
// line down the screen. The notes run on as one paragraph.
func TestSetupScreenKeepsOneWidth(t *testing.T) {
	c := twoAgents()
	tests := []struct {
		name  string
		width int
	}{
		{"76 columns", 76},
		{"104 columns", 104},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			screen := ansi.Strip(setupScreen(c, tt.width))
			for _, line := range strings.Split(screen, "\n") {
				if strings.HasPrefix(line, "  ─") {
					require.Equal(t, 74, ansi.StringWidth(line), "a rule of another width: %q", line)
				}
				require.LessOrEqual(t, ansi.StringWidth(line), 74, "a row past the rules: %q", line)
			}
			require.Contains(t, screen, "\n  Dram will\n  ─", screen)
			require.Contains(t, screen, "\n  Reviews send excerpts", screen)
			require.Contains(t, screen, "budget. By default, Infracost", screen)
		})
	}
}

func TestSetupChangesInstalledInterval(t *testing.T) {
	m := newSetupMachine(t, keyEnter, 'c', keyEnter, 'c', keyEnter)
	mustExecute(t, m.state, "setup")
	editChoices = func(c *setupChoices) error {
		c.Every = time.Hour
		return nil
	}
	install := scheduleOn
	scheduleOn = func(ctx context.Context, path string, every time.Duration) (*collected.ScheduleOnResult, error) {
		require.Equal(t, time.Hour, every, "scheduler received")
		return install(ctx, path, every)
	}
	mustExecute(t, m.state, "setup")
	require.Equal(t, "1h", m.setting(t, "schedule.every"), "saved interval")
	require.Equal(t, 2, m.schedule, "installs")
	require.Equal(t, 1, m.reviews, "reviews")
	editChoices = func(c *setupChoices) error {
		require.Equal(t, time.Hour, c.Every, "rerun showed")
		c.Every = 24 * time.Hour
		return nil
	}
	scheduleOn = func(context.Context, string, time.Duration) (*collected.ScheduleOnResult, error) {
		return nil, os.ErrPermission
	}
	mustExecute(t, m.state, "setup")
	require.Equal(t, "1h", m.setting(t, "schedule.every"), "failed install saved")
}

// Ctrl+C while the plugin is being added stops setup there: what finished is
// kept, the rest is listed as not done, and the next setup finishes the job
// from the same choices on Enter alone.
func TestSetupStopsOnCtrlCAndFinishesOnTheNextRun(t *testing.T) {
	m := newSetupMachine(t, keyEnter, keyEnter)
	m.installing = func(ctx context.Context) error {
		m.program.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		return ctx.Err()
	}
	_, err := execute(t, m.state, "setup")
	require.ErrorIs(t, err, ErrReported)
	said := ansi.Strip(m.program.said)
	previous := -1
	for _, part := range []string{"Setup stopped", "✓  Saved your settings", "!  Stopped while adding the Dram plugin to Claude Code", "○  Automatic reviews not turned on", "○  First review not started", "Run dram setup to finish."} {
		index := strings.Index(said[previous+1:], part)
		require.GreaterOrEqual(t, index, 0, "missing or misplaced %q:\n%s", part, said)
		previous += index + 1
	}
	require.Zero(t, m.schedule, "steps ran after the stop: schedule %d, reviews %d", m.schedule, m.reviews)
	require.Zero(t, m.reviews, "steps ran after the stop: reviews")
	require.NotNil(t, loadStopped(m.state), "the confirmed choices were not kept")

	m.installing = nil
	mustExecute(t, m.state, "setup")
	require.False(t, m.program.before.Saved, "a first run stopped partway came back as a rerun")
	const unfinished = "the next run did not finish: schedule %d, reviews %d\n%s"
	require.Equal(t, 1, m.schedule, unfinished, m.schedule, m.reviews, m.program.said)
	require.Equal(t, 1, m.reviews, unfinished, m.schedule, m.reviews, m.program.said)
	require.Contains(t, m.program.said, "What's next", unfinished, m.schedule, m.reviews, m.program.said)
	require.Nil(t, loadStopped(m.state), "the stop record outlived the setup that finished it")
}

// A stop keeps choices the person changed, so the next run doesn't fall back
// to what is installed.
func TestSetupStoppedRerunKeepsTheChangedChoices(t *testing.T) {
	m := newSetupMachine(t, keyEnter, 'c', keyEnter, keyEnter)
	mustExecute(t, m.state, "setup")
	editChoices = func(c *setupChoices) error {
		c.Plugin, c.Every = false, time.Hour
		return nil
	}
	remove := removePlugin
	removePlugin = func(ctx context.Context, _, _ string) error {
		m.program.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		return ctx.Err()
	}
	_, err := execute(t, m.state, "setup")
	require.ErrorIs(t, err, ErrReported)
	said := ansi.Strip(m.program.said)
	require.Contains(t, said, "Stopped while removing the Dram plugin from Claude Code", said)
	require.Contains(t, said, "Review interval not changed", said)
	removePlugin = remove
	editChoices = func(*setupChoices) error { require.FailNow(t, "the change form opened"); return nil }
	mustExecute(t, m.state, "setup")
	c := m.program.choices
	require.True(t, c.Saved, "the rerun lost the choices: %+v", c)
	require.False(t, c.Plugin, "the rerun lost the choices: %+v", c)
	require.Equal(t, time.Hour, c.Every, "the rerun lost the choices: %+v", c)
	require.Equal(t, "1h", m.setting(t, "schedule.every"), "interval")
	require.Contains(t, m.claude, "remove", "plugin calls")
}

// A rerun saves only what the person changed. Telemetry turned off for one
// command by the environment is not a change.
func TestSetupRerunLeavesTelemetryAloneWhenTheEnvironmentTurnsItOff(t *testing.T) {
	m := newSetupMachine(t, keyEnter, 'c', keyEnter)
	mustExecute(t, m.state, "setup")
	t.Setenv("DO_NOT_TRACK", "1")
	editChoices = func(c *setupChoices) error {
		require.False(t, c.Telemetry, "the environment was not read: %+v", c)
		require.Equal(t, "DO_NOT_TRACK", c.TelemetryEnv, "the environment was not read: %+v", c)
		c.Every = time.Hour
		return nil
	}
	mustExecute(t, m.state, "setup")
	require.Equal(t, "on", m.setting(t, "telemetry"), "telemetry")
}

// Ctrl+C ends setup from the settings too, with nothing changed. On a first
// run it says how to come back.
func TestSetupCtrlCInTheSettingsEndsSetup(t *testing.T) {
	c := twoAgents()
	p := newSetupProgram(context.Background(), nil, c, c, nil)
	saved := editChoices
	editChoices = nil
	t.Cleanup(func() { editChoices = saved })
	p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	require.Equal(t, viewEditor, p.view, "the settings did not open")
	p.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	require.True(t, p.finished, "finished %v, said %q", p.finished, p.said)
	require.Contains(t, p.said, "Nothing changed. Set up Dram later with ")
	require.Contains(t, p.said, " setup.")
}

// What the settings file's own code has to say during a step shows under that
// step, with the steps' warning mark.
func TestSetupStepCollectsSettingsWarnings(t *testing.T) {
	state := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(state, config.SettingsFile), []byte(`{"settings":{"name":"Pat","work":{"exclude_paths":"/home/pat/personal"}}}`), 0o600))
	p := newSetupProgram(context.Background(), nil, twoAgents(), twoAgents(), nil)
	p.steps = []setupStep{{label: "Saving your settings", run: func(context.Context) error {
		return config.UpdateSettings(state, func(s *config.Settings) error { s.Telemetry = "on"; return nil })
	}}}
	p.out, p.pending, p.ran = make([]string, 1), make([]bool, 1), make([]bool, 1)
	_, cmd := p.nextStep()
	done, ok := cmd().(stepDoneMsg)
	require.True(t, ok, "%+v", done)
	said := ansi.Strip(done.said)
	require.True(t, strings.HasPrefix(said, "  !  "), "%+v", done)
	require.Contains(t, said, "work.exclude_paths", "%+v", done)
}

// With several profiles a message names the folder, and a command reaches a
// folder other than Claude Code's default by naming it.
func TestPluginAtNamesTheProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	where, prefix := pluginAt(filepath.Join(home, ".claude"), false)
	require.Equal(t, "Claude Code", where)
	require.Empty(t, prefix)
	where, prefix = pluginAt(filepath.Join(home, ".claude-personal"), true)
	require.Equal(t, "Claude Code (~/.claude-personal)", where)
	require.Equal(t, "CLAUDE_CONFIG_DIR=~/.claude-personal ", prefix)
	where, prefix = pluginAt(filepath.Join(home, ".claude"), true)
	require.Equal(t, "Claude Code (~/.claude)", where)
	require.Empty(t, prefix)
}

// One profile failing doesn't stop the next, and its warning and hint name
// its folder.
func TestPluginFailureInOneProfileLeavesTheOthersTried(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work, personal := filepath.Join(home, ".claude"), filepath.Join(home, ".claude-personal")
	usable := agent.Presence{Agent: config.Claude, Binary: "/bin/claude", Installed: true, Compatible: true}
	c := setupChoices{Plugin: true, Plan: planSetup([]agent.Presence{usable}, []sessions.LocationActivity{
		{Source: config.Claude, Root: work, Files: 9, Recent: 9}, {Source: config.Claude, Root: personal, Files: 4, Recent: 4},
	}, nil, nil)}
	savedBundle, savedInstall, savedRemove := pluginBundle, installPlugin, removePlugin
	t.Cleanup(func() { pluginBundle, installPlugin, removePlugin = savedBundle, savedInstall, savedRemove })
	pluginBundle = func() (string, error) { return "/bundle", nil }
	var tried []string
	installPlugin = func(_ context.Context, _, root, _ string) (*collected.PluginInstallResult, error) {
		tried = append(tried, root)
		if root == work {
			return nil, errors.New("marketplace not found")
		}
		return &collected.PluginInstallResult{}, nil
	}
	removePlugin = func(_ context.Context, _, root string) error {
		tried = append(tried, root)
		if root == work {
			return errors.New(strings.Repeat("{", 400))
		}
		return nil
	}
	said := func(run func() bool) (string, bool) {
		var out strings.Builder
		restore := ui.CaptureOutput(&out)
		defer restore()
		ok := run()
		return ansi.Strip(out.String()), ok
	}

	got, added := said(func() bool { in, _ := applyPlugin(context.Background(), c, setupChoices{}); return in })
	require.False(t, added, "added")
	require.Equal(t, []string{work, personal}, tried, "tried")
	for _, part := range []string{"couldn't be added to Claude Code (~/.claude): marketplace not found", "claude plugin marketplace add /bundle and then claude plugin install dram@dram", "Added the Dram plugin to Claude Code (~/.claude-personal)"} {
		require.Contains(t, got, part, "missing %q:\n%s", part, got)
	}

	tried, c.Plugin = nil, false
	got, left := said(func() bool {
		in, _ := applyPlugin(context.Background(), c, setupChoices{Plugin: true, PluginIn: []string{work, personal}})
		return in
	})
	require.True(t, left, "left")
	require.Equal(t, []string{work, personal}, tried, "tried")
	// A reason too long to read as one is left out; the hint's command shows it.
	for _, part := range []string{"couldn't be removed from Claude Code (~/.claude)\n", "Removed the Dram plugin from Claude Code (~/.claude-personal)", "CLAUDE_CONFIG_DIR=~/.claude-personal"} {
		require.Equal(t, part != "CLAUDE_CONFIG_DIR=~/.claude-personal", strings.Contains(got, part), "%q:\n%s", part, got)
	}
}

// A Claude Code that has never been used has no folder to find, and the
// plugin still goes somewhere: the folder Claude Code will make.
func TestPluginGoesToTheDefaultFolderWhenClaudeHasNone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	a := &setupAgent{Presence: agent.Presence{Agent: config.Claude, Installed: true, Compatible: true}}
	require.Equal(t, []string{filepath.Join(home, ".claude")}, pluginRoots(a))
	// A folder the environment names is the one Claude Code will make.
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "work-claude"))
	require.Equal(t, []string{filepath.Join(home, "work-claude")}, pluginRoots(a))
}

// A first setup stopped partway may have added the plugin and the schedule.
// Switching them off on the next run removes them, though it is still a first
// run to the person.
func TestSetupAfterAStoppedFirstRunRemovesWhatItSwitchesOff(t *testing.T) {
	m := newSetupMachine(t, keyEnter, 'c', keyEnter)
	savedStart := startReview
	t.Cleanup(func() { startReview = savedStart })
	startReview = func(string) error {
		m.reviews++
		m.program.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		return nil
	}
	mustExecute(t, m.state, "setup")
	// The stop arrived during the last step, which runs to its end, so the
	// first setup finished. Leave a record as a stop one step earlier would.
	require.NoError(t, saveStopped(m.state, m.program.choices, setupChoices{}))
	editChoices = func(c *setupChoices) error {
		require.True(t, !c.Saved && c.Plugin && c.Reviews, "the stopped first run came back as %+v", c)
		c.Plugin, c.Reviews = false, false
		return nil
	}
	m.claude = nil
	mustExecute(t, m.state, "setup")
	require.Contains(t, m.claude, "remove", "plugin calls")
	require.Equal(t, 1, m.offs, "schedule off")
}

// Stopping a check of what is installed keeps no record, since there are no
// changed choices to keep, and a setup that changes nothing clears one left
// by an earlier stop.
func TestSetupStopRecordDoesNotOutliveItsUse(t *testing.T) {
	m := newSetupMachine(t, keyEnter, keyEnter, keyEnter)
	mustExecute(t, m.state, "setup")
	m.installing = func(ctx context.Context) error {
		m.program.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		return ctx.Err()
	}
	_, err := execute(t, m.state, "setup")
	require.ErrorIs(t, err, ErrReported)
	require.Nil(t, loadStopped(m.state), "a stopped check left a record")
	m.installing = nil
	require.NoError(t, saveStopped(m.state, m.program.choices, m.program.before))
	mustExecute(t, m.state, "setup")
	require.Nil(t, loadStopped(m.state), "a setup that changed nothing left the record in place")
}

// Taking the defaults with --yes replaces a setup stopped partway.
func TestSetupYesClearsTheStopRecord(t *testing.T) {
	m := newSetupMachine(t, keyEnter)
	m.installing = func(ctx context.Context) error {
		m.program.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		return ctx.Err()
	}
	_, err := execute(t, m.state, "setup")
	require.ErrorIs(t, err, ErrReported)
	require.NotNil(t, loadStopped(m.state), "the stop kept no record")
	mustExecute(t, m.state, "setup", "--yes")
	require.Nil(t, loadStopped(m.state), "--yes left the record in place")
}

// A folder found since the last setup is ticked on the screen and is not yet
// in place, so Enter saves it and reviews it.
func TestSetupRerunSavesAFolderFoundSinceTheLastSetup(t *testing.T) {
	proposed := twoAgents()
	proposed.Saved = true
	before := proposed
	before.Plan = savedOnly(proposed.Plan, map[string][]string{"claude": {"/h/.claude"}})

	require.Len(t, before.Plan.Selected(), 1, "what is in place")
	require.Len(t, proposed.Plan.Selected(), 2, "what setup proposes")
	require.False(t, proposed.same(before), "Enter would take the nothing-changed path")
	require.True(t, reviewDue(proposed, before, false), "the new folder is not reviewed")
	p := newSetupProgram(context.Background(), nil, proposed, before, nil)
	require.Contains(t, ansi.Strip(p.View()), "Start a review in the background")
}

func TestReviewDueOnARerun(t *testing.T) {
	both := twoAgents()
	both.Saved = true
	one := both
	one.Plan = savedOnly(both.Plan, map[string][]string{"claude": {"/h/.claude"}})
	off := func(c setupChoices) setupChoices { c.Reviews = false; return c }
	tests := []struct {
		name      string
		c, before setupChoices
		want      bool
	}{
		{"a folder added with automatic reviews on", both, one, true},
		{"a folder added with automatic reviews off", off(both), off(one), false},
		{"a folder removed", one, both, false},
		{"a folder removed and automatic reviews turned off", off(one), both, false},
		{"automatic reviews turned on", both, off(both), true},
		{"nothing changed", both, both, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, reviewDue(tt.c, tt.before, false))
		})
	}
}

// A choice from a stopped setup is carried over only where nothing changed
// after the stop, and never turns telemetry back on.
func TestStoppedSetupKeepsWhatChangedAfterTheStop(t *testing.T) {
	now := twoAgents()
	now.Plugin, now.PluginIn, now.Reviews, now.Telemetry = false, nil, false, false
	record := &stoppedSetup{
		FirstRun: true, Plugin: true, Reviews: true, Telemetry: true, Every: time.Hour,
		Selected: []stoppedLocation{{Source: "claude", Root: "/h/.claude"}},
		Was:      stoppedWas{Telemetry: true},
	}
	c := record.resume(now)
	assert.True(t, c.Plugin, "the plugin was not in place then or now, so the choice stands")
	assert.True(t, c.Reviews, "automatic reviews were off then and now, so the choice stands")
	assert.False(t, c.Telemetry, "telemetry was turned off after the stop")
	assert.Equal(t, time.Hour, c.Every)

	record.Was.Reviews = true
	assert.False(t, record.resume(now).Reviews, "automatic reviews were turned off after the stop")
}

func TestShellWord(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX quoting")
	}
	tests := []struct{ in, want string }{
		{"/Users/jo/.claude", "/Users/jo/.claude"},
		{"/Users/Jo Smith/dram", "'/Users/Jo Smith/dram'"},
		{"/tmp/a&b;c", "'/tmp/a&b;c'"},
		{"/tmp/$HOME`id`", "'/tmp/$HOME`id`'"},
		{"/tmp/it's", `'/tmp/it'\''s'`},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, shellWord(tt.in))
	}
}

func TestSetupEndingSaysToRestartClaudeCode(t *testing.T) {
	for _, saved := range []bool{false, true} {
		assert.Contains(t, ansi.Strip(setupEnding(saved, true, !saved, true, 76)), "restart it to load the Dram plugin")
		assert.NotContains(t, ansi.Strip(setupEnding(saved, true, !saved, false, 76)), "restart")
	}
}

// With no telemetry answer saved, nothing is sent, so a rerun shows telemetry
// as off and saves nothing until the person turns it on.
func TestSetupRerunShowsUnansweredTelemetryAsOff(t *testing.T) {
	m := newSetupMachine(t, 'c', 'q')
	mustExecute(t, m.state, "setup", "--yes")
	editChoices = func(c *setupChoices) error {
		require.True(t, c.Saved, "not a rerun: %+v", c)
		require.False(t, c.Telemetry, "unanswered telemetry shown as on: %+v", c)
		require.Contains(t, turnedOff(*c), "telemetry")
		return nil
	}
	mustExecute(t, m.state, "setup")
}

// The terminal draws only the last lines of a screen taller than the window,
// so a summary that doesn't fit gives each agent one row and keeps its top.
func TestSetupSummaryFoldsProfilesInAShortWindow(t *testing.T) {
	c := twoAgents()
	claude := &c.Plan.Agents[0]
	for _, root := range []string{"/h/.claude-work", "/h/.claude-client"} {
		claude.Locations = append(claude.Locations, sessions.LocationActivity{Source: "claude", Root: root, Files: 9, Recent: 9})
		claude.Selected[root] = root == "/h/.claude-work"
	}
	c.Logins = map[string]string{"/h/.claude": "pat@home.example", "/h/.claude-work": "pat@work.example", "/h/.claude-client": "pat@client.example"}
	c.Reviews = false
	p := newSetupProgram(context.Background(), nil, c, c, nil)

	p.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	tall := ansi.Strip(p.View())
	require.Contains(t, tall, "pat@client.example", "a window with room lost the profiles:\n%s", tall)
	require.NotContains(t, tall, "profiles)                ")

	p.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	short := ansi.Strip(p.View())
	require.Less(t, strings.Count(short, "\n")+1, 24, "still taller than the window:\n%s", short)
	require.Contains(t, short, "Sessions to review")
	require.Contains(t, short, "Claude Code (2 of 3 profiles)")
	require.Contains(t, short, "221 sessions")
	require.NotContains(t, short, "pat@client.example")
}

// A dram that came without the plugin's files has none to add, so the screen
// doesn't offer it or call it switched off, and says where to get it.
func TestSetupScreenWithoutAPluginToAdd(t *testing.T) {
	c := twoAgents()
	c.Plugin, c.NoBundle = false, true
	got := screenText(c)
	assert.NotContains(t, got, "Install the Dram plugin")
	assert.NotContains(t, got, "the Claude Code plugin\n")
	assert.Contains(t, got, "came without the Claude Code plugin")
	assert.Contains(t, got, "make install")
	assert.Contains(t, got, "dram recommendations")
}
