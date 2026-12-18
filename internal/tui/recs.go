// Package tui browses a list of recommendations on an alternate screen: the
// items above, the one under the cursor rendered below.
package tui

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
)

// Actions are what the browser can do to an item. The caller supplies them,
// so the browser reads no settings or state of its own.
type Actions struct {
	// Mark dismisses or fixes an item and returns it as now saved.
	Mark func(propose.Rec, string) (propose.Rec, error)
	// Targets are the sessions an item's fix can go to, its own account
	// first. The error says why it can't be sent.
	Targets func(propose.Rec) ([]agent.Launch, error)
	// Start marks the item in progress and returns the agent's process and
	// a func that puts the earlier status back.
	Start func(propose.Rec, agent.Launch) (*exec.Cmd, func() error, error)
	// KeepActed keeps a dismissed item listed, for a list of every status.
	KeepActed bool
}

// mode is what the keys act on: the list, the agent picker or the confirm.
type mode int

// recs is the browser's state: the items, where the cursor is, and the pane
// the item under it is drawn in.
type recs struct {
	items  []propose.Rec
	cursor int
	// title is the line above the list: what the run read, where a run
	// opened the browser.
	title string
	// top is the first item drawn, so a cursor past listRows scrolls.
	top      int
	pane     viewport.Model
	width    int
	height   int
	ready    bool
	quitting bool
	act      Actions
	mode     mode
	targets  []agent.Launch
	pick     int
	// note is the outcome of the last action, shown in place of the footer
	// until the next key.
	note string
	// emptied is set when the last item was dismissed.
	emptied bool
}

// sent is what an agent's session returned, for the item at i whose status
// was prev before it was sent.
type sent struct {
	i          int
	prev, name string
	undo       func() error
	err        error
}

// listRows is how many items the list shows before it scrolls, leaving the
// rest of the screen to the item under the cursor.
const listRows = 8

const (
	browsing mode = iota
	picking
	confirming
	dismissing
)

// Browse shows the list on an alternate screen until the person quits. A
// list with nothing in it is left to the caller to say so.
func Browse(out io.Writer, in io.Reader, l propose.List, title string, act Actions) error {
	if len(l.Items) == 0 {
		return nil
	}
	m := &recs{items: l.Items, title: title, act: act}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithOutput(out), tea.WithInput(in))
	if _, err := p.Run(); err != nil {
		return err
	}
	if m.emptied {
		_, err := fmt.Fprintln(out, "Nothing left open.")
		return err
	}
	return nil
}

func (m *recs) Init() tea.Cmd { return nil }

func (m *recs) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyMsg:
		return m, m.key(msg)
	case sent:
		m.finish(msg)
		return m, nil
	}
	var cmd tea.Cmd
	m.pane, cmd = m.pane.Update(msg)
	return m, cmd
}

// key moves the cursor, scrolls the pane, acts on the item, or quits. Up
// and down move the list; the pane's own keys scroll what is too long to fit.
func (m *recs) key(msg tea.KeyMsg) tea.Cmd {
	m.note = ""
	if msg.String() == "ctrl+c" {
		m.quitting = true
		return tea.Quit
	}
	switch m.mode {
	case picking:
		return m.pickKey(msg)
	case confirming:
		return m.confirmKey(msg)
	case dismissing:
		m.mode = browsing
		if msg.String() == "y" {
			return m.mark(status.Dismissed)
		}
		return nil
	}
	switch msg.String() {
	case "q", "esc":
		m.quitting = true
		return tea.Quit
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "home", "g":
		m.moveTo(0)
	case "end", "G":
		m.moveTo(len(m.items) - 1)
	case "d":
		// Before the first layout the item hasn't been drawn, so it hasn't been read.
		if m.ready && m.act.Mark != nil {
			m.mode = dismissing
		}
	case "f":
		m.send()
	case "s":
		return m.mark(status.Snoozed)
	case "x":
		return m.mark(status.Fixed)
	default:
		var cmd tea.Cmd
		m.pane, cmd = m.pane.Update(msg)
		return cmd
	}
	return nil
}

