package ui

import (
	"strings"
	"testing"
)

func TestSetSpinnerTitleWithoutSpinnerReportsFalse(t *testing.T) {
	if SetSpinnerTitle("x") {
		t.Fatal("no spinner is running")
	}
}

// Progress replaces the spinner's title in place rather than adding lines.
func TestSpinnerTitleMessageUpdatesInPlace(t *testing.T) {
	m := spinnerModel{title: "Analyzing…"}
	next, _ := m.Update(titleMsg("Reviewing with Claude Code (call 2 of up to 40)…"))
	view := next.(spinnerModel).View()
	if !strings.Contains(view, "call 2 of up to 40") || strings.Contains(view, "Analyzing…") || strings.Count(view, "\n") != 1 {
		t.Fatalf("view = %q", view)
	}
}
