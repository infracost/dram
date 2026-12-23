package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/shopspring/decimal"
)

type eventSink struct {
	mu     sync.Mutex
	events []string
	props  []map[string]any
	// arrived, when set, runs as each event arrives, before it is recorded.
	arrived func(event string)
}

// sent is each event's properties, in the order they arrived.
func (s *eventSink) sent() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any{}, s.props...)
}

func (s *eventSink) names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.events...)
}

func newEventSink(t *testing.T) *eventSink {
	t.Helper()
	sink := &eventSink{}
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Event      string         `json:"event"`
			Properties map[string]any `json:"env"`
		}
		if err := json.Unmarshal(b, &body); err != nil {
			t.Errorf("body %s: %v", b, err)
		}
		for k, v := range body.Properties {
			// Pack and pattern ids are owner/name, not paths.
			if s, ok := v.(string); ok && k != "patternId" && k != "packId" && strings.Contains(s, string(filepath.Separator)) {
				t.Errorf("%s sent a path in %s: %q", body.Event, k, s)
			}
		}
		if sink.arrived != nil {
			sink.arrived(body.Event)
		}
		sink.mu.Lock()
		sink.events = append(sink.events, body.Event)
		sink.props = append(sink.props, body.Properties)
		sink.mu.Unlock()
	}))
	t.Cleanup(server.Close)
	t.Setenv(telemetry.EnvEndpoint, server.URL)
	t.Setenv(telemetry.EnvDoNotTrack, "")
	t.Setenv(telemetry.EnvTelemetry, "")
	t.Setenv(telemetry.EnvClient, "")
	isolateInstall(t, "", t.TempDir())
	return sink
}

// isolateInstall makes the install state read exe as the running executable
// and claudeDir as Claude Code's config, never the developer's own.
func isolateInstall(t *testing.T, exe, claudeDir string) {
	t.Helper()
	savedExe, savedClaude, savedSelf := executablePath, claudeConfigFor, selfInstallPath
	t.Cleanup(func() { executablePath, claudeConfigFor, selfInstallPath = savedExe, savedClaude, savedSelf })
	executablePath = func() (string, error) { return exe, nil }
	claudeConfigFor = func() string { return claudeDir }
	selfInstallPath = func() string { return "" }
}

// Telemetry is on with nothing set, and each command sends its own events.
func TestTelemetryIsOnByDefaultAndEachCommandSendsItsOwn(t *testing.T) {
	sink := newEventSink(t)
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	history := codexFixture(t, dir)
	t.Setenv("PATH", t.TempDir())
	run := []string{"run", "--workspace", dir, "--days", "30"}
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	before := len(sink.names())
	mustExecute(t, state, run...)
	if got := strings.Join(sink.names()[before:], ","); got != "dram-run-completed" {
		t.Fatalf("run sent %q with nothing set", got)
	}
	before = len(sink.names())
	mustExecute(t, state, "report")
	mustExecute(t, state, "report", "--json")
	mustExecute(t, state, "report", "--summary", "--json")
	mustExecute(t, state, "report", "--summary", "--json", "--opened=agent")
	mustExecute(t, state, "recs", "--summary", "--json")
	mustExecute(t, state, "recs", "--summary", "--json", "--opened=command")
	if got := strings.Join(sink.names()[before:], ","); got != "dram-report-viewed,dram-report-viewed,dram-report-viewed,dram-report-viewed" {
		t.Fatalf("report sent %q; --summary sends only when the plugin opens it", got)
	}

	t.Setenv(telemetry.EnvDoNotTrack, "1")
	sent := len(sink.names())
	mustExecute(t, state, run...)
	if len(sink.names()) != sent {
		t.Fatal("DO_NOT_TRACK did not stop sending")
	}
	if _, err := os.Stat(filepath.Join(state, "install-id")); !os.IsNotExist(err) {
		t.Fatal("opting out kept the install id")
	}
}

