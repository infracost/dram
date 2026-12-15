package cmds

import (
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
)

// A single cursor moves through both groups. Changes stay in the editor
// until Enter returns them to the setup summary.
type setupOption struct {
	label, detail string
	// where follows an agent's name in plain weight: a profile's login and
	// folder. end sits at the row's right edge: its session count.
	where, end string
	on         bool
	apply      func(bool)
}

type setupEditor struct {
	rows                     []setupOption
	agents, review, interval int
	intervals                []time.Duration
	cursor                   int
	width, height            int
	done, accepted           bool
}

func newSetupEditor(c *setupChoices) *setupEditor {
	m := &setupEditor{width: setupWidth(), height: 24}
	for _, a := range c.Plan.Agents {
		if !a.Usable() {
			continue
		}
		shown := shownLocations(a)
		for _, l := range shown {
			where := ""
			if len(shown) > 1 {
				where = fsutil.Tilde(l.Root)
				if login := c.Logins[l.Root]; login != "" {
					where = login + "  " + where
				}
			}
			m.rows = append(m.rows, setupOption{
				label: render.AgentName(a.Presence.Agent), where: where, end: text.Plural(l.Recent, "session"), on: a.Selected[l.Root],
				apply: func(on bool) { a.Selected[l.Root] = on },
			})
		}
	}
	m.agents = len(m.rows)
	add := func(label, detail string, value *bool) {
		m.rows = append(m.rows, setupOption{
			label: label, detail: detail, on: *value,
			apply: func(on bool) { *value = on },
		})
	}
	if c.claude() != nil {
		label := "Install the Dram plugin in Claude Code"
		if c.Saved && c.Plugin {
			label = "Use the Dram plugin in Claude Code"
		}
		add(label,
			"See your budget after each response. Open /dram for recommendations.", &c.Plugin)
	}
	m.review = len(m.rows)
	m.intervals = []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour}
	if !slices.Contains(m.intervals, c.Every) {
		m.intervals = append(m.intervals, c.Every)
		slices.Sort(m.intervals)
	}
	m.interval = slices.Index(m.intervals, c.Every)
	m.rows = append(m.rows, setupOption{
		label: "Review new sessions automatically", on: c.Reviews,
		apply: func(on bool) {
			c.Reviews = on
			if on {
				c.Every = m.intervals[m.interval]
			}
		},
	})
	if c.TelemetryEnv == "" {
		add("Send telemetry to Infracost",
			"Includes agent names, review times and token counts. Excludes prompts, code, paths, repo names and spending.", &c.Telemetry)
	}
	return m
}

// commit writes the edits back to the choices if the person accepted them.
func (m *setupEditor) commit() {
	if !m.accepted {
		return
	}
	for _, row := range m.rows {
		row.apply(row.on)
	}
}

func (m *setupEditor) Init() tea.Cmd { return nil }

func (m *setupEditor) hasAgent() bool {
	for _, row := range m.rows[:m.agents] {
		if row.on {
			return true
		}
	}
	return false
}

var editorKeys = huh.NewDefaultKeyMap().MultiSelect

func (m *setupEditor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(16, min(104, msg.Width-4))
		m.height = msg.Height
	case tea.KeyMsg:
		switch {
		case key.Matches(msg, editorKeys.Up, editorKeys.Prev):
			m.cursor = (m.cursor + len(m.rows) - 1) % len(m.rows)
		case key.Matches(msg, editorKeys.Down), msg.Type == tea.KeyTab:
			m.cursor = (m.cursor + 1) % len(m.rows)
		case m.cursor == m.review && m.rows[m.review].on && (msg.Type == tea.KeyLeft || msg.Type == tea.KeyRight):
			step := 1
			if msg.Type == tea.KeyLeft {
				step = -1
			}
			m.interval = (m.interval + step + len(m.intervals)) % len(m.intervals)
		case key.Matches(msg, editorKeys.Toggle):
			m.rows[m.cursor].on = !m.rows[m.cursor].on
		case key.Matches(msg, editorKeys.GotoTop):
			m.cursor = 0
		case key.Matches(msg, editorKeys.GotoBottom):
			m.cursor = len(m.rows) - 1
		case msg.Type == tea.KeyEnter:
			if !m.hasAgent() {
				m.cursor = 0
				break
			}
			m.accepted, m.done = true, true
			return m, nil
		case msg.Type == tea.KeyEsc || msg.Type == tea.KeyCtrlC || msg.String() == "q":
			m.done = true
			return m, nil
		}
	}
	return m, nil
}

