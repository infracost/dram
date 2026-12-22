package cmds

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/ui"
)

// setupView is which of setup's views is on screen.
type setupView int

const (
	// viewSummary shows what Dram will do and waits for Enter.
	viewSummary setupView = iota
	// viewEditor is the settings one step away, behind "c".
	viewEditor
	// viewApplying carries out the choices, one step at a time.
	viewApplying
)

// setupStep is one thing setup does after Enter. It reports through the ui
// package, and the program shows what it printed once it finishes.
type setupStep struct {
	label string
	// undone says what didn't happen, for a step setup was stopped before.
	undone string
	// done is the line for a step that finished without printing one, shown
	// only when setup was stopped and the person needs to know it happened.
	done string
	// atomic marks a step that runs to its end once started, so a stop takes
	// effect after it.
	atomic bool
	// skip is asked just before the step would start, since an earlier step
	// can make it unnecessary.
	skip func() bool
	run  func(ctx context.Context) error
}

type stepDoneMsg struct {
	said string
	err  error
}

// setupProgram is interactive setup from the summary to the last step, as one
// Bubble Tea program. It stays inline so the result remains in the terminal's
// history, and it draws nothing once finished: runSetup prints `said`.
type setupProgram struct {
	ctx             context.Context
	g               *globals
	choices, before setupChoices
	agents          []agent.Presence

	view          setupView
	width, height int
	editor        *setupEditor
	spinner       spinner.Model

	steps []setupStep
	step  int
	// out is what each finished step printed, by step. pending marks the
	// steps expected to run, to list them before their turn, and ran those
	// that finished.
	out          []string
	pending, ran []bool
	// started is when the step now running began, for the seconds beside it.
	started time.Time
	// framed is false when there is nothing to show but one line.
	framed bool
	// ending follows the steps' own lines once they are done.
	ending func(width int) string

	// cancel ends the step now running. stopping is set from Ctrl+C until
	// that step returns, and interrupted is the step it cut short, or -1.
	cancel      context.CancelFunc
	stopping    bool
	interrupted int
	// stopped is set once setup has ended partway.
	stopped bool
	// completed is set once every step has run.
	completed bool

	// said is everything setup has to leave on screen when it ends.
	said     string
	err      error
	finished bool
}

// newSetupProgram starts from choices, the ones on screen, and before, what is
// in place now. They differ only when an earlier setup was stopped partway.
func newSetupProgram(ctx context.Context, g *globals, choices, before setupChoices, agents []agent.Presence) *setupProgram {
	before.Plan = clonePlan(before.Plan)
	dots := spinner.New(spinner.WithSpinner(spinner.MiniDot))
	dots.Style = lipgloss.NewStyle().Foreground(lipgloss.Color(ui.AccentHex()))
	return &setupProgram{ctx: ctx, g: g, choices: choices, before: before, agents: agents, width: setupWidth(), height: 24, spinner: dots, interrupted: -1}
}

func (m *setupProgram) Init() tea.Cmd { return nil }

func (m *setupProgram) finish(said string) (tea.Model, tea.Cmd) {
	m.said += said
	m.finished = true
	return m, tea.Quit
}

const nothingChanged = "\n  Nothing changed.\n"

// setupCommandLine is the command that runs setup again: by name when the
// shell can find dram, else by the path of this executable. The install
// script starts setup before its folder is on PATH.
var setupCommandLine = func() string {
	if _, err := exec.LookPath(config.CommandName); err != nil {
		if self, err := os.Executable(); err == nil {
			return shellWord(fsutil.Tilde(self)) + " setup"
		}
	}
	return config.CommandName + " setup"
}

// unchanged is what setup says when the person leaves without confirming. On
// a first run it says how to come back, since the install script may have
// started this setup for them.
func (m *setupProgram) unchanged() string {
	if m.before.Saved {
		return nothingChanged
	}
	return "\n  Nothing changed. Set up Dram later with " + ui.Code(setupCommandLine()) + ".\n"
}

// shown is the choices as the screen draws them.
func (m *setupProgram) shown() setupChoices {
	c := m.choices
	c.ReviewDue = c.Saved && reviewDue(c, m.before, false)
	return c
}

