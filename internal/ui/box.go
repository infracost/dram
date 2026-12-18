package ui

import (
	"math"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// MaxBoxWidth is the widest a card or banner draws, in columns.
const MaxBoxWidth = 120

// isTerminal reports whether f is a terminal. /dev/null, a character device,
// is not.
func isTerminal(f *os.File) bool {
	fd := f.Fd()
	return fd <= math.MaxInt && term.IsTerminal(int(fd))
}

// card draws content in a rounded box of outer width w, indented by indent
// columns, with the title (if any) as its first line.
func card(indent, w int, border func(string) string, title, content string) string {
	if title != "" {
		content = BoldBrand(title) + "\n\n" + content
	}
	content = ansi.Wrap(strings.TrimRight(content, "\n"), w-6, "")
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2).Width(w - 2).Render(content)
	pad := strings.Repeat(" ", indent)
	var b strings.Builder
	for _, line := range strings.Split(box, "\n") {
		b.WriteString(pad + colorBorder(line, border) + "\n")
	}
	return b.String()
}

// colorBorder paints a box line's frame, leaving the content its own colors.
func colorBorder(line string, border func(string) string) string {
	if inner, ok := strings.CutPrefix(line, "│"); ok {
		return border("│") + strings.TrimSuffix(inner, "│") + border("│")
	}
	return border(line)
}