// rowPaint styles the pieces of one row. The focused row's pieces carry the
// band behind them, so the tint runs unbroken across the row.
type rowPaint struct {
	plain, bold, muted, chosen func(...string) string
}

func paintFor(focused bool) rowPaint {
	one := func(f func(string) string) func(...string) string {
		return func(s ...string) string { return f(strings.Join(s, "")) }
	}
	if !ui.ColorEnabled() {
		return rowPaint{plain: one(func(s string) string { return s }), bold: one(ui.Bold), muted: one(ui.Muted),
			chosen: one(func(s string) string { return "[" + s + "]" })}
	}
	base := lipgloss.NewStyle()
	if focused {
		base = base.Background(lipgloss.Color(ui.BandHex()))
	}
	return rowPaint{
		plain:  base.Render,
		bold:   base.Bold(true).Render,
		muted:  base.Foreground(lipgloss.Color(ui.MutedHex())).Render,
		chosen: base.Bold(true).Reverse(true).Padding(0, 1).Render,
	}
}

// frequency is the switch under automatic reviews: every interval on one
// line with the chosen one reversed, and the keys that change it while the
// row has focus.
func (m *setupEditor) frequency(width int, focused bool) string {
	paint := paintFor(focused)
	if !m.rows[m.review].on {
		return paint.muted(ansi.Wrap("Start reviews yourself with "+config.CommandName+" run.", width, ""))
	}
	var choices []string
	for i, d := range m.intervals {
		label := "Every " + strings.TrimPrefix(everyPhrase(d), "every ")
		if i == m.interval {
			choices = append(choices, paint.chosen(label))
		} else {
			choices = append(choices, paint.muted(label))
		}
	}
	line := strings.Join(choices, paint.plain("  "))
	if lipgloss.Width(line) > width {
		line = choices[m.interval]
	}
	if !focused {
		return line
	}
	hint := paint.bold("← →") + paint.plain(" ") + paint.muted("Change frequency")
	if gap := width - lipgloss.Width(line) - lipgloss.Width(hint); gap >= 3 {
		return line + paint.plain(strings.Repeat(" ", gap)) + hint
	}
	return line + "\n" + hint
}

