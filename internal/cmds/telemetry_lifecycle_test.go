package cmds

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/registry"
	"github.com/infracost/dram/internal/telemetry"
)

func TestSetupFailuresAreClassifiedInOnePlace(t *testing.T) {
	cases := []struct {
		name string
		err  error
		a    setupAttempt
		want analytics.DramSetupFailedProperties
	}{
		{"an interrupt", fmt.Errorf("detect: %w", context.Canceled), setupAttempt{step: analytics.DramSetupFailedStep_Detect},
			analytics.DramSetupFailedProperties{Reason: analytics.DramSetupFailedReason_Cancelled, Step: analytics.DramSetupFailedStep_Detect}},
		{"left on the summary", errSetupCancelled, setupAttempt{step: analytics.DramSetupFailedStep_Confirm},
			analytics.DramSetupFailedProperties{Reason: analytics.DramSetupFailedReason_Cancelled, Step: analytics.DramSetupFailedStep_Confirm}},
		{"no history, cut short by an interrupt", setupFailure(analytics.DramSetupFailedReason_NoHistory, errors.New("none")), setupAttempt{step: analytics.DramSetupFailedStep_Confirm, interrupted: true},
			analytics.DramSetupFailedProperties{Reason: analytics.DramSetupFailedReason_Cancelled, Step: analytics.DramSetupFailedStep_Confirm}},
		{"no history", setupFailure(analytics.DramSetupFailedReason_NoHistory, errors.New("none")), setupAttempt{step: analytics.DramSetupFailedStep_Confirm},
			analytics.DramSetupFailedProperties{Reason: analytics.DramSetupFailedReason_NoHistory, Step: analytics.DramSetupFailedStep_Confirm}},
		{"earlier settings", fmt.Errorf("load: %w", &config.LegacyError{}), setupAttempt{step: analytics.DramSetupFailedStep_Detect},
			analytics.DramSetupFailedProperties{Reason: analytics.DramSetupFailedReason_LegacySettings, Step: analytics.DramSetupFailedStep_Detect}},
		{"anything else", errors.New("disk full"), setupAttempt{step: analytics.DramSetupFailedStep_Apply},
			analytics.DramSetupFailedProperties{Reason: analytics.DramSetupFailedReason_Other, Step: analytics.DramSetupFailedStep_Apply}},
	}
	for _, c := range cases {
		if got := setupFailed(c.err, &c.a); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
	a := &setupAttempt{step: analytics.DramSetupFailedStep_Detect}
	a.detected([]agent.Presence{{Agent: config.Claude, Compatible: true}, {Agent: config.Codex}})
	got := setupFailed(setupFailure(analytics.DramSetupFailedReason_AgentsBlocked, errors.New("blocked")), a)
	if got.Reason != analytics.DramSetupFailedReason_AgentsBlocked || got.Step != analytics.DramSetupFailedStep_Detect || got.ClaudeFound == nil || !*got.ClaudeFound || *got.CodexFound || *got.CopilotFound {
		t.Fatalf("%+v", got)
	}
	if err := setupFailure(analytics.DramSetupFailedReason_NoHistory, errors.New("no recent AI agent activity found")); err.Error() != "no recent AI agent activity found" {
		t.Fatalf("the message changed: %q", err)
	}
}

func TestSetupSendsWhyItFailed(t *testing.T) {
	sink := newEventSink(t)
	state := t.TempDir()
	mustExecute(t, state, "config", "set", "telemetry", "on")
	if _, err := execute(t, state, "setup"); err == nil {
		t.Fatal("setup asked questions without a terminal")
	}
	props := sink.sent()
	if got := strings.Join(sink.names(), ","); got != "dram-setup-failed" || props[0]["reason"] != "not-interactive" || props[0]["step"] != "detect" || props[0]["claudeFound"] != nil {
		t.Fatalf("sent %s %v", got, props)
	}

	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	for _, env := range agent.ConfigEnv {
		t.Setenv(env, "")
	}
	if _, err := execute(t, state, "setup", "--yes"); err == nil || err.Error() != "no recent AI agent activity found" {
		t.Fatalf("setup --yes with no history: %v", err)
	}
	props = sink.sent()
	if len(props) != 2 || props[1]["reason"] != "no-history" || props[1]["step"] != "detect" || props[1]["claudeFound"] != false || props[1]["codexFound"] != false {
		t.Fatalf("sent %v %v", sink.names(), props)
	}
}

// A schedule that could not be turned on still completes setup --yes, whose
// settings are saved: it is sent as completed with the schedule off, and not
// also as failed.
func TestSetupWhoseScheduleFailsIsCompletedNotFailed(t *testing.T) {
	sink := newEventSink(t)
	state := t.TempDir()
	mustExecute(t, state, "config", "set", "telemetry", "on")
	history := codexFixture(t, t.TempDir())
	t.Setenv("HOME", t.TempDir())
	saved := scheduleOn
	t.Cleanup(func() { scheduleOn = saved })
	scheduleOn = func(context.Context, string, time.Duration) (*collected.ScheduleOnResult, error) {
		return nil, errors.New("launchctl refused")
	}
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	codex := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo 'codex-cli 0.130.0'; exit 0;; esac\necho '--output-schema --sandbox --ephemeral --json --ignore-user-config --ignore-rules'\n"
	if err := os.WriteFile(codex, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	mustExecute(t, state, "config", "set", "agents.codex.binary", codex)
	t.Setenv(telemetry.EnvSource, "Docs")
	before := len(sink.names())
	_, err := execute(t, state, "setup", "--yes")
	if err == nil || !strings.Contains(err.Error(), "launchctl refused") {
		t.Fatalf("setup --yes with a failing schedule: %v", err)
	}
	if got := strings.Join(sink.names()[before:], ","); got != "dram-setup-completed" {
		t.Fatalf("sent %s", got)
	}
	if sink.sent()[before]["scheduleOn"] != false || sink.sent()[before]["installSource"] != "docs" {
		t.Fatalf("%v", sink.sent()[before])
	}
}

func TestTurningTelemetryOffSendsOneEventBeforeTheSettingIsSaved(t *testing.T) {
	sink := newEventSink(t)
	state := t.TempDir()
	saved := map[string]string{}
	sink.arrived = func(event string) {
		s, err := config.LoadSettings(state)
		if err != nil {
			t.Error(err)
			return
		}
		saved[event] = s.Telemetry
	}
	mustExecute(t, state, "config", "set", "telemetry", "on")
	if len(sink.names()) != 0 {
		t.Fatalf("turning it on sent %v", sink.names())
	}
	mustExecute(t, state, "config", "set", "telemetry", "off")
	if got := strings.Join(sink.names(), ","); got != "dram-telemetry-turned-off" {
		t.Fatalf("sent %s", got)
	}
	if saved["dram-telemetry-turned-off"] != "on" {
		t.Fatalf("the event arrived with the setting already %q", saved["dram-telemetry-turned-off"])
	}
	if p := sink.sent()[0]; p["sinceFirstSetup"] != "unknown" || p["installId"] == nil {
		t.Fatalf("%v", p)
	}
	mustExecute(t, state, "config", "set", "telemetry", "off")
	if len(sink.names()) != 1 {
		t.Fatalf("turning it off twice sent %v", sink.names())
	}
}

// Turning off the default sends nothing, so a first command of
// config set telemetry off makes no install id.
func TestTurningTheDefaultOffSendsNothing(t *testing.T) {
	sink := newEventSink(t)
	state := t.TempDir()
	mustExecute(t, state, "config", "set", "telemetry", "off")
	if len(sink.names()) != 0 {
		t.Fatalf("turning the default off sent %v", sink.names())
	}
	if _, err := os.Stat(filepath.Join(state, "install-id")); !os.IsNotExist(err) {
		t.Fatalf("turning the default off made an install id: %v", err)
	}
}

func TestScheduleChangesAreSentOnlyWhenItFlips(t *testing.T) {
	sink := newEventSink(t)
	state := t.TempDir()
	mustExecute(t, state, "config", "set", "telemetry", "on")
	saved := scheduleOn
	t.Cleanup(func() { scheduleOn = saved })
	scheduleOn = func(_ context.Context, s string, _ time.Duration) (*collected.ScheduleOnResult, error) {
		return &collected.ScheduleOnResult{}, fsutil.AtomicJSON(filepath.Join(config.ServiceDir(s), "installed.json"), collected.ScheduleInstallation{})
	}
	mustExecute(t, state, "schedule", "on")
	mustExecute(t, state, "schedule", "on", "--every", "3h")
	if got := strings.Join(sink.names(), ","); got != "dram-schedule-changed" {
		t.Fatalf("sent %s", got)
	}
	if p := sink.sent()[0]; p["on"] != true || p["via"] != "command" || p["scheduleOn"] != true {
		t.Fatalf("%v", p)
	}

	g := &globals{state: state}
	if err := os.Remove(filepath.Join(config.ServiceDir(state), "installed.json")); err != nil {
		t.Fatal(err)
	}
	g.scheduleChanged(true, analytics.DramScheduleChangedVia_Setup)
	g.scheduleChanged(false, analytics.DramScheduleChangedVia_Setup)
	if len(g.events) != 1 || g.events[0].Props != (analytics.DramScheduleChangedProperties{On: false, Via: analytics.DramScheduleChangedVia_Setup}) {
		t.Fatalf("%+v", g.events)
	}
}

func TestPackChangesSendKindsAndCountsOnly(t *testing.T) {
	sink := newEventSink(t)
	state := t.TempDir()
	mustExecute(t, state, "config", "set", "telemetry", "on")
	if err := os.WriteFile(filepath.Join(state, registry.StoreName), []byte(`{"registries":[],
		"installed":[{"id":"acme/secret","repo":"example.com/acme/packs","ref":"main","sha":"336cc8f","version":"0.3.0","installed":"2026-11-23T09:00:00Z"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mustExecute(t, state, "pack", "trust", "github.com/acme/packs@acme/pinned")
	mustExecute(t, state, "pack", "uninstall", "acme/secret")
	if _, err := execute(t, state, "pack", "uninstall", "acme/secret"); err == nil {
		t.Fatal("uninstalled a pack twice")
	}
	mustExecute(t, state, "pack", "update")
	want := []string{
		"trust  count=1 failed=0 packsAdded=1",
		"uninstall installed count=1 failed=0 packsAdded=0",
		"uninstall installed count=0 failed=1 packsAdded=0",
		"update installed count=0 failed=0 packsAdded=0",
	}
	props := sink.sent()
	if len(props) != len(want) {
		t.Fatalf("sent %v", sink.names())
	}
	for i, p := range props {
		got := fmt.Sprintf("%v %v count=%v failed=%v packsAdded=%v", p["action"], strOr(p["pack"]), p["count"], p["failed"], p["packsAdded"])
		if sink.names()[i] != "dram-pack-changed" || got != want[i] {
			t.Errorf("event %d: %s %s, want %s", i, sink.names()[i], got, want[i])
		}
		for k, v := range p {
			if s, ok := v.(string); ok && strings.Contains(s, "acme") {
				t.Errorf("sent the pack in %s: %q", k, s)
			}
		}
	}
}

func strOr(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func TestInstallStateReadsOnlySyntheticFiles(t *testing.T) {
	state, claude := t.TempDir(), t.TempDir()
	isolateInstall(t, filepath.Join(t.TempDir(), "elsewhere", "dram"), claude)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	if got := installState(state, now); got != (telemetry.InstallState{SinceFirstSetup: telemetry.SinceUnknown, InstallMethod: telemetry.InstallOther, InstallSource: telemetry.SourceUnknown}) {
		t.Fatalf("an empty state: %+v", got)
	}
	if err := telemetry.MarkSetup(state, now.Add(-2*time.Hour), time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := fsutil.AtomicJSON(filepath.Join(config.ServiceDir(state), "installed.json"), collected.ScheduleInstallation{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, registry.StoreName), []byte(`{"installed":[{"id":"a/one"},{"id":"a/two"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(claude, "plugins"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claude, "plugins", "installed_plugins.json"), []byte(`{"plugins":{"dram@infracost":[{"installPath":"/x"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := telemetry.MarkSource(state, "docs"); err != nil {
		t.Fatal(err)
	}
	want := telemetry.InstallState{SinceFirstSetup: telemetry.SinceUnder4h, ScheduleOn: true, PacksAdded: 2, PluginInstalled: true, InstallMethod: telemetry.InstallOther, InstallSource: "docs"}
	if got := installState(state, now); got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	// Files it cannot read are zero values, never an error.
	if err := os.WriteFile(filepath.Join(state, registry.StoreName), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claude, "plugins", "installed_plugins.json"), []byte(`{"plugins":{"dramatic@x":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := installState(state, now); got.PacksAdded != 0 || got.PluginInstalled {
		t.Fatalf("%+v", got)
	}
}

func TestInstallMethodOf(t *testing.T) {
	root := t.TempDir()
	checkout := filepath.Join(root, "src", "dram")
	if err := os.MkdirAll(filepath.Join(checkout, "bin"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(root, "home", ".local", "bin", "dram")
	saved := selfInstallPath
	t.Cleanup(func() { selfInstallPath = saved })
	selfInstallPath = func() string { return local }
	env := map[string]string{"GOPATH": filepath.Join(root, "gopath")}
	getenv := func(k string) string { return env[k] }
	for exe, want := range map[string]telemetry.InstallMethod{
		filepath.Join(root, ".claude", "plugins", "cache", "infracost", "dram", "0.4.0", "plugin", "bin", "dram"): telemetry.InstallPlugin,
		local: telemetry.InstallLocalBin,
		filepath.Join(root, "gopath", "bin", "dram"):    telemetry.InstallGo,
		filepath.Join(checkout, "bin", "dram"):          telemetry.InstallCheckout,
		filepath.Join(root, "opt", "homebrew", "dram"):  telemetry.InstallOther,
		filepath.Join(root, "elsewhere", "bin", "dram"): telemetry.InstallOther,
		"": telemetry.InstallOther,
	} {
		if got := installMethodOf(exe, getenv); got != want {
			t.Errorf("installMethodOf(%q) = %q, want %q", exe, got, want)
		}
	}
	env = map[string]string{"GOBIN": filepath.Join(root, "gobin")}
	if got := installMethodOf(filepath.Join(root, "gobin", "dram"), getenv); got != telemetry.InstallGo {
		t.Errorf("GOBIN: %q", got)
	}
}
