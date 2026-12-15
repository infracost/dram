package ui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// activeProgram is the running spinner. A nested RunWithSpinnerErr runs under
// it instead of starting a second one on stderr.
var (
	activeProgramMu sync.Mutex
	activeProgram   *tea.Program
)

// programWriter prints through a Program so lines appear above the spinner
// instead of being overwritten by it.
type programWriter struct {
	p *tea.Program
}

func (w programWriter) Write(b []byte) (int, error) {
	// Println adds a newline, and blank writes would push the spinner down.
	if s := strings.TrimRight(string(b), "\n"); strings.TrimSpace(s) != "" {
		w.p.Println(s)
	}
	return len(b), nil
}

var spinnerStyle = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: hexBrandLight, Dark: hexBrandDark})

// isTTY reports whether stderr is a terminal.
func isTTY() bool { return isTerminal(os.Stderr) }

type errMsg struct{ err error }

// titleMsg replaces the running spinner's title.
type titleMsg string

// SetSpinnerTitle changes the text beside the active spinner, for progress
// that should update in place. It reports false when no spinner is running,
// so callers can print the progress some other way.
func SetSpinnerTitle(title string) bool {
	activeProgramMu.Lock()
	p := activeProgram
	activeProgramMu.Unlock()
	if p == nil {
		return false
	}
	p.Send(titleMsg(title))
	return true
}

type spinnerModel struct {
	spinner spinner.Model
	title   string
	action  func(context.Context) error
	ctx     context.Context
	err     error
	done    bool
}

func (m spinnerModel) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.runAction())
}

func (m spinnerModel) runAction() tea.Cmd {
	return func() tea.Msg {
		return errMsg{err: m.action(m.ctx)}
	}
}

func (m spinnerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case errMsg:
		m.err = msg.err
		m.done = true
		return m, tea.Quit
	case titleMsg:
		m.title = string(msg)
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			m.err = fmt.Errorf("interrupted")
			return m, tea.Quit
		}
	}

	var cmd tea.Cmd
	m.spinner, cmd = m.spinner.Update(msg)
	return m, cmd
}

func (m spinnerModel) View() string {
	if m.done {
		return ""
	}
	return "  " + m.spinner.View() + " " + m.title + "\n"
}

// RunWithSpinnerErr runs action with a spinner and title on stderr, and
// returns its error. Without a terminal it runs action with no spinner.
func RunWithSpinnerErr(ctx context.Context, title string, action func(context.Context) error) error {
	if !isTTY() {
		return action(ctx)
	}

	activeProgramMu.Lock()
	parent := activeProgram
	activeProgramMu.Unlock()
	if parent != nil {
		return action(ctx)
	}

	s := spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(spinnerStyle))

	m := spinnerModel{
		spinner: s,
		title:   title,
		action:  action,
		ctx:     ctx,
	}

	p := tea.NewProgram(m,
		tea.WithOutput(os.Stderr),
		tea.WithInput(&bytes.Buffer{}),
		tea.WithoutSignalHandler(),
	)

	restore := CaptureOutput(programWriter{p: p})
	defer restore()

	activeProgramMu.Lock()
	activeProgram = p
	activeProgramMu.Unlock()
	defer func() {
		activeProgramMu.Lock()
		activeProgram = nil
		activeProgramMu.Unlock()
	}()

	finalModel, err := p.Run()
	if err != nil {
		return fmt.Errorf("spinner error: %w", err)
	}

	if fm, ok := finalModel.(spinnerModel); ok && fm.err != nil {
		return fm.err
	}

	return nil
}
