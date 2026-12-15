package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestCardWrapsContentInsideItsWidth(t *testing.T) {
	out := card(5, 40, Muted, "Title", strings.Repeat("word ", 30))
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if !strings.Contains(out, "Title") || len(lines) < 5 {
		t.Fatal(out)
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "     ") || ansi.StringWidth(line) != 45 {
			t.Fatalf("%q is %d wide", line, ansi.StringWidth(line))
		}
	}
}
