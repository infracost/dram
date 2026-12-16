package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/stretchr/testify/require"
)

// noTerminal is a machine with Claude Code and one profile, and nobody at a
// terminal.
func noTerminal(t *testing.T) *setupMachine {
	t.Helper()
	m := newSetupMachine(t)
	atTerminal = func() bool { return false }
	return m
}

func readDocument(t *testing.T, out string) setupDocument {
	t.Helper()
	var doc setupDocument
	require.NoError(t, json.Unmarshal([]byte(out), &doc), out)
	return doc
}

func settingsFile(t *testing.T, settings any) string {
	t.Helper()
	raw, err := json.Marshal(settings)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "settings.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	return path
}

// Without a terminal, setup prints what it found, the default settings and
// what is so on the machine, and changes nothing.
func TestSetupWithoutATerminalPrintsTheDocumentAndChangesNothing(t *testing.T) {
	m := noTerminal(t)
	doc := readDocument(t, mustExecute(t, m.state, "setup"))

	require.Len(t, doc.Found.Agents, 1)
	require.Equal(t, "Claude Code", doc.Found.Agents[0].Name)
	folder := doc.Found.Agents[0].Profiles[0].Folder
	require.Equal(t, ".claude", filepath.Base(folder))
	require.Equal(t, []string{folder}, doc.Settings.Agents["claude"].Locations)
	require.Equal(t, "on", doc.Settings.Plugin)
	require.Equal(t, documentSchedule{Automatic: "on", Every: "6h"}, doc.Settings.Schedule)
	require.Equal(t, "on", doc.Settings.Telemetry)
	require.Equal(t, "off", doc.Machine.Plugin)
	require.Equal(t, "off", doc.Machine.Schedule.Automatic)
	require.Empty(t, doc.Problems)

	require.Empty(t, m.claude)
	require.Zero(t, m.schedule+m.reviews)
	require.NoFileExists(t, filepath.Join(m.state, "settings.json"))
}

// Handing the printed settings back saves them and makes the machine match.
func TestSetupApplyMakesTheMachineMatchTheSettings(t *testing.T) {
	m := noTerminal(t)
	doc := readDocument(t, mustExecute(t, m.state, "setup"))
	doc.Settings.Telemetry = "off"

	after := readDocument(t, mustExecute(t, m.state, "setup", "--apply", settingsFile(t, doc.Settings)))
	require.Equal(t, doc.Settings, after.Settings)
	require.Equal(t, "on", after.Machine.Plugin)
	require.Equal(t, "on", after.Machine.Schedule.Automatic)
	require.Empty(t, after.Problems)

	require.Equal(t, []string{"install /bundle"}, m.claude)
	require.Equal(t, 1, m.schedule)
	require.Equal(t, 1, m.reviews)
	for key, want := range map[string]string{"plugin": "on", "schedule.automatic": "on", "telemetry": "off"} {
		require.Equal(t, want, m.setting(t, key), key)
	}
}

// --apply also takes the whole document setup printed.
func TestSetupApplyTakesTheWholeDocument(t *testing.T) {
	m := noTerminal(t)
	doc := readDocument(t, mustExecute(t, m.state, "setup"))
	after := readDocument(t, mustExecute(t, m.state, "setup", "--apply", settingsFile(t, doc)))
	require.Equal(t, "on", after.Machine.Plugin)
}

// A first setup takes nothing by default: settings that leave a choice out
// are refused, and nothing changes.
func TestSetupApplyOnAFirstRunNeedsEverySetting(t *testing.T) {
	m := noTerminal(t)
	_, err := execute(t, m.state, "setup", "--apply", settingsFile(t, map[string]any{"plugin": "on"}))
	require.ErrorContains(t, err, "every setting named")
	require.Empty(t, m.claude)
	require.Zero(t, m.schedule+m.reviews)
	require.NoFileExists(t, filepath.Join(m.state, "settings.json"))
}

// A folder setup did not find is refused before anything changes.
func TestSetupApplyRefusesAFolderItDidNotFind(t *testing.T) {
	m := noTerminal(t)
	doc := readDocument(t, mustExecute(t, m.state, "setup"))
	doc.Settings.Agents["claude"] = documentLocations{Locations: []string{"/nowhere/.claude"}}
	_, err := execute(t, m.state, "setup", "--apply", settingsFile(t, doc.Settings))
	require.ErrorContains(t, err, "/nowhere/.claude is not a Claude Code folder setup found")
	require.Zero(t, m.schedule+m.reviews)
}

// A change setup can't make stays a difference between the settings and the
// machine, and the document gives the reason and the fix.
func TestSetupApplyReportsAChangeItCouldNotMake(t *testing.T) {
	m := noTerminal(t)
	doc := readDocument(t, mustExecute(t, m.state, "setup"))
	installPlugin = func(context.Context, string, string, string) (*collected.PluginInstallResult, error) {
		return nil, errors.New("marketplace not reachable")
	}
	out, err := execute(t, m.state, "setup", "--apply", settingsFile(t, doc.Settings))
	require.ErrorContains(t, err, "could not make every change")

	after := readDocument(t, out)
	require.Equal(t, "on", after.Settings.Plugin)
	require.Equal(t, "off", after.Machine.Plugin)
	require.Equal(t, "on", after.Machine.Schedule.Automatic)
	require.Len(t, after.Problems, 1)
	require.Equal(t, "plugin", after.Problems[0].Setting)
	require.Contains(t, after.Problems[0].Reason, "marketplace not reachable")
	require.Contains(t, after.Problems[0].Fix, "claude plugin install")
}

// After setup, one setting handed to --apply changes that one thing.
func TestSetupApplyAfterSetupChangesOnlyWhatIsNamed(t *testing.T) {
	m := noTerminal(t)
	doc := readDocument(t, mustExecute(t, m.state, "setup"))
	mustExecute(t, m.state, "setup", "--apply", settingsFile(t, doc.Settings))

	after := readDocument(t, mustExecute(t, m.state, "setup", "--apply", settingsFile(t, map[string]any{"plugin": "off"})))
	require.Equal(t, "off", after.Settings.Plugin)
	require.Equal(t, "off", after.Machine.Plugin)
	require.Equal(t, "on", after.Machine.Schedule.Automatic)
	require.Equal(t, []string{"install /bundle", "remove"}, m.claude)
	require.Equal(t, 1, m.reviews)
}

// Settings that say on while the machine says off show the difference, and
// applying the saved settings again repairs it.
func TestSetupDocumentShowsWhenTheMachineNoLongerMatches(t *testing.T) {
	m := noTerminal(t)
	doc := readDocument(t, mustExecute(t, m.state, "setup"))
	mustExecute(t, m.state, "setup", "--apply", settingsFile(t, doc.Settings))
	m.loaded = false

	drifted := readDocument(t, mustExecute(t, m.state, "setup"))
	require.Equal(t, "on", drifted.Settings.Schedule.Automatic)
	require.Equal(t, "off", drifted.Machine.Schedule.Automatic)

	repaired := readDocument(t, mustExecute(t, m.state, "setup", "--apply", settingsFile(t, drifted.Settings)))
	require.Equal(t, "on", repaired.Machine.Schedule.Automatic)
	require.Equal(t, 2, m.schedule)
}