// optionLines are one option's rows at width w: its check box and label with
// anything for the right edge, then its explanation under the label.
func (m *setupEditor) optionLines(i, w int) []string {
	row, focused := m.rows[i], i == m.cursor
	paint := paintFor(focused)
	check := "[ ]"
	if row.on {
		check = "[✓]"
	}
	const indent = 5
	var lines []string
	// A row too narrow for the label beside the count gives the count a line
	// of its own, as the summary does.
	const leastLabel = 8
	end, room := row.end, w-indent-lipgloss.Width(row.end)-2
	stacked := end != "" && room < leastLabel
	if stacked {
		end, room = "", w-indent
	}
	label := strings.Split(ansi.Wrap(row.label, room, ""), "\n")
	var under []string
	if row.where != "" {
		under = strings.Split(ansi.Wrap(row.where, w-indent, ""), "\n")
	}
	for n, part := range label {
		line := paint.plain(strings.Repeat(" ", indent)) + paint.bold(part)
		if n == 0 {
			line = paint.plain(check+"  ") + paint.bold(part)
			// A profile's login and folder share the name's line when they fit.
			if len(label) == 1 && len(under) == 1 && lipgloss.Width(part)+2+lipgloss.Width(under[0]) <= room {
				line += paint.plain("  " + under[0])
				under = nil
			}
			if end != "" {
				line += paint.plain(strings.Repeat(" ", max(0, w-lipgloss.Width(line)-lipgloss.Width(end)))) + paint.plain(end)
			}
		}
		lines = append(lines, line)
	}
	if stacked {
		lines = append(lines, paint.plain(strings.Repeat(" ", max(0, w-lipgloss.Width(row.end))))+paint.plain(row.end))
	}
	for _, part := range under {
		lines = append(lines, paint.plain(strings.Repeat(" ", indent)+part))
	}
	var detail string
	if i == m.review {
		detail = m.frequency(w-indent, focused)
	} else if row.detail != "" {
		detail = ansi.Wrap(row.detail, w-indent, "")
	}
	if detail != "" {
		for _, part := range strings.Split(detail, "\n") {
			if i != m.review {
				part = paint.muted(part)
			}
			lines = append(lines, paint.plain(strings.Repeat(" ", indent))+part)
		}
	}
	// A focused row sits on a band from the gutter to the right edge, with
	// the accent marking its start.
	for n, line := range lines {
		gutter := "  "
		if focused {
			line += paint.plain(strings.Repeat(" ", max(0, w-lipgloss.Width(line))))
			gutter = ui.GlyphFocus + " "
			if ui.ColorEnabled() {
				band := lipgloss.NewStyle().Background(lipgloss.Color(ui.BandHex()))
				gutter = band.Foreground(lipgloss.Color(ui.AccentHex())).Render(ui.GlyphFocus) + band.Render(" ")
			}
		}
		lines[n] = gutter + line
	}
	return lines
}

func (m *setupEditor) View() string {
	if m.done {
		return ""
	}
	w := contentWidth(m.width)
	// The sections are the summary's, with a cursor. Each row brings its own
	// gutter, so the rest is set in by hand.
	var sessions, plan []string
	active := 0
	for i := range m.rows {
		lines := m.optionLines(i, w)
		if i < m.agents {
			if i == m.cursor {
				active = 2 + len(sessions)
			}
			sessions = append(sessions, lines...)
		} else {
			if i == m.cursor {
				active = 5 + len(sessions) + len(plan)
			}
			plan = append(plan, lines...)
		}
	}
	gutter := func(lines []string) []string {
		for i, line := range lines {
			lines[i] = "  " + line
		}
		return lines
	}
	head := func(title, aside string) []string {
		return gutter(strings.Split(ui.Ruled(w, ui.RuledSection{Title: title, Aside: aside}), "\n"))
	}
	body := append(head("Sessions to review", "Last 30 days"), sessions...)
	body = append(body, "")
	body = append(append(body, head("Dram will", "")...), plan...)
	if !m.hasAgent() {
		body = append(body, gutter(strings.Split(ui.Caution(ansi.Wrap("Select at least one agent to continue.", w, "")), "\n"))...)
	}
	help := strings.Join(gutter(strings.Split(ui.GlassRule(w)+"\n"+editorHelp(m.width), "\n")), "\n")
	// A window too short for every row gets the rows around the cursor.
	if available := max(1, m.height-lipgloss.Height(help)-3); len(body) > available {
		start := min(max(0, active-available/2), len(body)-available)
		body = body[start : start+available]
	}
	return "\n" + strings.Join(body, "\n") + "\n\n" + help
}

func editorHelp(width int) string {
	hint := func(k, action string, primary bool) string { return ui.Keycap(k, primary) + " " + ui.Muted(action) }
	keys := []string{hint("↑↓", "Move", false), hint("Space", "Toggle", false), hint("Enter", "Review changes", true), hint("Esc", "Cancel", false)}
	if row := strings.Join(keys, "    "); lipgloss.Width(row) <= width {
		return row
	}
	finish := strings.Join(keys[2:], "    ")
	if lipgloss.Width(finish) > width {
		finish = hint("Enter", "Done", true) + "    " + keys[3]
	}
	return strings.Join(keys[:2], "    ") + "\n" + finish
}
