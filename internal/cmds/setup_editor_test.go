package cmds

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/sessions"
)

func pressEditor(m *setupEditor, keys ...tea.KeyType) {
	for _, k := range keys {
		m.Update(tea.KeyMsg{Type: k})
	}
}

func TestSetupEditorNavigation(t *testing.T) {
	c := twoAgents()
	m := newSetupEditor(&c)
	pressEditor(m, tea.KeyDown, tea.KeyTab, tea.KeySpace)
	if m.cursor != 2 || m.rows[2].on || !strings.Contains(ansi.Strip(m.View()), "▌ [ ]  Install the Dram plugin") {
		t.Fatal(m.View())
	}
	pressEditor(m, tea.KeyShiftTab, tea.KeyUp, tea.KeyUp)
	if m.cursor != len(m.rows)-1 {
		t.Fatal(m.View())
	}
	pressEditor(m, tea.KeySpace, tea.KeyEsc)
	if m.accepted || !c.Plugin || !c.Telemetry || m.View() != "" {
		t.Fatal("cancel kept edits or left the editor visible")
	}
}

func TestSetupEditorAgentRequired(t *testing.T) {
	c := twoAgents()
	m := newSetupEditor(&c)
	pressEditor(m, tea.KeySpace, tea.KeyDown, tea.KeySpace, tea.KeyEnter)
	if m.done || m.cursor != 0 || !strings.Contains(m.View(), "at least one agent") {
		t.Fatal(m.View())
	}
	pressEditor(m, tea.KeySpace, tea.KeyEnter)
	if !m.accepted || !m.done {
		t.Fatal("Enter should finish from an agent row")
	}
	if len(c.Plan.Selected()) != 2 {
		t.Fatal("editor mutated choices before exit")
	}
	for _, row := range m.rows {
		row.apply(row.on)
	}
	if selected := c.Plan.Selected(); len(selected) != 1 || selected[0].Source != "claude" {
		t.Fatal(selected)
	}
}

func TestSetupEditorProfilesAndShortWindow(t *testing.T) {
	c := twoAgents()
	c.TelemetryEnv = "DO_NOT_TRACK"
	c.Telemetry = false
	a := &c.Plan.Agents[0]
	for i := range 18 {
		a.Locations = append(a.Locations, sessions.LocationActivity{Source: "claude", Root: "/home/.claude-" + string(rune('a'+i)), Recent: 2})
	}
	m := newSetupEditor(&c)
	if m.agents != 20 || len(m.rows) != 22 {
		t.Fatalf("unexpected choices: %d", len(m.rows))
	}
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 14})
	for range m.rows {
		view := ansi.Strip(m.View())
		if strings.Count(view, "▌ [") != 1 || !strings.Contains(view, "[Esc] Cancel") || strings.Count(view, "\n") >= 14 {
			t.Fatal(view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > 42 {
				t.Fatal(line)
			}
		}
		pressEditor(m, tea.KeyDown)
	}
}

func TestSetupEditorFrequency(t *testing.T) {
	c := twoAgents()
	c.Every = 2 * time.Hour
	m := newSetupEditor(&c)
	m.cursor = m.review
	for _, want := range []string{"[Every 2 hours]", "[Every 6 hours]", "[Every day]", "[Every hour]"} {
		if !strings.Contains(ansi.Strip(m.View()), want) {
			t.Fatal(m.View())
		}
		pressEditor(m, tea.KeyRight)
	}
	pressEditor(m, tea.KeyLeft, tea.KeySpace, tea.KeyRight)
	if !strings.Contains(ansi.Strip(m.View()), "Start reviews yourself") {
		t.Fatal(m.View())
	}
	pressEditor(m, tea.KeySpace, tea.KeyEnter)
	if !m.accepted || c.Every != 2*time.Hour {
		t.Fatal("edits must be staged")
	}
	for _, row := range m.rows {
		row.apply(row.on)
	}
	if !c.Reviews || c.Every != time.Hour {
		t.Fatalf("interval = %v", c.Every)
	}
}

// A window too narrow for a name beside its count puts the count on the next
// line, at the right edge.
func TestSetupEditorNarrowRows(t *testing.T) {
	c := twoAgents()
	for _, width := range []int{16, 18, 22, 30} {
		m := newSetupEditor(&c)
		m.width = width
		if view := ansi.Strip(m.View()); !strings.Contains(view, "212 sessions") || !strings.Contains(view, "Claude") {
			t.Fatalf("width %d:\n%s", width, view)
		}
	}
	m := newSetupEditor(&c)
	m.width = 16
	if view := ansi.Strip(m.View()); !strings.Contains(view, "[✓]  Codex\n       40 sessions") {
		t.Fatalf("the count did not take its own line:\n%s", view)
	}
}
