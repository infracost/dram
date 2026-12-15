package cmds

import (
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/ui"
	"golang.org/x/term"
)

// Keep a two-column gutter on each side. Setup writes to stderr even when
// the install script supplies stdin.
func setupWidth() int {
	w, _, err := term.GetSize(int(os.Stderr.Fd()))
	if err != nil || w <= 0 {
		w = 80
	}
	return max(16, min(w-4, 104))
}

func inset(s string, n int) string {
	pad := strings.Repeat(" ", n)
	return pad + strings.ReplaceAll(s, "\n", "\n"+pad)
}

func wrapped(text string, indent, width int) string {
	return inset(ansi.Wrap(text, min(width, 72)+2-indent, ""), indent)
}

func setupHeader(mark, title, description string, width int) string {
	if title == "" {
		return inset(strings.TrimSuffix(mark, "\n"), 2)
	}
	width = min(width, 52)
	intro := ui.Bold(ansi.Wrap(title, width, "")) + "\n" + ansi.Wrap(description, width, "")
	return inset(strings.TrimSuffix(mark, "\n")+"\n\n"+intro, 2)
}

type setupRow struct {
	name, count, login, folder, note string
}

type setupLayout struct {
	width               int
	heading, period     string
	rows                []setupRow
	title               string
	actions, off, notes []string
	// fixes say how to include an agent Dram can't use.
	fixes []string
	// progress replaces the plan's rows once setup is carrying it out.
	progress []string
	confirm  string
}

// setupPair keeps the right column intact when a profile name gets long.
func setupPair(left, right string, width int) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return ansi.Wrap(left, width, "") + "\n" + lipgloss.NewStyle().Width(width).Align(lipgloss.Right).Render(right)
	}
	return left + strings.Repeat(" ", gap) + right
}

// contentWidth is the one width setup's rules, rows and notes share.
func contentWidth(width int) int { return max(12, min(width, 72)) }

// bulleted sets each item after a bullet, its later lines hung under the
// first, so a note reads as one of a list.
func bulleted(items []string, bullet string, width int) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		body := ansi.Wrap(item, width-3, "")
		lines = append(lines, bullet+"  "+strings.ReplaceAll(body, "\n", "\n   "))
	}
	return strings.Join(lines, "\n")
}

// sessionRows are the agents and profiles: the name and its count on one
// line, and a profile's login and folder under the name.
func (l setupLayout) sessionRows(w int) []string {
	var lines []string
	for _, row := range l.rows {
		// A row Dram won't review says why where its count would be.
		name, end := ui.MarkPass()+"  "+ui.Bold(row.name), row.count
		if row.note != "" {
			name, end = ui.MarkSkip()+"  "+ui.Muted(row.name), ui.Muted(row.note)
		}
		lines = append(lines, strings.Split(setupPair(name, end, w), "\n")...)
		if where := strings.TrimSpace(row.login + "  " + ui.Muted(row.folder)); row.login != "" || row.folder != "" {
			lines = append(lines, strings.Split(inset(ansi.Wrap(where, w-3, ""), 3), "\n")...)
		}
	}
	return lines
}

// planRows are what Dram will do, or, once setup is under way, how each step
// is going.
func (l setupLayout) planRows(w int) []string {
	if l.progress != nil {
		lines := make([]string, 0, len(l.progress))
		for _, line := range l.progress {
			lines = append(lines, strings.Split(ansi.Wrap(line, w, ""), "\n")...)
		}
		return lines
	}
	return strings.Split(bulleted(l.actions, ui.Spirit(ui.GlyphBullet), w), "\n")
}

// sections are the two parts setup keeps on screen from the summary to the
// result: the sessions, then the plan.
func (l setupLayout) sections() string {
	w := contentWidth(l.width)
	return ui.Ruled(w,
		ui.RuledSection{Title: l.heading, Aside: l.period, Lines: l.sessionRows(w)},
		ui.RuledSection{Title: l.title, Lines: l.planRows(w)},
	)
}

// controls name each key apart from what it does, the one Enter stands for
// first and in the accent.
func (l setupLayout) controls() string {
	keys := []string{
		ui.Keycap("Enter", true) + " " + ui.Bold(l.confirm),
		ui.Keycap("c", false) + " " + ui.Muted("Change settings"),
		ui.Keycap("q", false) + " " + ui.Muted("Quit"),
	}
	if row := strings.Join(keys, "    "); lipgloss.Width(row) <= l.width {
		return row
	}
	return strings.Join(keys, "\n")
}

func (l setupLayout) render() string {
	w := contentWidth(l.width)
	parts := []string{l.sections()}
	if len(l.off) > 0 {
		parts = append(parts, ui.Muted(ansi.Wrap("Off: "+strings.Join(l.off, ", "), w, "")))
	}
	// The notes run on as one faint paragraph. Dim follows the terminal's own
	// text color, where the muted palette entry can match it on a light theme.
	if len(l.notes) > 0 {
		parts = append(parts, ui.Dim(ansi.Wrap(strings.Join(l.notes, " "), w, "")))
	}
	for _, fix := range l.fixes {
		parts = append(parts, ansi.Wrap(fix, w, ""))
	}
	parts = append(parts, ui.GlassRule(w)+"\n"+l.controls())
	return "\n" + inset(strings.Join(parts, "\n\n"), 2) + "\n"
}