// pickKey moves through the agents, or chooses one to confirm.
func (m *recs) pickKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "up", "k":
		m.pick = max(m.pick-1, 0)
	case "down", "j":
		m.pick = min(m.pick+1, len(m.targets)-1)
	case "enter":
		m.mode = confirming
	case "q", "esc", "n":
		m.back()
		return nil
	}
	m.drawAction()
	return nil
}

// confirmKey sends on y alone; Enter never does. The pane's keys scroll the
// prompt.
func (m *recs) confirmKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "y":
		if !m.pane.AtBottom() {
			m.note = "Scroll to the end of the prompt before sending."
			return nil
		}
		return m.start()
	case "q", "esc", "n":
		m.back()
		return nil
	}
	var cmd tea.Cmd
	m.pane, cmd = m.pane.Update(msg)
	return cmd
}

// mark dismisses, snoozes or fixes the item under the cursor. In a list of open
// items it leaves the list, and the browser closes when none are left.
func (m *recs) mark(want string) tea.Cmd {
	// Before the first layout the item hasn't been drawn, so it hasn't been read.
	if !m.ready || m.act.Mark == nil {
		return nil
	}
	one, err := m.act.Mark(m.items[m.cursor], want)
	if err != nil {
		m.note = err.Error()
		return nil
	}
	m.note = "Marked " + one.Ref() + " " + want + "; restore brings it back."
	if want == status.Snoozed {
		m.note = "Snoozed " + one.Ref() + " for 7 days; restore brings it back sooner."
	}
	if m.act.KeepActed {
		m.items[m.cursor] = one
		m.show()
		return nil
	}
	m.items = slices.Delete(m.items, m.cursor, m.cursor+1)
	if len(m.items) == 0 {
		m.emptied, m.quitting = true, true
		return tea.Quit
	}
	m.cursor = min(m.cursor, len(m.items)-1)
	m.top = min(m.top, m.cursor)
	m.resize(m.width, m.height)
	return nil
}

// send finds where the item's fix can go: straight to the confirm with one
// agent, else to the picker.
func (m *recs) send() {
	// Before the first layout the confirm can't be drawn, so it can't be read.
	if !m.ready || m.act.Targets == nil || m.act.Start == nil {
		return
	}
	targets, err := m.act.Targets(m.items[m.cursor])
	if err != nil {
		m.note = "Can't send: " + err.Error()
		return
	}
	m.targets, m.pick, m.mode = targets, 0, picking
	if len(targets) == 1 {
		m.mode = confirming
	}
	m.drawAction()
}

// start marks the item in progress and hands the terminal to the agent.
func (m *recs) start() tea.Cmd {
	target, one, i := m.targets[m.pick], m.items[m.cursor], m.cursor
	m.back()
	cmd, undo, err := m.act.Start(one, target)
	if err != nil {
		m.note = "Can't send: " + err.Error()
		return nil
	}
	m.items[i].Status = status.InProgress
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return sent{i: i, prev: one.Status, name: target.Agent, undo: undo, err: err}
	})
}

// finish reports how the agent's session ended. One that exited cleanly is
// left in progress. One that failed, whether at start or on a usage error,
// can't be told from a session that ran, so its earlier status is put back.
func (m *recs) finish(s sent) {
	if s.err == nil {
		m.note = "Sent to " + s.name + "; marked in progress. Press x once the fix works."
		m.show()
		return
	}
	var exit *exec.ExitError
	if errors.As(s.err, &exit) {
		m.note = s.name + " failed: " + s.err.Error() + "; left as it was. If it made the change, recs fix marks it in progress"
	} else {
		m.note = "Couldn't start " + s.name + ": " + s.err.Error()
	}
	if err := s.undo(); err != nil {
		m.note += "; it is still marked in progress: " + err.Error()
	} else {
		m.items[s.i].Status = s.prev
	}
	m.show()
}

// back leaves the picker or the confirm for the list.
func (m *recs) back() {
	m.mode, m.targets, m.pick = browsing, nil, 0
	m.show()
}

// drawAction draws the picker or the confirm into the pane.
func (m *recs) drawAction() {
	if !m.ready {
		return
	}
	if m.mode == picking {
		m.pane.SetContent(m.picker())
	} else {
		m.pane.SetContent(m.confirm())
	}
	m.pane.GotoTop()
}

