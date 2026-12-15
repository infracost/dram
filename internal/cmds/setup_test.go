package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/schedule"
	"github.com/infracost/dram/internal/sessions"
)

func TestSetupSchedulesOnlyAfterTheFirstRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := &pipeline.StateDir{Path: t.TempDir()}
	saved := scheduleOn
	t.Cleanup(func() { scheduleOn = saved })
	order := []string{}
	scheduleOn = func(_ context.Context, state string, every time.Duration) (*collected.ScheduleOnResult, error) {
		order = append(order, "schedule")
		release, err := fsutil.LockState(state, "writer")
		if err != nil {
			return nil, err
		}
		release()
		return &collected.ScheduleOnResult{IntervalSeconds: int64(every / time.Second), Mechanism: "fixture"}, nil
	}
	outcome := setupOutcome{}
	ask := func(install bool) func() (bool, time.Duration, error) {
		return func() (bool, time.Duration, error) {
			order = append(order, "ask")
			return install, time.Hour, nil
		}
	}
	err := scheduleSteps(context.Background(), w, false, &outcome, func() error {
		order = append(order, "first run")
		release, err := fsutil.LockState(w.Path, "writer")
		if err != nil {
			return err
		}
		release()
		return nil
	}, ask(true))
	if err != nil || strings.Join(order, ",") != "first run,ask,schedule" || !outcome.Scheduled || outcome.Problems {
		t.Fatalf("order %v, run %v, outcome %+v", order, err, outcome)
	}
	order = nil
	outcome = setupOutcome{}
	failed := errors.New("fixture first-run failure")
	if err := scheduleSteps(context.Background(), w, false, &outcome, func() error { order = append(order, "first run"); return failed }, ask(true)); !errors.Is(err, failed) || strings.Join(order, ",") != "first run,ask,schedule" || !outcome.Scheduled {
		t.Fatalf("after a failed first run: order %v, %v, outcome %+v", order, err, outcome)
	}
	order = nil
	if err := scheduleSteps(context.Background(), w, false, &outcome, func() error { order = append(order, "first run"); return nil }, ask(false)); err != nil || strings.Join(order, ",") != "first run,ask" {
		t.Fatalf("without a schedule: order %v, %v", order, err)
	}
}

func TestAnInterruptedFirstRunEndsSetupBeforeTheNextQuestion(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	asked := false
	err := scheduleSteps(ctx, &pipeline.StateDir{Path: t.TempDir()}, false, &setupOutcome{}, func() error {
		cancel()
		return nil
	}, func() (bool, time.Duration, error) {
		asked = true
		return true, time.Hour, nil
	})
	if !errors.Is(err, errSetupCancelled) || asked {
		t.Fatalf("Ctrl+C during the first review must stop setup: %v, asked %v", err, asked)
	}
}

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

// huh scrolls a multi-select to its first preselected option; when the
// saved choice sorts last, every other location must still be on screen.
func TestLocationPickerShowsEveryLocation(t *testing.T) {
	a := &setupAgent{
		Presence: agent.Presence{Agent: "claude"},
		Locations: []sessions.LocationActivity{
			{Source: "claude", Root: "/agent/.claude-infracost", Recent: 184},
			{Source: "claude", Root: "/agent/.claude", Recent: 105},
			{Source: "claude", Root: "/me/.claude", Recent: 3},
		},
		Selected: map[string]bool{"/me/.claude": true},
	}
	chosen := []string{}
	field := locationPicker(a, &chosen)
	field.Focus()
	field.Update(nil)
	view := field.View()
	for _, want := range []string{".claude-infracost", "/agent/.claude,", "/me/.claude", "Other…"} {
		if !strings.Contains(view, want) {
			t.Fatalf("picker hides %q:\n%s", want, view)
		}
	}
	if !reflect.DeepEqual(chosen, []string{"/me/.claude"}) {
		t.Fatalf("chosen = %v", chosen)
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

func TestSetupStepsRunOnlyInteractively(t *testing.T) {
	ran, err := runSetupStep("Step", true, func() error { t.Fatal("ran without a terminal"); return nil })
	if ran || err != nil {
		t.Fatal(ran, err)
	}
}
