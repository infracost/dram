package cmds

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/sessions"
	"github.com/stretchr/testify/require"
)

func pressEditor(m *setupEditor, keys ...tea.KeyType) {
	for _, k := range keys {
		m.Update(tea.KeyMsg{Type: k})
	}
}

func TestSetupEditorNavigation(t *testing.T) {
	c := twoAgents()
	m := newSetupEditor(&c)
	pressEditor(m, tea.KeyDown, tea.KeyDown, tea.KeySpace)
	view := m.View()
	require.Equal(t, 2, m.cursor, view)
	require.False(t, m.rows[2].on, view)
	require.Contains(t, ansi.Strip(view), "▌ [ ]  Install the Dram plugin", view)
	require.NotContains(t, strings.ToLower(ansi.Strip(view)), "telemetry", "setup offers telemetry:\n%s", view)
	pressEditor(m, tea.KeyUp, tea.KeyUp, tea.KeyUp)
	require.Equal(t, len(m.rows)-1, m.cursor, m.View())
	pressEditor(m, tea.KeySpace, tea.KeyEsc)
	const kept = "cancel kept edits or left the editor visible"
	require.False(t, m.accepted, kept)
	require.True(t, c.Plugin, kept)
	require.Empty(t, m.View(), kept)
}

func TestSetupEditorAgentRequired(t *testing.T) {
	c := twoAgents()
	m := newSetupEditor(&c)
	pressEditor(m, tea.KeySpace, tea.KeyDown, tea.KeySpace, tea.KeyEnter)
	view := m.View()
	require.False(t, m.done, view)
	require.Zero(t, m.cursor, view)
	require.Contains(t, view, "at least one agent", view)
	pressEditor(m, tea.KeySpace, tea.KeyEnter)
	require.True(t, m.accepted, "Enter should finish from an agent row")
	require.True(t, m.done, "Enter should finish from an agent row")
	require.Len(t, c.Plan.Selected(), 2, "editor mutated choices before exit")
	for _, row := range m.rows {
		row.apply(row.on)
	}
	selected := c.Plan.Selected()
	require.Len(t, selected, 1)
	require.Equal(t, "claude", selected[0].Source)
}

func TestSetupEditorProfilesAndShortWindow(t *testing.T) {
	c := twoAgents()
	a := &c.Plan.Agents[0]
	for i := range 18 {
		a.Locations = append(a.Locations, sessions.LocationActivity{Source: "claude", Root: "/home/.claude-" + string(rune('a'+i)), Recent: 2})
	}
	m := newSetupEditor(&c)
	require.Equal(t, 20, m.agents, "unexpected choices: %d", len(m.rows))
	require.Equal(t, 22, len(m.rows), "unexpected choices")
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 14})
	for range m.rows {
		view := ansi.Strip(m.View())
		require.Equal(t, 1, strings.Count(view, "▌ ["), view)
		require.Contains(t, view, "[Esc] Cancel", view)
		require.Less(t, strings.Count(view, "\n"), 14, view)
		for _, line := range strings.Split(view, "\n") {
			require.LessOrEqual(t, ansi.StringWidth(line), 42, line)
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
		view := m.View()
		require.Contains(t, ansi.Strip(view), want, view)
		pressEditor(m, tea.KeyRight)
	}
	pressEditor(m, tea.KeyLeft, tea.KeySpace, tea.KeyRight)
	view := m.View()
	require.Contains(t, ansi.Strip(view), "Start reviews yourself", view)
	pressEditor(m, tea.KeySpace, tea.KeyEnter)
	require.True(t, m.accepted, "edits must be staged")
	require.Equal(t, 2*time.Hour, c.Every, "edits must be staged")
	for _, row := range m.rows {
		row.apply(row.on)
	}
	require.True(t, c.Reviews, "interval = %v", c.Every)
	require.Equal(t, time.Hour, c.Every)
}

// A window too narrow for a name beside its count puts the count on the next
// line, at the right edge.
func TestSetupEditorNarrowRows(t *testing.T) {
	c := twoAgents()
	tests := []struct {
		name  string
		width int
	}{
		{"16 columns", 16},
		{"18 columns", 18},
		{"22 columns", 22},
		{"30 columns", 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newSetupEditor(&c)
			m.width = tt.width
			view := ansi.Strip(m.View())
			require.Contains(t, view, "212 sessions", view)
			require.Contains(t, view, "Claude", view)
		})
	}
	m := newSetupEditor(&c)
	m.width = 16
	view := ansi.Strip(m.View())
	require.Contains(t, view, "[✓]  Codex\n       40 sessions", "the count did not take its own line:\n%s", view)
}