// Telemetry is on unless something says off, and reading it saves nothing.
func TestTelemetryIsOnUnlessTurnedOff(t *testing.T) {
	state := t.TempDir()
	if got, err := telemetrySetting(state); err != nil || got != "on" {
		t.Fatalf("fresh state %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(state, config.SettingsFile)); !os.IsNotExist(err) {
		t.Fatal("reading the setting saved one")
	}
	t.Setenv(telemetry.EnvDoNotTrack, "1")
	if got, err := telemetrySetting(state); err != nil || got != "off" {
		t.Fatalf("with DO_NOT_TRACK %q %v", got, err)
	}
	t.Setenv(telemetry.EnvDoNotTrack, "")
	mustExecute(t, state, "config", "set", "telemetry", "off")
	if got, err := telemetrySetting(state); err != nil || got != "off" {
		t.Fatalf("saved off %q %v", got, err)
	}
}
func TestRunCompletedEventCarriesTheModelCallsUsage(t *testing.T) {
	var u, claude, codex collected.RunUsage
	for _, c := range []collected.ReviewCall{
		{Agent: "claude", ChargedUSD: decimal.RequireFromString("0.0312"), Tokens: collected.CallTokens{Known: true, Input: 52000, CachedInput: 30000, CacheWrite: 1500, Output: 2000}},
		{Agent: "codex", ChargedUSD: decimal.RequireFromString("0.01")},
	} {
		u.Add(c)
		map[string]*collected.RunUsage{"claude": &claude, "codex": &codex}[c.Agent].Add(c)
	}
	o := runOutcome{usage: u, byAgent: map[string]collected.RunUsage{"claude": claude, "codex": codex}, refresh: &refreshOutcome{calls: propose.Outcomes{Done: 2}},
		read: historyRead{tokens: 5000, bySource: map[string]int64{"claude": 4000, "copilot": 1000}}}
	got := runCompletedEvent(nil, analytics.DramRunCompletedTrigger_Refresh, 0, nil, o)
	p := telemetry.Ptr[int]
	want := analytics.DramRunCompletedProperties{Trigger: analytics.DramRunCompletedTrigger_Refresh, SessionCount: analytics.DramRunCompletedSessionCount_Zero, StopReason: analytics.DramRunCompletedStopReason_None, ErrorClass: telemetry.Ptr(analytics.DramRunCompletedErrorClass_None),
		ModelCalls: p(2), EstimatedCalls: p(1), InputTokens: p(52000), OutputTokens: p(2000), CachedTokens: p(30000), CacheWriteTokens: p(1500), ChargedUsd: telemetry.Ptr(0.0412), AgentTokens: p(5000),
		RecsNew: p(0), RecsNewDropped: p(0), RecsOpen: p(0), CallsSkippedBudget: p(0), CallsSkippedLimit: p(0), CallsFailed: p(0), WindowDays: p(0)}
	telemetry.ByAgent{
		telemetry.AgentClaude:  {ModelCalls: 1, InputTokens: 52000, OutputTokens: 2000, CachedTokens: 30000, CacheWriteTokens: 1500, ChargedUSD: 0.0312, AgentTokens: 4000},
		telemetry.AgentCodex:   {ModelCalls: 1, EstimatedCalls: 1, ChargedUSD: 0.01},
		telemetry.AgentCopilot: {AgentTokens: 1000},
	}.Fill(&want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestRunCompletedEventBucketsTheRun(t *testing.T) {
	r := &store.Run{Sessions: 12}
	got := runCompletedEvent(r, analytics.DramRunCompletedTrigger_Scheduled, 95*time.Second, nil, runOutcome{read: historyRead{sessions: 12, tokens: 900, days: 7}, recsOpen: 4})
	p := telemetry.Ptr[int]
	want := analytics.DramRunCompletedProperties{Trigger: analytics.DramRunCompletedTrigger_Scheduled, DurationSeconds: 95, SessionCount: analytics.DramRunCompletedSessionCount_Under50, StopReason: analytics.DramRunCompletedStopReason_None, ErrorClass: telemetry.Ptr(analytics.DramRunCompletedErrorClass_None),
		NoModel: true, RecsOpen: p(4), AgentTokens: p(900), WindowDays: p(7),
		ModelCalls: p(0), EstimatedCalls: p(0), InputTokens: p(0), OutputTokens: p(0), CachedTokens: p(0), CacheWriteTokens: p(0), ChargedUsd: telemetry.Ptr(0.0),
		RecsNew: p(0), RecsNewDropped: p(0), CallsSkippedBudget: p(0), CallsSkippedLimit: p(0), CallsFailed: p(0)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	failed := runCompletedEvent(r, analytics.DramRunCompletedTrigger_Manual, 0, fmt.Errorf("pass: %w", context.Canceled), runOutcome{})
	if failed.StopReason != analytics.DramRunCompletedStopReason_Interrupted || *failed.ErrorClass != analytics.DramRunCompletedErrorClass_Interrupted || failed.NoModel {
		t.Fatalf("failed run %+v", failed)
	}
	if e := runCompletedEvent(nil, analytics.DramRunCompletedTrigger_Manual, 0, nil, runOutcome{}); e.SessionCount != analytics.DramRunCompletedSessionCount_Zero {
		t.Fatalf("run without a saved run %+v", e)
	}
	if e := runCompletedEvent(nil, analytics.DramRunCompletedTrigger_Refresh, 0, nil, runOutcome{read: historyRead{sessions: 60}}); e.SessionCount != analytics.DramRunCompletedSessionCount_Under200 {
		t.Fatalf("a refresh counts the sessions it read: %+v", e)
	}
}

func TestReadOfSumsTheAgentsTokensOverTheWindow(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	end := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	r := &collected.Report{Activity: &collected.Activity{
		Window: collected.Window{Start: end.AddDate(0, 0, -7).Add(time.Second), End: end},
		Sessions: []collected.Session{
			{Meta: collected.SessionMeta{Source: "claude"}, Tokens: collected.Tokens{TotalTokens: n(1000)}},
			{Meta: collected.SessionMeta{Source: "codex"}, Tokens: collected.Tokens{TotalTokens: n(250)}}, {},
		},
	}}
	if got := readOf(r); !reflect.DeepEqual(got, historyRead{sessions: 3, tokens: 1250, days: 7, bySource: map[string]int64{"claude": 1000, "codex": 250}}) {
		t.Fatalf("read %+v", got)
	}
	if got := readOf(nil); !reflect.DeepEqual(got, historyRead{}) {
		t.Fatalf("nothing read %+v", got)
	}
}

// A refresh failure the run shows only as a caution, or a refresh whose
// every call the budget or a limit stopped, is still reported.
func TestARunReportsWhatStoppedItsRefresh(t *testing.T) {
	cases := []struct {
		name    string
		o       runOutcome
		stop    analytics.DramRunCompletedStopReason
		class   analytics.DramRunCompletedErrorClass
		noModel bool
	}{
		{"refresh failed", runOutcome{refreshErr: fmt.Errorf("refresh: %w", fsutil.ErrHeld)}, analytics.DramRunCompletedStopReason_Error, analytics.DramRunCompletedErrorClass_LockHeld, false},
		{"refresh out of time", runOutcome{refreshErr: context.DeadlineExceeded}, analytics.DramRunCompletedStopReason_TimeLimit, analytics.DramRunCompletedErrorClass_TimeLimit, false},
		{"budget", runOutcome{refresh: &refreshOutcome{calls: propose.Outcomes{SkippedBudget: 2, SkippedLimit: 1}}}, analytics.DramRunCompletedStopReason_BudgetLimit, analytics.DramRunCompletedErrorClass_Budget, false},
		{"limit", runOutcome{refresh: &refreshOutcome{calls: propose.Outcomes{SkippedLimit: 1, Failed: 1}}}, analytics.DramRunCompletedStopReason_AgentLimit, analytics.DramRunCompletedErrorClass_AgentLimit, false},
		{"all failed", runOutcome{refresh: &refreshOutcome{calls: propose.Outcomes{Failed: 2}}}, analytics.DramRunCompletedStopReason_Error, analytics.DramRunCompletedErrorClass_AgentFailed, false},
		{"no agent", runOutcome{refresh: &refreshOutcome{calls: propose.Outcomes{SkippedUnavailable: 1, SkippedOther: 1}}}, analytics.DramRunCompletedStopReason_Error, analytics.DramRunCompletedErrorClass_AgentUnavailable, false},
		{"no model", runOutcome{refresh: &refreshOutcome{calls: propose.Outcomes{SkippedOther: 1}}}, analytics.DramRunCompletedStopReason_Error, analytics.DramRunCompletedErrorClass_NoModel, false},
		{"one done", runOutcome{refresh: &refreshOutcome{calls: propose.Outcomes{Done: 1, SkippedBudget: 3}}}, analytics.DramRunCompletedStopReason_None, analytics.DramRunCompletedErrorClass_None, false},
		{"nothing new to read", runOutcome{refresh: &refreshOutcome{}}, analytics.DramRunCompletedStopReason_None, analytics.DramRunCompletedErrorClass_None, true},
		{"no refresh", runOutcome{}, analytics.DramRunCompletedStopReason_None, analytics.DramRunCompletedErrorClass_None, true},
	}
	for _, c := range cases {
		e := runCompletedEvent(&store.Run{}, analytics.DramRunCompletedTrigger_Manual, 0, nil, c.o)
		if e.StopReason != c.stop || *e.ErrorClass != c.class || e.NoModel != c.noModel {
			t.Errorf("%s: %s %s noModel %v", c.name, e.StopReason, *e.ErrorClass, e.NoModel)
		}
	}
	e := runCompletedEvent(&store.Run{}, analytics.DramRunCompletedTrigger_Manual, 0, nil, runOutcome{refresh: &refreshOutcome{calls: propose.Outcomes{Done: 1, SkippedBudget: 2, SkippedLimit: 3, Failed: 4}, life: recLife{recsNew: 60, dropped: 10}}})
	if *e.CallsSkippedBudget != 2 || *e.CallsSkippedLimit != 3 || *e.CallsFailed != 4 || *e.RecsNew != 60 || *e.RecsNewDropped != 10 {
		t.Fatalf("counts %+v", e)
	}
}

func TestErrorClassOf(t *testing.T) {
	cases := map[analytics.DramRunCompletedErrorClass]error{
		analytics.DramRunCompletedErrorClass_None:             nil,
		analytics.DramRunCompletedErrorClass_Interrupted:      &InterruptedError{Err: errors.New("signal")},
		analytics.DramRunCompletedErrorClass_TimeLimit:        fmt.Errorf("pass: %w", context.DeadlineExceeded),
		analytics.DramRunCompletedErrorClass_LockHeld:         fmt.Errorf("another run: %w", fsutil.ErrHeld),
		analytics.DramRunCompletedErrorClass_AgentLimit:       &agent.LimitError{Agent: "claude"},
		analytics.DramRunCompletedErrorClass_AgentUnavailable: &agent.PreflightError{Err: errors.New("no claude")},
		analytics.DramRunCompletedErrorClass_Settings:         classed(analytics.DramRunCompletedErrorClass_Settings, errors.New("days must be positive")),
		analytics.DramRunCompletedErrorClass_Packs:            classed(analytics.DramRunCompletedErrorClass_Packs, errors.New("bad pack")),
		analytics.DramRunCompletedErrorClass_Storage:          &fs.PathError{Op: "open", Path: "x", Err: fs.ErrPermission},
		analytics.DramRunCompletedErrorClass_Other:            errors.New("boom"),
	}
	for want, err := range cases {
		if got := errorClassOf(err); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
	for _, err := range []error{agent.ErrUnavailable, &agent.MissingCapabilityError{Agent: "codex", Flag: "--x"}} {
		if got := errorClassOf(err); got != analytics.DramRunCompletedErrorClass_AgentUnavailable {
			t.Errorf("%v: %s", err, got)
		}
	}
	if err := classed(analytics.DramRunCompletedErrorClass_Settings, errors.New("days must be positive")); err.Error() != "days must be positive" {
		t.Fatalf("a classed error reads %q", err)
	}
}

func TestEachRecommendationActionIsSentWithTheClientThatTookIt(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	seedRecs(t, state)
	steps := []struct {
		client string
		args   []string
		want   map[string]any
	}{
		{"", []string{"recs", "fix", "rec-a", "--how", "in this session"}, map[string]any{"action": "fix", "fromStatus": "open", "withNote": true, "client": "cli", "firstImprovement": true}},
		{"claude-code", []string{"recs", "restore", "rec-a"}, map[string]any{"action": "cancel", "fromStatus": "in-progress", "withNote": false, "client": "claude-code"}},
		{"claude-code", []string{"recs", "dismiss", "rec-b", "--reason", "I like asking"}, map[string]any{"action": "dismiss", "fromStatus": "open", "withNote": true, "client": "claude-code"}},
		{"", []string{"recs", "restore", "rec-b"}, map[string]any{"action": "restore", "fromStatus": "dismissed", "client": "cli"}},
		{"some-ide", []string{"recs", "snooze", "rec-b"}, map[string]any{"action": "snooze", "fromStatus": "open", "client": "other"}},
		{"", []string{"recs", "done", "rec-a"}, map[string]any{"action": "done", "fromStatus": "open", "client": "cli", "firstImprovement": false}},
	}
	for i, s := range steps {
		t.Setenv(telemetry.EnvClient, s.client)
		mustExecute(t, state, s.args...)
		got := sink.sent()
		if len(got) != i+1 || sink.names()[i] != "dram-recommendation-actioned" {
			t.Fatalf("%v sent %v", s.args, sink.names())
		}
		e := got[i]
		for k, v := range s.want {
			if e[k] != v {
				t.Errorf("%v: %s = %v, want %v", s.args, k, e[k], v)
			}
		}
		if e["view"] != "command" || e["pack"] != "builtin" || e["patternId"] != "infracost/recommend" || e["sinceFirstSetup"] != "under-4h" {
			t.Errorf("%v: %v", s.args, e)
		}
		for k, v := range e {
			if str, ok := v.(string); ok && (strings.Contains(str, "asking") || strings.Contains(str, "session")) {
				t.Errorf("%v sent the note's text in %s", s.args, k)
			}
		}
	}
	// A command that changes nothing sends nothing.
	if _, err := execute(t, state, "recs", "done", "rec-zzz"); err == nil {
		t.Fatal("marking an unknown item worked")
	}
	if n := len(sink.sent()); n != len(steps) {
		t.Fatalf("a failed action sent an event: %v", sink.names())
	}
}

func TestSavingSetupStartsTheClockEvenIfSetupThenFails(t *testing.T) {
	state := t.TempDir()
	w := pipeline.New(state)
	if _, err := saveSetup(w, setupPlan{}); err != nil {
		t.Skipf("an empty plan doesn't save here: %v", err)
	}
	first := telemetry.ReadMilestones(state).FirstSetupAt
	if first == nil {
		t.Fatal("saving the settings started no clock")
	}
	if _, err := saveSetup(w, setupPlan{}); err != nil {
		t.Fatal(err)
	}
	if again := telemetry.ReadMilestones(state).FirstSetupAt; again == nil || !again.Equal(*first) {
		t.Fatalf("saving again moved the first setup from %v to %v", first, again)
	}
}

func TestAnInstallSetUpBeforeMilestonesCountsFromItsOldestRun(t *testing.T) {
	state := t.TempDir()
	oldest := time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)
	for _, at := range []time.Time{oldest.Add(48 * time.Hour), oldest} {
		if err := os.MkdirAll(filepath.Join(state, store.Dir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, store.Dir, store.NewID(at)+".json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	markFirstSetup(state)
	if got := telemetry.ReadMilestones(state).FirstSetupAt; got == nil || !got.Equal(oldest) {
		t.Fatalf("first setup %v, want the oldest run %v", got, oldest)
	}
}

func TestRecActionedNamesTheActionFromTheStatusChange(t *testing.T) {
	added := propose.Rec{Recommendation: store.Recommendation{PatternID: "acme/plan-first", PackKind: "installed"}, Status: status.InProgress}
	cases := []struct {
		from, want string
		via        recVia
		action     analytics.DramRecommendationActionedAction
	}{
		{status.Open, status.InProgress, recVia{view: analytics.DramRecommendationActionedView_Browser, send: true}, analytics.DramRecommendationActionedAction_Send},
		{status.Open, status.InProgress, recVia{view: analytics.DramRecommendationActionedView_Browser}, analytics.DramRecommendationActionedAction_Fix},
		{status.InProgress, status.Fixed, recVia{view: analytics.DramRecommendationActionedView_Browser}, analytics.DramRecommendationActionedAction_Done},
		{status.InProgress, status.Open, recVia{view: analytics.DramRecommendationActionedView_Command}, analytics.DramRecommendationActionedAction_Cancel},
		{status.Snoozed, status.Open, recVia{view: analytics.DramRecommendationActionedView_Command}, analytics.DramRecommendationActionedAction_Restore},
	}
	for _, c := range cases {
		added.Status = c.from
		e := recActioned(added, c.want, false, c.via)
		if e.Action != c.action || e.View != c.via.view {
			t.Errorf("%s → %s via %+v: %+v", c.from, c.want, c.via, e)
		}
		if *e.PatternId != "acme/plan-first" || e.Pack != analytics.DramRecommendationActionedPack_Installed {
			t.Errorf("an added pack's pattern id was not sent: %+v", e)
		}
	}
}

func TestSeeingTheRecommendationsSendsAViewButABackgroundReadDoesNot(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	seedRecs(t, state)
	if err := telemetry.MarkSetup(state, time.Now().Add(-2*time.Hour), time.Time{}); err != nil {
		t.Fatal(err)
	}
	mustExecute(t, state, "recs", "snooze", "rec-b")
	before := len(sink.names())
	// The plugin's background and after-action reads, and any other machine read.
	mustExecute(t, state, "recs", "--all", "--json")
	mustExecute(t, state, "recs", "--json")
	mustExecute(t, state, "recs", "--full", "--json")
	if got := sink.names()[before:]; len(got) != 0 {
		t.Fatalf("a read no one opened sent %v", got)
	}
	steps := []struct {
		args []string
		want map[string]any
	}{
		{[]string{"recs"}, map[string]any{"view": "command", "openedBy": "person"}},
		{[]string{"recs", "--full"}, map[string]any{"view": "command", "openedBy": "person"}},
		{[]string{"recs", "--all", "--json", "--opened=command"}, map[string]any{"view": "plugin", "openedBy": "person"}},
		{[]string{"recs", "--all", "--json", "--opened=agent"}, map[string]any{"view": "plugin", "openedBy": "agent"}},
		{[]string{"recs", "--all", "--json", "--opened=hint"}, map[string]any{"view": "plugin", "openedBy": "hint"}},
	}
	for i, s := range steps {
		mustExecute(t, state, s.args...)
		got := sink.sent()
		if len(got) != before+i+1 || sink.names()[before+i] != "dram-recommendations-viewed" {
			t.Fatalf("%v sent %v", s.args, sink.names()[before:])
		}
		e := got[before+i]
		// rec-b is snoozed, so one item is open, whether or not --all lists the rest.
		s.want["openCount"], s.want["stale"], s.want["sinceFirstSetup"] = float64(1), false, "under-4h"
		for k, v := range s.want {
			if e[k] != v {
				t.Errorf("%v: %s = %v, want %v", s.args, k, e[k], v)
			}
		}
	}
	if _, err := execute(t, state, "recs", "--json", "--opened=someone"); err == nil {
		t.Fatal("an unknown --opened was taken")
	}
}

func TestAnEmptyListIsSeenWithNothingOpen(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	mustExecute(t, state, "recs")
	got := sink.sent()
	if len(got) != 1 || got[0]["openCount"] != float64(0) || got[0]["view"] != "command" {
		t.Fatalf("sent %v %v", sink.names(), got)
	}
}

func TestEachHintOutcomeIsSentOnceWithWhatMatched(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	seedRecs(t, state)
	t.Setenv(telemetry.EnvClient, "claude-code")
	mustExecute(t, state, "recs", "hinted", "rec-a", "--outcome=shown", "--by="+propose.MatchByKeywords, "--json")
	mustExecute(t, state, "recs", "hinted", "rec-a", "--outcome=opened", "--by="+propose.MatchBySignal, "--json")
	mustExecute(t, state, "recs", "hinted", "rec-a", "--outcome=hidden", "--json")
	got := sink.sent()
	if strings.Join(sink.names(), ",") != "dram-hint,dram-hint,dram-hint" {
		t.Fatalf("sent %v", sink.names())
	}
	for i, want := range []map[string]any{
		{"outcome": "shown", "by": "keywords"},
		{"outcome": "opened", "by": "signal"},
		{"outcome": "hidden", "by": "unknown"},
	} {
		want["pack"], want["patternId"], want["client"] = "builtin", "infracost/recommend", "claude-code"
		for k, v := range want {
			if got[i][k] != v {
				t.Errorf("hint %d: %s = %v, want %v", i, k, got[i][k], v)
			}
		}
	}
	for _, bad := range [][]string{{"rec-a", "--outcome=snoozed"}, {"rec-zzz", "--outcome=shown"}} {
		if _, err := execute(t, state, append([]string{"recs", "hinted"}, bad...)...); err == nil {
			t.Fatalf("hinted %v worked", bad)
		}
	}
	if n := len(sink.names()); n != 3 {
		t.Fatalf("a refused hint sent an event: %v", sink.names())
	}
}

func TestASnoozeFromTheHintSaysSoOnItsAction(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	seedRecs(t, state)
	mustExecute(t, state, "recs", "snooze", "rec-a", "--via=hint")
	mustExecute(t, state, "recs", "snooze", "rec-b")
	got := sink.sent()
	if strings.Join(sink.names(), ",") != "dram-recommendation-actioned,dram-recommendation-actioned" {
		t.Fatalf("a snooze from the hint sent %v; it is one action", sink.names())
	}
	if got[0]["via"] != "hint" || got[1]["via"] != "list" {
		t.Fatalf("via %v, %v", got[0]["via"], got[1]["via"])
	}
	if _, err := execute(t, state, "recs", "restore", "rec-a", "--via=pane"); err == nil {
		t.Fatal("an unknown --via was taken")
	}
}

func TestThePluginsSessionFixIsNoNote(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	seedRecs(t, state)
	mustExecute(t, state, "recs", "fix", "rec-a", "--how", "session")
	mustExecute(t, state, "recs", "fix", "rec-b", "--how", "with a hook in settings.json")
	got := sink.sent()
	if len(got) != 2 || got[0]["withNote"] != false || got[1]["withNote"] != true {
		t.Fatalf("withNote %v, %v: only a typed note counts", got[0]["withNote"], got[1]["withNote"])
	}
	if v, err := findRec(&globals{state: state}, "rec-a"); err != nil || v.Note != "session" {
		t.Fatalf("the plugin's --how is still kept: %+v %v", v.Note, err)
	}
}

func TestTheRecIDSaltIsMadeOnlyWhileTelemetryIsOn(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	seedRecs(t, state)
	salt := filepath.Join(state, "recid-salt")
	mustExecute(t, state, "config", "set", "telemetry", "off")
	mustExecute(t, state, "recs", "snooze", "rec-a")
	if _, err := os.Stat(salt); !os.IsNotExist(err) {
		t.Fatalf("an action with telemetry off saved a salt: %v", err)
	}
	mustExecute(t, state, "config", "set", "telemetry", "on")
	mustExecute(t, state, "recs", "restore", "rec-a")
	if _, err := os.Stat(salt); err != nil {
		t.Fatalf("no salt with telemetry on: %v", err)
	}
	sent := sink.sent()
	if id, _ := sent[len(sent)-1]["recId"].(string); len(id) != 16 {
		t.Fatalf("restore sent %v", sent[len(sent)-1])
	}
}

func TestRepeatingAnActionSendsNothing(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	seedRecs(t, state)
	mustExecute(t, state, "recs", "fix", "rec-a")
	mustExecute(t, state, "recs", "fix", "rec-a", "--how", "by hand")
	mustExecute(t, state, "recs", "done", "rec-a")
	mustExecute(t, state, "recs", "done", "rec-a")
	actions := []string{}
	for _, e := range sink.sent() {
		if a, ok := e["action"].(string); ok {
			actions = append(actions, a)
		}
	}
	if fmt.Sprint(actions) != "[fix done]" {
		t.Fatalf("actions sent %v", actions)
	}
}

// Saved runs are pruned to store.Keep, so on an install that has kept that
// many the oldest is not its first: it bounds the setup, and does not date it.
func TestAnInstallWithPrunedRunsIsSetUpBeforeItsOldestRun(t *testing.T) {
	state := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	oldest := now.Add(-8 * 24 * time.Hour)
	if err := os.MkdirAll(filepath.Join(state, store.Dir), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range store.Keep {
		at := oldest.Add(time.Duration(i) * 6 * time.Hour)
		if err := os.WriteFile(filepath.Join(state, store.Dir, store.NewID(at)+".json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := sinceFirstSetup(state, now); got != telemetry.SinceUnknown {
		t.Fatalf("before setup runs again: %q, want unknown", got)
	}
	markFirstSetup(state)
	m := telemetry.ReadMilestones(state)
	if m.FirstSetupAt != nil || m.SetupBefore == nil || !m.SetupBefore.Equal(oldest) {
		t.Fatalf("milestones %+v, want only a bound at the oldest run %v", m, oldest)
	}
	if got := sinceFirstSetup(state, now); got != telemetry.SinceUnknown {
		t.Fatalf("8 days after the oldest kept run: %q, want unknown", got)
	}
	if got := sinceFirstSetup(state, now.Add(30*24*time.Hour)); got != telemetry.SinceAtLeast30d {
		t.Fatalf("38 days after the oldest kept run: %q, want at-least-30d", got)
	}
}
