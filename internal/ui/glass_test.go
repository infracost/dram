package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestRuledKeepsContentAndWidth(t *testing.T) {
	savedColor, savedDark := colorDisabled.Load(), darkBackground
	t.Cleanup(func() { colorDisabled.Store(savedColor); darkBackground = savedDark })
	sections := []RuledSection{
		{Title: "Sessions to review", Aside: "Last 30 days", Lines: []string{"✓ 界"}},
		{Title: "Dram will", Lines: []string{"• Install"}},
	}
	colorDisabled.Store(true)
	plain := Ruled(34, sections...)
	want := "Sessions to review    Last 30 days\n" + strings.Repeat("─", 34) + "\n✓ 界\n\nDram will\n" + strings.Repeat("─", 34) + "\n• Install"
	if plain != want {
		t.Fatalf("%q", plain)
	}
	// An aside that would touch the title is left out.
	if got := Ruled(20, sections[0]); strings.Contains(got, "Last") || !strings.Contains(got, "Sessions to review") {
		t.Fatalf("%q", got)
	}
	colorDisabled.Store(false)
	for _, dark := range []bool{false, true} {
		darkBackground = dark
		got := Ruled(34, sections...)
		if ansi.Strip(got) != plain || strings.Count(got, "\x1b[38;2;") < 60 {
			t.Fatalf("%q", got)
		}
	}
}

func TestKeycapStandsApartWithoutColor(t *testing.T) {
	saved := colorDisabled.Load()
	t.Cleanup(func() { colorDisabled.Store(saved) })
	colorDisabled.Store(true)
	if got := Keycap("Enter", true); got != "[Enter]" {
		t.Fatal(got)
	}
	colorDisabled.Store(false)
	if got := ansi.Strip(Keycap("c", false)); got != " c " {
		t.Fatalf("%q", got)
	}
}
