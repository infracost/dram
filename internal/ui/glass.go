package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type rgb [3]int

func (a rgb) blend(b rgb, t float64) string {
	for i := range a {
		a[i] += int(float64(b[i]-a[i]) * t)
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", a[0], a[1], a[2])
}

// GlassRule is a hairline across width columns, lit as the site's glass
// frames are: a neutral highlight at the left, a quiet midpoint at 38%, and
// an amber reflection at the right.
func GlassRule(width int) string {
	if width < 1 {
		return ""
	}
	if !ColorEnabled() {
		return strings.Repeat("─", width)
	}
	neutral, middle, amber := rgb{169, 168, 164}, rgb{76, 76, 83}, rgb{255, 180, 51}
	if !DarkBackground() {
		neutral, middle, amber = rgb{103, 104, 122}, rgb{198, 197, 202}, rgb{196, 119, 16}
	}
	var b strings.Builder
	for x := range width {
		t := float64(x) / float64(max(1, width-1))
		if t < 0.38 {
			b.WriteString(neutral.blend(middle, t/0.38))
		} else {
			b.WriteString(middle.blend(amber, (t-0.38)/0.62))
		}
		b.WriteString("─")
	}
	return b.String() + reset
}

// RuledSection is one titled part of a screen: a title with an optional note
// at the right edge, a GlassRule under it, then its rows.
type RuledSection struct {
	Title, Aside string
	Lines        []string
}

// Ruled sets sections one under another at one width, a blank row between.
// A title too long for the width is cut, and an aside that would crowd it is
// left out.
func Ruled(width int, sections ...RuledSection) string {
	var lines []string
	for i, s := range sections {
		if i > 0 {
			lines = append(lines, "")
		}
		title := ansi.Truncate(s.Title, width, "…")
		head := Bold(title)
		if gap := width - ansi.StringWidth(title) - ansi.StringWidth(s.Aside); s.Aside != "" && gap >= 2 {
			head += strings.Repeat(" ", gap) + Muted(s.Aside)
		}
		lines = append(lines, head, GlassRule(width))
		lines = append(lines, s.Lines...)
	}
	return strings.Join(lines, "\n")
}

// Keycap draws a key the person can press, apart from the words that say
// what pressing it does. The primary key is the one Enter stands for.
func Keycap(key string, primary bool) string {
	if !ColorEnabled() {
		return "[" + key + "]"
	}
	keycap := lipgloss.NewStyle().Bold(true).Padding(0, 1)
	if primary {
		return keycap.Foreground(lipgloss.Color(hexOnAccent)).Background(lipgloss.Color(hexAccent)).Render(key)
	}
	return keycap.Foreground(lipgloss.Color(TextHex())).Background(lipgloss.Color(BandHex())).Render(key)
}

const (
	// The site's accent and the ink set on it, the same in both modes.
	hexAccent   = "#ffb433"
	hexOnAccent = "#14150d"

	hexBandDark  = "#33323b"
	hexBandLight = "#dcdfe8"
)

// BandHex is the tint behind a keycap and behind the focused row of a list.
func BandHex() string { return hexFor(hexBandDark, hexBandLight) }

// AccentHex is the amber a focus marker is drawn in, for renderers that
// take a color.
func AccentHex() string { return hexFor(hexAccent, "#c47710") }