func (m *setupProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = max(16, min(size.Width-4, 104)), size.Height
	}
	key, isKey := msg.(tea.KeyMsg)
	interrupt := isKey && key.Type == tea.KeyCtrlC
	switch m.view {
	case viewEditor:
		if interrupt {
			return m.finish(m.unchanged())
		}
		_, cmd := m.editor.Update(msg)
		if m.editor.done {
			m.editor.commit()
			m.editor, m.view = nil, viewSummary
			return m, nil
		}
		return m, cmd
	case viewApplying:
		switch msg := msg.(type) {
		case spinner.TickMsg:
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		case stepDoneMsg:
			return m.stepDone(msg)
		}
		if interrupt && !m.stopping {
			m.stopping = true
			m.cancel()
		}
		return m, nil
	}
	if !isKey {
		return m, nil
	}
	switch {
	case key.Type == tea.KeyEnter:
		if m.choices.Saved && m.choices.same(m.before) {
			restart := false
			m.steps = []setupStep{{label: "Checking what is installed", run: func(ctx context.Context) error { restart = refreshSetup(ctx, m.choices); return nil }}}
			// The check can add or update the plugin; "Nothing changed" is
			// for when it did neither.
			m.ending = func(width int) string {
				warning := clearStopped(m.g.stateDir().Path)
				switch {
				case restart:
					return warning + "\n" + wrapped(restartLine, 2, width) + "\n\n"
				case m.out[0] != "":
					return warning + "\n"
				}
				return warning + nothingChanged
			}
		} else {
			// The record is written before the first step, so a setup that
			// is killed or loses its terminal is finished by the next one
			// like one stopped with Ctrl+C. The ending deletes it.
			if err := saveStopped(m.g.stateDir().Path, m.choices, m.before); err != nil {
				m.err = err
				return m.finish("")
			}
			m.steps, m.ending = applySteps(m.g, m.choices, m.before, m.agents)
			m.framed = true
		}
		m.out, m.pending, m.ran = make([]string, len(m.steps)), make([]bool, len(m.steps)), make([]bool, len(m.steps))
		for i, step := range m.steps {
			m.pending[i] = step.skip == nil || !step.skip()
		}
		m.view = viewApplying
		model, cmd := m.nextStep()
		return model, tea.Batch(cmd, m.spinner.Tick)
	case key.String() == "c":
		// Tests change the choices directly in place of the form.
		if editChoices != nil {
			if err := editChoices(&m.choices); err != nil {
				m.err = err
				return m.finish("")
			}
			return m, nil
		}
		m.editor = newSetupEditor(&m.choices)
		m.editor.width, m.editor.height = m.width, m.height
		m.view = viewEditor
	case key.Type == tea.KeyEsc || interrupt || key.String() == "q":
		return m.finish(m.unchanged())
	}
	return m, nil
}

// stepDone records the step that just returned and starts the next, or ends
// setup where Ctrl+C asked it to.
func (m *setupProgram) stepDone(msg stepDoneMsg) (tea.Model, tea.Cmd) {
	step := m.steps[m.step]
	if m.stopping && !step.atomic {
		// What a cut-short step printed is about being cut short, which the
		// stopped screen says itself.
		m.interrupted = m.step
		return m.stop()
	}
	m.out[m.step], m.ran[m.step] = msg.said, true
	if msg.err != nil {
		m.err = msg.err
		return m.finish("")
	}
	m.step++
	if m.stopping {
		return m.stop()
	}
	return m.nextStep()
}

// stop ends setup partway. It keeps the choices the person confirmed, so
// running setup again starts from them.
func (m *setupProgram) stop() (tea.Model, tea.Cmd) {
	left := slices.ContainsFunc(m.steps[min(m.step, len(m.steps)):], func(s setupStep) bool { return s.skip == nil || !s.skip() })
	if m.interrupted < 0 && !left {
		return m.nextStep()
	}
	m.stopped = true
	// Only choices that differ from what is in place need keeping; a stopped
	// check of what is installed has none.
	if m.framed {
		if err := saveStopped(m.g.stateDir().Path, m.choices, m.before); err != nil {
			m.err = err
			return m.finish("")
		}
	}
	m.err = ErrReported
	return m.finish(m.progress() + "\n  Run " + ui.Code(setupCommandLine()) + " to finish.\n\n")
}