// picker lists the agents the fix can go to.
func (m *recs) picker() string {
	var b strings.Builder
	b.WriteString(ui.BoldBrand("Send to which agent?") + "\n\n")
	for i, t := range m.targets {
		mark := "  "
		if i == m.pick {
			mark = ui.Brand("▸ ")
		}
		b.WriteString(mark + t.Agent + ui.Muted(" "+visible(t.Label)+" "+visible(configDir(t))) + "\n")
	}
	return b.String()
}

// confirm is what the person sees before it goes: the agent, its config,
// where it starts, its saved arguments and the exact prompt, with control
// characters shown.
func (m *recs) confirm() string {
	t := m.targets[m.pick]
	var b strings.Builder
	b.WriteString(ui.BoldBrand("Send this prompt to "+t.Agent+"?") + "\n")
	b.WriteString(ui.Muted("account    ") + visible(t.Label) + "\n")
	b.WriteString(ui.Muted("config     ") + visible(configDir(t)) + "\n")
	b.WriteString(ui.Muted("directory  ") + visible(t.Dir) + "\n")
	if len(t.Config.Args) > 0 {
		b.WriteString(ui.Muted("arguments  ") + visible(strings.Join(t.Config.Args, " ")) + "\n")
	}
	b.WriteString(ui.Muted("It starts in its own approval mode; your allow rules and hooks still apply.") + "\n")
	b.WriteString(ui.Muted(strings.Repeat("─", max(1, m.width))) + "\n")
	b.WriteString(ansi.Wrap(visible(agent.SentPrompt(m.items[m.cursor].Text[store.SlotFixPrompt])), max(20, m.width-2), "") + "\n")
	return b.String()
}

// configDir is where the agent reads its config, as the confirm shows it.
func configDir(t agent.Launch) string {
	if t.Config.ConfigDir != "" {
		return t.Config.ConfigDir
	}
	return "standard config"
}

