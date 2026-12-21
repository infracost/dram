package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/claudeplugin"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setup --yes on a Linux machine without a systemd user session saves the
// settings and skips the schedule.
func TestSetupYesSkipsTheScheduleWithoutSystemd(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd")
	}
	base := t.TempDir()
	t.Setenv("HOME", base)
	state, history := filepath.Join(base, "state"), filepath.Join(base, ".claude")
	session := filepath.Join(history, "projects", "p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(session), 0o700); err != nil {
		t.Fatal(err)
	}
	row := fmt.Sprintf(`{"type":"user","uuid":"u1","sessionId":"s","cwd":%q,"timestamp":%q,"message":{"role":"user","content":"Fix the importer"}}`, base, time.Now().UTC().Format(time.RFC3339))
	if err := os.WriteFile(session, []byte(row+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	agent := filepath.Join(base, "agents", "claude")
	_ = os.MkdirAll(filepath.Dir(agent), 0o700)
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo '2.1.4 (Claude Code)'; exit 0;; *--help*) echo '--model --output-format --safe-mode --no-session-persistence --tools --json-schema'; exit 0;; esac\nexit 1\n"
	if err := os.WriteFile(agent, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][]string{{"sources", "claude"}, {"agents.claude.locations", history}, {"agents.claude.binary", agent}} {
		mustExecute(t, state, append([]string{"config", "set"}, kv...)...)
	}
	// systemctl is installed but has no user session to talk to, as in a
	// container.
	bin := filepath.Join(base, "bin")
	_ = os.MkdirAll(bin, 0o700)
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho 'Failed to connect to bus: No medium found' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := execute(t, state, "setup", "--yes", "--json")
	if err != nil {
		t.Fatalf("setup --yes without systemd: %v", err)
	}
	var r collected.SetupResult
	if err := json.Unmarshal([]byte(out), &r); err != nil || !r.Configured || r.Schedule != nil || !strings.Contains(r.ScheduleSkipped, "systemd") {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := execute(t, state, "schedule", "on"); !errors.Is(err, schedule.ErrNoSystemd) {
		t.Fatalf("schedule on must still fail without systemd: %v", err)
	}
}

func TestMergeLocationsSkipsDuplicates(t *testing.T) {
	a := []sessions.LocationActivity{{Source: "codex", Root: "/h/.codex", Recent: 1}}
	got := mergeLocations(a, []sessions.LocationActivity{
		{Source: "codex", Root: "/h/.codex", Recent: 9, Kind: "other_user"},
		{Source: "codex", Root: "/h/.codex-work", Recent: 2, Kind: "other_user"},
	})
	if len(got) != 2 || got[0].Recent != 1 || got[1].Root != "/h/.codex-work" {
		t.Fatalf("%+v", got)
	}
}

// Settings from an earlier version that can't be converted stop every
// command but setup, which starts from the defaults and sets the old file
// aside only when it saves the new answers.
func TestSetupStartsOverFromUnconvertedSettings(t *testing.T) {
	state := t.TempDir()
	old := filepath.Join(state, "config.json")
	if err := os.WriteFile(old, []byte(`{"schema_version":2,"settings":{"cache":{"enabled":false},"name":"Pat"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, state, "config", "get", "name"); err == nil || !strings.Contains(err.Error(), "setup` again") {
		t.Fatal(err)
	}
	// setup --yes would take defaults that read all history, so it refuses.
	if _, err := execute(t, state, "setup", "--yes"); err == nil || err.Error() != "settings from an earlier version need choosing again; run dram setup (without --yes)" {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("setup --yes set config.json aside")
	}
	s, carried, err := setupSettings(state)
	if err != nil || !carried || s.IsSet("name") {
		t.Fatal(s, carried, err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("config.json was set aside before setup saved anything")
	}
	if _, err := saveSetup(&pipeline.StateDir{Path: state}, setupPlan{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old + ".migrated"); err != nil {
		t.Fatal("config.json was not set aside")
	}
	if got := strings.TrimSpace(mustExecute(t, state, "config", "get", "name")); got != "Local engineer" {
		t.Fatal(got)
	}
}

// Earlier settings that only narrow what is read survive a conversion that
// stopped, so a personal folder stays out of the analysis.
func TestSetupKeepsEarlierExclusionsWhenTheConversionStops(t *testing.T) {
	state, personal := t.TempDir(), t.TempDir()
	saved := `{"schema_version":2,"settings":{"cache":{"enabled":false},"sources":["claude"],"exclude_sessions":["s1"],"work":{"exclude_paths":[` + strconv.Quote(personal) + `],"no_repo":"personal"}}}`
	if err := os.WriteFile(filepath.Join(state, "config.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	s, carried, err := setupSettings(state)
	if err != nil || !carried || !reflect.DeepEqual(s.Work.ExcludePaths, []string{personal}) || !reflect.DeepEqual(s.Sources, []string{"claude"}) || s.Work.NoRepo != "personal" {
		t.Fatal(s, carried, err)
	}
	plan := setupPlan{Agents: []setupAgent{
		{Presence: agent.Presence{Agent: "claude", Compatible: true}, Locations: []sessions.LocationActivity{{Source: "claude", Root: "/h/.claude"}}, Selected: map[string]bool{"/h/.claude": true}},
		{Presence: agent.Presence{Agent: "codex", Compatible: true}, Locations: []sessions.LocationActivity{{Source: "codex", Root: "/h/.codex"}}, Selected: map[string]bool{"/h/.codex": true}},
	}}
	plan.askAgain(s.Sources)
	if !plan.Agents[0].Ask || !plan.Agents[1].Ask || !plan.Agents[0].Selected["/h/.claude"] || len(plan.Agents[1].Selected) != 0 {
		t.Fatalf("%+v", plan.Agents)
	}
	if _, err := saveSetup(&pipeline.StateDir{Path: state}, setupPlan{}); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"work.exclude_paths": personal, "exclude_sessions": "s1", "work.no_repo": "personal"} {
		if got := strings.TrimSpace(mustExecute(t, state, "config", "get", key)); got != want {
			t.Errorf("%s: got %q, want %q", key, got, want)
		}
	}
}

// An earlier value that can't be read is moved to settings.json, where it
// stops every command until config set replaces it.
func TestSetupStopsOnAnEarlierExclusionItCantRead(t *testing.T) {
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "config.json"), []byte(`{"schema_version":2,"settings":{"cache":{"enabled":false},"work":{"exclude_paths":"/personal"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := setupSettings(state); err == nil || !strings.Contains(err.Error(), "work.exclude_paths") {
		t.Fatal(err)
	}
	if _, err := execute(t, state, "config", "get", "name"); err == nil || !strings.Contains(err.Error(), "config set") {
		t.Fatal(err)
	}
	personal := t.TempDir()
	mustExecute(t, state, "config", "set", "work.exclude_paths", personal)
	if got := strings.TrimSpace(mustExecute(t, state, "config", "get", "work.exclude_paths")); got != fsutil.Absolute(personal) {
		t.Fatal(got)
	}
}

func TestSetupNeedsATerminalOrYes(t *testing.T) {
	if _, err := execute(t, t.TempDir(), "setup"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatal(err)
	}
}

// managedPluginChoices are choices that add the plugin to one Claude Code
// folder, with the seams that reach Claude Code replaced for the test.
func managedPluginChoices(t *testing.T, managed, userCopy bool) (setupChoices, string, *[]string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".claude")
	usable := agent.Presence{Agent: config.Claude, Binary: "/bin/claude", Installed: true, Compatible: true}
	c := setupChoices{Plugin: true, Plan: planSetup([]agent.Presence{usable}, []sessions.LocationActivity{{Source: config.Claude, Root: root, Files: 1, Recent: 1}}, nil, nil)}
	savedManaged, savedCopy, savedBundle, savedInstall, savedRemove := claudeplugin.Managed, pluginUserCopy, pluginBundle, installPlugin, removePlugin
	t.Cleanup(func() {
		claudeplugin.Managed, pluginUserCopy, pluginBundle, installPlugin, removePlugin = savedManaged, savedCopy, savedBundle, savedInstall, savedRemove
	})
	var calls []string
	claudeplugin.Managed = func(string) bool { return managed }
	pluginUserCopy = func(context.Context, string, string) (bool, error) { return userCopy, nil }
	pluginBundle = func() (string, error) { return "/bundle", nil }
	installPlugin = func(context.Context, string, string, string) (*collected.PluginInstallResult, error) {
		calls = append(calls, "install")
		return &collected.PluginInstallResult{Action: collected.PluginInstalled, Version: "1.0.0"}, nil
	}
	removePlugin = func(context.Context, string, string) error {
		calls = append(calls, "remove")
		return nil
	}
	return c, root, &calls
}

func capturePlugin(run func() (bool, bool)) (said string, inPlace, restart bool) {
	var out strings.Builder
	restore := ui.CaptureOutput(&out)
	defer restore()
	inPlace, restart = run()
	return ansi.Strip(out.String()), inPlace, restart
}

// Managed settings that turn dram@dram on leave setup nothing to install, and
// a user-scope copy beside them gets a warning, not a removal.
func TestSetupSkipsTheUserInstallWhenManaged(t *testing.T) {
	for _, tc := range []struct {
		name              string
		managed, userCopy bool
		wantCalls         []string
		wantSaid, wantNot []string
		wantRestart       bool
	}{
		{name: "not managed", wantCalls: []string{"install"}, wantSaid: []string{"Added the Dram plugin to Claude Code"}, wantNot: []string{"organization"}, wantRestart: true},
		{name: "managed", managed: true, wantSaid: []string{"Managed by your organization"}, wantNot: []string{"Your own copy"}},
		{name: "managed beside a user copy", managed: true, userCopy: true, wantSaid: []string{"Managed by your organization", "Your own copy of the Dram plugin is also in Claude Code", "claude plugin uninstall dram@dram --scope user"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, calls := managedPluginChoices(t, tc.managed, tc.userCopy)
			said, inPlace, restart := capturePlugin(func() (bool, bool) { return applyPlugin(context.Background(), c, setupChoices{}) })
			assert.Equal(t, tc.wantCalls, *calls)
			assert.True(t, inPlace)
			assert.Equal(t, tc.wantRestart, restart)
			for _, s := range tc.wantSaid {
				assert.Contains(t, said, s)
			}
			for _, s := range tc.wantNot {
				assert.NotContains(t, said, s)
			}
		})
	}
}

// Turning the plugin off removes the user-scope copy, but the organization's
// stays, and setup says so.
func TestSetupRemovalLeavesTheManagedPlugin(t *testing.T) {
	for _, userCopy := range []bool{false, true} {
		t.Run(fmt.Sprintf("user copy %t", userCopy), func(t *testing.T) {
			c, root, calls := managedPluginChoices(t, true, userCopy)
			c.Plugin = false
			said, inPlace, _ := capturePlugin(func() (bool, bool) {
				return applyPlugin(context.Background(), c, setupChoices{Plugin: true, PluginIn: []string{root}})
			})
			// Only a user-scope copy is there for setup to remove.
			var wantCalls []string
			if userCopy {
				wantCalls = []string{"remove"}
			}
			assert.Equal(t, wantCalls, *calls)
			assert.True(t, inPlace)
			assert.Equal(t, userCopy, strings.Contains(said, "Removed the Dram plugin from Claude Code"), said)
			assert.Contains(t, said, "Your organization's Dram plugin stays in Claude Code")
		})
	}
}

// A user-scope copy that can't be checked is removed when the plugin is
// turned off, so it can't stay behind without a word.
func TestSetupRemovalRemovesACopyItCantCheck(t *testing.T) {
	c, root, calls := managedPluginChoices(t, true, false)
	pluginUserCopy = func(context.Context, string, string) (bool, error) { return false, errors.New("timed out") }
	c.Plugin = false
	said, _, _ := capturePlugin(func() (bool, bool) {
		return applyPlugin(context.Background(), c, setupChoices{Plugin: true, PluginIn: []string{root}})
	})
	assert.Equal(t, []string{"remove"}, *calls)
	assert.Contains(t, said, "Your organization's Dram plugin stays in Claude Code")
}

// A failed removal beside a managed plugin still says the organization's
// stays, and the hint names the user scope.
func TestSetupFailedRemovalBesideAManagedPlugin(t *testing.T) {
	c, root, _ := managedPluginChoices(t, true, true)
	removePlugin = func(context.Context, string, string) error { return errors.New("exit status 1") }
	c.Plugin = false
	said, inPlace, _ := capturePlugin(func() (bool, bool) {
		return applyPlugin(context.Background(), c, setupChoices{Plugin: true, PluginIn: []string{root}})
	})
	assert.True(t, inPlace)
	assert.Contains(t, said, "claude plugin uninstall dram@dram --scope user")
	assert.Contains(t, said, "Your organization's Dram plugin stays in Claude Code")
}

// A managed plugin needs no release bundle, so a dram without one still
// reports it, and the user-scope copy beside it, with no other warning. The
// managed root is already in before.PluginIn, as Enabled puts it there.
func TestSetupWithoutABundleStillReportsTheManagedPlugin(t *testing.T) {
	c, root, calls := managedPluginChoices(t, true, true)
	pluginBundle = func() (string, error) { return "", claudeplugin.ErrNoBundle }
	said, inPlace, _ := capturePlugin(func() (bool, bool) {
		return applyPlugin(context.Background(), c, setupChoices{Plugin: true, PluginIn: []string{root}})
	})
	assert.Empty(t, *calls)
	assert.True(t, inPlace)
	assert.Contains(t, said, "Managed by your organization")
	assert.Contains(t, said, "Your own copy of the Dram plugin is also in")
	assert.NotContains(t, said, "couldn't be added")
}

// TestManagedPluginWithRealClaude runs the setup path against the real claude
// on a machine whose managed settings turn dram@dram on and that has a
// user-scope copy too. CI's plugin job opts in with DRAM_TEST_MANAGED_CLAUDE=1.
func TestManagedPluginWithRealClaude(t *testing.T) {
	if os.Getenv("DRAM_TEST_MANAGED_CLAUDE") != "1" {
		t.Skip("set DRAM_TEST_MANAGED_CLAUDE=1 on a machine with managed settings that turn dram@dram on")
	}
	binary, err := exec.LookPath("claude")
	require.NoError(t, err)
	root := os.Getenv(agent.ConfigEnv[config.Claude])
	require.NotEmpty(t, root, "set %s to the Claude Code folder with the user-scope copy", agent.ConfigEnv[config.Claude])
	savedManaged, savedBundle, savedInstall := claudeplugin.Managed, pluginBundle, installPlugin
	t.Cleanup(func() { claudeplugin.Managed, pluginBundle, installPlugin = savedManaged, savedBundle, savedInstall })
	claudeplugin.Managed = realManaged
	pluginBundle = func() (string, error) { return "/unused", nil }
	installPlugin = func(context.Context, string, string, string) (*collected.PluginInstallResult, error) {
		t.Error("setup installed a user-scope copy beside the managed one")
		return nil, errors.New("not expected")
	}
	require.True(t, claudeplugin.Managed(root), "managed settings do not turn %s on", claudeplugin.ID)
	has, err := pluginUserCopy(context.Background(), binary, root)
	require.NoError(t, err)
	require.True(t, has, "no user-scope copy to warn about")

	usable := agent.Presence{Agent: config.Claude, Binary: binary, Installed: true, Compatible: true}
	c := setupChoices{Plugin: true, Plan: planSetup([]agent.Presence{usable}, []sessions.LocationActivity{{Source: config.Claude, Root: root, Files: 1, Recent: 1}}, nil, nil)}
	said, inPlace, _ := capturePlugin(func() (bool, bool) { return applyPlugin(context.Background(), c, setupChoices{}) })
	t.Log(said)
	assert.True(t, inPlace)
	assert.Contains(t, said, "Managed by your organization")
	assert.Contains(t, said, "Your own copy of the Dram plugin is also in")
	assert.True(t, claudeplugin.Claude{Binary: binary, ConfigDir: root}.Enabled(context.Background()))
}