// nextStep starts the first step from m.step on that has work to do, or ends
// setup when none is left.
func (m *setupProgram) nextStep() (tea.Model, tea.Cmd) {
	for ; m.step < len(m.steps); m.step++ {
		if skip := m.steps[m.step].skip; skip == nil || !skip() {
			run := m.steps[m.step].run
			m.started = time.Now()
			ctx, cancel := context.WithCancel(m.ctx)
			m.cancel = cancel
			return m, func() tea.Msg {
				defer cancel()
				var said bytes.Buffer
				restore := ui.CaptureOutput(&said)
				restoreConfig := config.CaptureMessages(ui.Warn)
				err := run(ctx)
				restoreConfig()
				restore()
				return stepDoneMsg{said: said.String(), err: err}
			}
		}
	}
	m.completed = true
	return m.finish(m.progress() + m.ending(m.width))
}

// lowerFirst is s with its first letter in lower case, to follow other words.
func lowerFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[size:]
}

// fits reports whether the terminal can show all of view. It draws only as
// many of a view's last lines as the window is tall, so the top of a taller
// one is never seen.
func (m *setupProgram) fits(view string) bool {
	return strings.Count(view, "\n")+1 < m.height
}

// progress is setup under way, done or stopped: the sections with each step's
// result where the plan was, or, with nothing to frame, the results alone.
func (m *setupProgram) progress() string { return m.progressRows(false) }

// progressRows is progress with each agent's profiles in one row when folded.
func (m *setupProgram) progressRows(folded bool) string {
	var rows []string
	for i, step := range m.steps {
		switch {
		case i == m.interrupted:
			rows = append(rows, ui.MarkWarn()+"  Stopped while "+lowerFirst(step.label))
		case i < m.step || (i == m.step && m.out[i] != ""):
			said := m.out[i]
			if said == "" && m.ran[i] && m.stopped && step.done != "" {
				said = ui.MarkPass() + "  " + step.done
			}
			for _, line := range strings.Split(strings.TrimRight(said, "\n"), "\n") {
				if line != "" {
					rows = append(rows, strings.TrimPrefix(line, "  "))
				}
			}
		case m.stopped:
			if skip := step.skip; skip == nil || !skip() {
				rows = append(rows, ui.MarkSkip()+"  "+ui.Muted(step.undone))
			}
		case i == m.step:
			row := m.spinner.View() + "  " + step.label
			if s := int(time.Since(m.started).Seconds()); s > 0 {
				row = setupPair(row, ui.Muted(strconv.Itoa(s)+"s"), contentWidth(m.width))
			}
			rows = append(rows, row)
		case m.pending[i]:
			rows = append(rows, ui.MarkSkip()+"  "+ui.Muted(step.label))
		}
	}
	if !m.framed {
		if len(rows) == 0 {
			return ""
		}
		return "\n  " + strings.Join(rows, "\n  ") + "\n"
	}
	layout := summaryLayout(m.shown(), m.width)
	layout.rows = agentRows(m.shown(), folded)
	layout.title, layout.progress = "Setting up", rows
	switch {
	case m.stopped:
		layout.title = "Setup stopped"
	case m.step >= len(m.steps):
		layout.title = "Set up"
	}
	return "\n" + inset(layout.sections(), 2) + "\n"
}

func (m *setupProgram) View() string {
	if m.finished {
		return ""
	}
	switch m.view {
	case viewEditor:
		return m.editor.View()
	case viewApplying:
		view := strings.TrimSuffix(m.progress(), "\n")
		if !m.fits(view) {
			view = strings.TrimSuffix(m.progressRows(true), "\n")
		}
		return view
	}
	layout := summaryLayout(m.shown(), m.width)
	view := strings.TrimSuffix(layout.render(), "\n")
	if !m.fits(view) {
		// A row for each profile makes the summary taller than the window,
		// so each agent gets one row.
		layout.rows = agentRows(m.shown(), true)
		view = strings.TrimSuffix(layout.render(), "\n")
	}
	return view
}

// runProgram runs setup's program on the terminal; tests replace it to feed
// keys without one. Bubble Tea opens the terminal itself when stdin isn't one,
// as from the install script. tea.WithInputTTY would open it every time, and on
// Windows closing that second handle blocks until the next key press.
var runProgram = func(m *setupProgram) error {
	_, err := tea.NewProgram(m, tea.WithContext(m.ctx), tea.WithOutput(os.Stderr)).Run()
	if err != nil && m.ctx.Err() != nil {
		return errSetupCancelled
	}
	if errors.Is(err, tea.ErrInterrupted) {
		return errSetupCancelled
	}
	return err
}