// visible shows a prompt's control, format (bidi, zero-width) and line
// separator characters as escapes, so the confirm reads as the bytes sent.
func visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)) {
			fmt.Fprintf(&b, "\\u%04x", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (m *recs) move(by int) { m.moveTo(m.cursor + by) }

// moveTo puts the cursor on i, keeps it within the list, scrolls the list to
// hold it, and draws the item it landed on from the top.
func (m *recs) moveTo(i int) {
	i = min(max(i, 0), len(m.items)-1)
	if i == m.cursor && m.ready {
		return
	}
	m.cursor = i
	m.top = min(max(m.top, m.cursor-listRows+1), m.cursor)
	m.show()
}

// resize lays the screen out: the list and its frame above, the pane below.
func (m *recs) resize(width, height int) {
	m.width, m.height = width, height
	rows := min(listRows, len(m.items))
	// The list's rows, its title, rule and footer.
	paneHeight := max(3, height-rows-5)
	if m.ready {
		m.pane.Width, m.pane.Height = width, paneHeight
	} else {
		m.pane = viewport.New(width, paneHeight)
		// d dismisses and f sends, so they never scroll.
		m.pane.KeyMap.PageDown = key.NewBinding(key.WithKeys("pgdown", " "))
		m.pane.KeyMap.HalfPageDown = key.NewBinding(key.WithKeys("ctrl+d"))
		m.ready = true
	}
	m.show()
}

// show draws the item under the cursor into the pane, from its top.
func (m *recs) show() {
	if !m.ready {
		return
	}
	if m.mode != browsing {
		m.drawAction()
		return
	}
	m.pane.SetContent(m.detail(m.items[m.cursor]))
	m.pane.GotoTop()
}

func (m *recs) View() string {
	if m.quitting || !m.ready {
		return ""
	}
	var b strings.Builder
	if m.title != "" {
		b.WriteString(ui.Muted(ansi.Truncate(m.title, max(1, m.width), "…")) + "\n")
	}
	rows := min(listRows, len(m.items))
	for i := m.top; i < m.top+rows && i < len(m.items); i++ {
		b.WriteString(m.row(i) + "\n")
	}
	b.WriteString(ui.Muted(strings.Repeat("─", max(1, m.width))) + "\n")
	b.WriteString(m.pane.View() + "\n")
	b.WriteString(ui.Muted(m.footer()))
	return b.String()
}

// row is one list line: a marker for the cursor, the item's status, its name
// and its tag.
func (m *recs) row(i int) string {
	one := m.items[i]
	mark, name := "  ", one.Name
	if i == m.cursor {
		mark = ui.Brand("▸ ")
		name = ui.Bold(name)
	}
	tag := ""
	if one.Tag != "" {
		tag = ui.Muted(" " + one.Tag)
	}
	state := statusMark(one.Status)
	room := max(10, m.width-ansi.StringWidth(state)-ansi.StringWidth(tag)-4)
	return mark + state + " " + ansi.Truncate(name, room, "…") + tag
}

// statusMark is the item's lifecycle status in a column, so the list reads
// down it rather than along each line.
func statusMark(s string) string {
	switch s {
	case status.InProgress:
		return ui.MarkProgress()
	case status.Snoozed:
		return ui.MarkSkip()
	case status.Fixed:
		return ui.MarkPass()
	case status.Dismissed:
		return ui.MarkDismissed()
	}
	return ui.MarkPending()
}

func (m *recs) footer() string {
	if m.note != "" {
		return " " + ansi.Truncate(visible(m.note), max(1, m.width-2), "…")
	}
	switch m.mode {
	case picking:
		return " ↑↓ choose   enter next   esc cancel"
	case confirming:
		if !m.pane.AtBottom() {
			return fmt.Sprintf(" %3.f%% read; scroll to the end to send   n cancel   pgup/pgdn scroll", m.pane.ScrollPercent()*100)
		}
		return " y send   n cancel   pgup/pgdn scroll"
	case dismissing:
		return " " + ansi.Truncate("Dismiss "+visible(m.items[m.cursor].Name)+"?", max(1, m.width-30), "…") + "   y dismiss   any other key cancels"
	}
	return fmt.Sprintf(" %d of %d   ↑↓ move   pgup/pgdn scroll   f fix   s snooze   x done   d dismiss   q quit", m.cursor+1, len(m.items))
}

// detail is the item under the cursor: its name, what it saves, then its
// problem, change and advice as Markdown.
func (m *recs) detail(one propose.Rec) string {
	var b strings.Builder
	// One line each: visible keeps newlines, which would let a pack forge lines.
	b.WriteString(ui.BoldBrand(strings.Join(strings.Fields(visible(one.Name)), " ")) + "\n")
	if line := summary(one, time.Now()); line != "" {
		b.WriteString(ui.Muted(strings.Join(strings.Fields(visible(line)), " ")) + "\n")
	}
	if note := one.PackNote(); note != "" {
		b.WriteString(ui.Caution(strings.Join(strings.Fields(visible(note)), " ")) + "\n")
	}
	width := max(20, m.width-2)
	for _, part := range []struct{ label, body string }{
		{"problem", one.Text[store.SlotReport]},
		{"change", one.Text[store.SlotNextStep]},
		{"for that moment", one.Text[store.SlotAdvice]},
	} {
		if strings.TrimSpace(part.body) == "" {
			continue
		}
		b.WriteString("\n" + ui.Muted(part.label) + "\n")
		b.WriteString(Markdown(visible(part.body), width) + "\n")
	}
	b.WriteString("\n" + ui.Muted(visible(one.Ref())+" · "+config.CommandName+" recs show "+visible(one.Ref())+" has the sessions") + "\n")
	return b.String()
}

// summary is the item's one-line evidence and savings, where it has them,
// and when a snoozed item is back.
func summary(one propose.Rec, now time.Time) string {
	parts := []string{}
	if one.Status == status.Snoozed && one.SnoozedUntil != nil {
		parts = append(parts, text.BackIn(*one.SnoozedUntil, now))
	}
	if s := one.Text[store.SlotSummary]; s != "" {
		parts = append(parts, s)
	}
	if one.Savings != nil {
		if n := one.Savings.MinutesPerMonth; n != nil {
			parts = append(parts, fmt.Sprintf("%d min/mo", *n))
		}
		if v := one.Savings.USDPerMonth; v != nil {
			parts = append(parts, "$"+v.StringFixed(2)+"/mo")
		}
	}
	return strings.Join(parts, " "+ui.GlyphSeparator+" ")
}
