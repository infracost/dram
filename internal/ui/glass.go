package ui

import (
	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/cliux/view"
)

// GlassRule is a hairline across width columns: a neutral highlight at the
// left, a quiet middle, and Dram's amber at the right.
func GlassRule(width int) string { return gate(view.Rule(width)) }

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
	s := make(view.Sections, len(sections))
	for i, r := range sections {
		s[i] = view.Section{Title: r.Title, Aside: r.Aside, Lines: r.Lines}
	}
	return gate(s.Render(width))
}

// Keycap draws a key the person can press, apart from the words that say
// what pressing it does. The primary key is the one Enter stands for.
func Keycap(key string, primary bool) string {
	if !ColorEnabled() {
		return "[" + key + "]"
	}
	return view.Keycap(key, primary)
}

// gate drops the colors from s when color is off.
func gate(s string) string {
	if !ColorEnabled() {
		return ansi.Strip(s)
	}
	return s
}
