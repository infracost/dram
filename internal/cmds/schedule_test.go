package cmds

import (
	"context"
	"fmt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
)

// A scheduled run records a pass from the saved settings.
func TestScheduledRunRecordsAPass(t *testing.T) {
	state := t.TempDir()
	empty := t.TempDir()
	mustExecute(t, state, "config", "set", "agents.claude.locations", filepath.Join(empty, "none"))
	mustExecute(t, state, "config", "set", "agents.codex.locations", filepath.Join(empty, "none"))
	mustExecute(t, state, "config", "set", "schedule.every", "2h")
	mustExecute(t, state, "run", "--scheduled")
	data, err := os.ReadFile(filepath.Join(state, "service", "last-run.json"))
	if err != nil || !strings.Contains(string(data), `"status": "complete"`) {
		t.Fatal(err, string(data))
	}
	out := mustExecute(t, state, "schedule", "--json")
	if !strings.Contains(out, `"last_run"`) {
		t.Fatal(out)
	}
}

// Only another run holding the state directory skips a scheduled run;
// anything else that stops it starting is recorded as a failure.
func TestAScheduledRunThatCannotStartIsRecordedUnlessAnotherRunHoldsTheState(t *testing.T) {
	empty := t.TempDir()
	setup := func() string {
		state := t.TempDir()
		mustExecute(t, state, "config", "set", "agents.claude.locations", filepath.Join(empty, "none"))
		mustExecute(t, state, "config", "set", "agents.codex.locations", filepath.Join(empty, "none"))
		return state
	}
	lastRun := func(state string) string {
		data, _ := os.ReadFile(filepath.Join(state, "service", "last-run.json"))
		return string(data)
	}

	held := setup()
	release, err := fsutil.LockState(held, "run")
	if err != nil {
		t.Fatal(err)
	}
	_, err = execute(t, held, "run", "--scheduled")
	release()
	if err != nil || lastRun(held) != "" {
		t.Fatalf("a run held elsewhere is skipped quietly: %v %s", err, lastRun(held))
	}

	broken := setup()
	// A directory where the lock file goes cannot be locked at all.
	if err := os.MkdirAll(filepath.Join(broken, "run.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, broken, "run", "--scheduled"); err == nil || !strings.Contains(lastRun(broken), `"status": "failed"`) {
		t.Fatalf("a run that cannot start is a recorded failure: %v %s", err, lastRun(broken))
	}

	// Settings that cannot be read, and an earlier version's settings that
	// were not moved, are recorded failures too.
	for _, file := range []string{config.SettingsFile, "config.json"} {
		unreadable := t.TempDir()
		if err := os.WriteFile(filepath.Join(unreadable, file), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := execute(t, unreadable, "run", "--scheduled"); err == nil || !strings.Contains(lastRun(unreadable), `"status": "failed"`) {
			t.Fatalf("%s that cannot be read is a recorded failure: %v %s", file, err, lastRun(unreadable))
		}
	}
}

func TestScheduleOnInstallsTheNewInvocation(t *testing.T) {
	state := t.TempDir()
	mustExecute(t, state, "config", "set", "name", "Fixture")
	var got time.Duration
	saved := scheduleOn
	t.Cleanup(func() { scheduleOn = saved })
	scheduleOn = func(_ context.Context, s string, every time.Duration) (*collected.ScheduleOnResult, error) {
		if s != state {
			t.Fatal(s)
		}
		got = every
		return &collected.ScheduleOnResult{IntervalSeconds: int64(every.Seconds())}, nil
	}
	mustExecute(t, state, "schedule", "on", "--every", "3h")
	if got != 3*time.Hour {
		t.Fatal(got)
	}
	if strings.TrimSpace(mustExecute(t, state, "config", "get", "schedule.every")) != "3h" {
		t.Fatal("--every not saved")
	}
	if _, err := execute(t, state, "schedule", "on", "--every", "1m"); err == nil {
		t.Fatal("--every below 15m accepted")
	}
}

// schedule on --every as the first command after an upgrade still moves the
// earlier version's settings, which the schedule needs.
func TestScheduleOnEveryMovesEarlierSettingsFirst(t *testing.T) {
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "config.json"), []byte(`{"schema_version":2,"settings":{"name":"Pat"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := scheduleOn
	t.Cleanup(func() { scheduleOn = saved })
	scheduleOn = func(_ context.Context, s string, every time.Duration) (*collected.ScheduleOnResult, error) {
		if _, err := os.Stat(filepath.Join(s, config.SettingsFile)); err != nil {
			t.Fatalf("settings not moved before the schedule: %v", err)
		}
		return &collected.ScheduleOnResult{IntervalSeconds: int64(every.Seconds())}, nil
	}
	mustExecute(t, state, "schedule", "on", "--every", "3h")
}

// A scheduler starts run elsewhere with a minimal environment, so everything
// must come from the saved settings.
func TestScheduledRunUsesSavedSourceLocations(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	workspace, history, account, state := filepath.Join(base, "ws"), filepath.Join(base, "hist"), filepath.Join(base, "acct"), filepath.Join(base, "state")
	catalogtest.Seed(t, state)
	session := filepath.Join(history, ".claude", "projects", "p", "s.jsonl")
	for _, dir := range []string{workspace, account, filepath.Dir(session)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	rows := []string{
		`{"type":"user","uuid":"u1","sessionId":"s","cwd":"WS","timestamp":"2026-10-08T00:00:00Z","message":{"role":"user","content":"Fix the importer"}}`,
		`{"type":"assistant","uuid":"a1","sessionId":"s","cwd":"WS","timestamp":"2026-10-08T00:01:00Z","message":{"id":"m1","role":"assistant","model":"claude-sonnet-5","content":[{"type":"text","text":"Fixed."}],"usage":{"input_tokens":100,"output_tokens":5}}}`,
	}
	if err := os.WriteFile(session, []byte(strings.ReplaceAll(strings.Join(rows, "\n"), "WS", workspace)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(base, "invocation.txt")
	agent := filepath.Join(base, "agents", "my-claude")
	_ = os.MkdirAll(filepath.Dir(agent), 0o700)
	script := "#!/bin/sh\ncase \"$*\" in *--help*) echo '--model --output-format --safe-mode --no-session-persistence --tools --json-schema'; exit 0;; esac\ncat >/dev/null\n{ echo \"first=$1\"; echo \"config=$CLAUDE_CONFIG_DIR\"; } > " + record + "\necho '{\"type\":\"result\",\"is_error\":true,\"result\":\"fixture stop\"}'\n"
	if err := os.WriteFile(agent, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][]string{{"sources", "claude"}, {"agents.claude.locations", filepath.Join(history, ".claude")}, {"agents.claude.binary", agent}, {"agents.claude.account_dir", account}, {"agents.claude.args", "--as=me"}, {"limits.parallel_calls", "1"}} {
		mustExecute(t, state, append([]string{"config", "set"}, kv...)...)
	}
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(base, "wrong-account"))
	mustExecute(t, state, "run", "--scheduled")
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal("saved agent binary was not run:", err)
	}
	if !strings.Contains(string(got), "first=--as=me") || !strings.Contains(string(got), "config="+account) {
		t.Fatal(string(got))
	}
}

// Each history location is analyzed by its own account: a non-standard root
// defaults to itself.
func TestScheduledRunAnalyzesEachLocationWithItsOwnAccount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	catalogtest.Seed(t, state)
	personal, work := filepath.Join(home, ".claude-personal"), filepath.Join(home, ".claude-work")
	for i, root := range []string{personal, work} {
		session := filepath.Join(root, "projects", "p", "s.jsonl")
		if err := os.MkdirAll(filepath.Dir(session), 0o700); err != nil {
			t.Fatal(err)
		}
		row := fmt.Sprintf(`{"type":"user","uuid":"u%d","sessionId":"s%d","cwd":%q,"timestamp":"2026-10-08T00:00:00Z","message":{"role":"user","content":"Fix importer %d"}}`, i, i, base, i)
		if err := os.WriteFile(session, []byte(row+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	record := filepath.Join(base, "invocation.txt")
	agent := filepath.Join(base, "agents", "claude")
	_ = os.MkdirAll(filepath.Dir(agent), 0o700)
	script := "#!/bin/sh\ncase \"$*\" in *--help*) echo '--model --output-format --safe-mode --no-session-persistence --tools --json-schema'; exit 0;; esac\ncat >/dev/null\necho \"config=$CLAUDE_CONFIG_DIR\" >> " + record + "\necho '{\"type\":\"result\",\"is_error\":true,\"result\":\"fixture stop\"}'\n"
	if err := os.WriteFile(agent, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, kv := range [][]string{{"sources", "claude"}, {"agents.claude.locations", personal, work}, {"agents.claude.binary", agent}, {"limits.parallel_calls", "4"}} {
		mustExecute(t, state, append([]string{"config", "set"}, kv...)...)
	}
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(base, "wrong-account"))
	mustExecute(t, state, "run", "--scheduled")
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal("agent was not run:", err)
	}
	if !strings.Contains(string(got), "config="+personal+"\n") || !strings.Contains(string(got), "config="+work+"\n") || strings.Contains(string(got), "wrong-account") {
		t.Fatal(string(got))
	}
}

func TestScheduleOnKeepsTheIntervalWhenInstallFails(t *testing.T) {
	state := t.TempDir()
	mustExecute(t, state, "config", "set", "schedule.every", "2h")
	saved := scheduleOn
	t.Cleanup(func() { scheduleOn = saved })
	scheduleOn = func(context.Context, string, time.Duration) (*collected.ScheduleOnResult, error) {
		return nil, fmt.Errorf("fixture install failure")
	}
	if _, err := execute(t, state, "schedule", "on", "--every", "5h"); err == nil {
		t.Fatal("install failure not reported")
	}
	if got := strings.TrimSpace(mustExecute(t, state, "config", "get", "schedule.every")); got != "2h" {
		t.Fatalf("schedule.every = %s after a failed install", got)
	}
}

// A review in progress is reported on the list the Claude Code plugin reads,
// until it ends or its time limit has passed.
func TestAReviewInProgressIsReported(t *testing.T) {
	list := func(t *testing.T, state string) string {
		return mustExecute(t, state, "recommendations", "--all", "--json")
	}
	t.Run("no review", func(t *testing.T) {
		assert.NotContains(t, list(t, t.TempDir()), `"reviewing"`)
	})
	t.Run("running, then ended", func(t *testing.T) {
		state := t.TempDir()
		done := markReviewRunning(state, time.Now(), 15*time.Minute)
		assert.Contains(t, list(t, state), `"reviewing":true`)
		done()
		assert.NotContains(t, list(t, state), `"reviewing"`)
	})
	t.Run("only the first is reported as the first", func(t *testing.T) {
		state := t.TempDir()
		first := markReviewRunning(state, time.Now(), 15*time.Minute)
		assert.Contains(t, list(t, state), `"first_review":true`)
		first()
		// The list has no refresh time, as after a review whose refresh failed.
		second := markReviewRunning(state, time.Now(), 15*time.Minute)
		defer second()
		got := list(t, state)
		assert.Contains(t, got, `"reviewing":true`)
		assert.NotContains(t, got, `"first_review"`)
	})
	t.Run("past its time limit", func(t *testing.T) {
		state := t.TempDir()
		markReviewRunning(state, time.Now().Add(-time.Hour), 15*time.Minute)
		assert.False(t, reviewRunning(state, time.Now()))
	})
	t.Run("one started inside another leaves the first's record", func(t *testing.T) {
		state := t.TempDir()
		now := time.Now()
		outer := markReviewRunning(state, now, 15*time.Minute)
		markReviewRunning(state, now.Add(time.Minute), 15*time.Minute)()
		require.True(t, reviewRunning(state, now.Add(2*time.Minute)))
		outer()
		assert.False(t, reviewRunning(state, now.Add(2*time.Minute)))
	})
}
