package cmds

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/shopspring/decimal"
)

type eventSink struct {
	mu     sync.Mutex
	events []string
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
			if s, ok := v.(string); ok && strings.Contains(s, string(filepath.Separator)) {
				t.Errorf("%s sent a path in %s: %q", body.Event, k, s)
			}
		}
		sink.mu.Lock()
		sink.events = append(sink.events, body.Event)
		sink.mu.Unlock()
	}))
	t.Cleanup(server.Close)
	t.Setenv(telemetry.EnvEndpoint, server.URL)
	t.Setenv(telemetry.EnvDoNotTrack, "")
	t.Setenv(telemetry.EnvTelemetry, "")
	return sink
}

func TestTelemetryWaitsForConsentAndEachCommandSendsItsOwn(t *testing.T) {
	sink := newEventSink(t)
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	history := codexFixture(t, dir)
	t.Setenv("PATH", t.TempDir())
	run := []string{"run", "--workspace", dir, "--days", "30"}
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	mustExecute(t, state, run...)
	mustExecute(t, state, "report")
	if n := len(sink.names()); n != 0 {
		t.Fatalf("sent %d before the question was answered", n)
	}
	if _, err := os.Stat(filepath.Join(state, "install-id")); err == nil {
		t.Fatal("an install id was made before consent")
	}

	mustExecute(t, state, "config", "set", "telemetry", "on")
	mustExecute(t, state, run...)
	if got := strings.Join(sink.names(), ","); got != "dram-run-completed" {
		t.Fatalf("run sent %q", got)
	}
	mustExecute(t, state, "report")
	mustExecute(t, state, "report", "--json")
	mustExecute(t, state, "report", "--summary", "--json")
	mustExecute(t, state, "report", "--summary", "--json", "--opened=agent")
	mustExecute(t, state, "recs", "--summary", "--json")
	mustExecute(t, state, "recs", "--summary", "--json", "--opened=command")
	if got := strings.Join(sink.names()[1:], ","); got != "dram-report-viewed,dram-report-viewed,dram-report-viewed,dram-report-viewed" {
		t.Fatalf("report sent %q; --summary sends only when the plugin opens it", got)
	}

	sent := len(sink.names())

	t.Setenv(telemetry.EnvDoNotTrack, "1")
	mustExecute(t, state, run...)
	if len(sink.names()) != sent {
		t.Fatal("DO_NOT_TRACK did not stop sending")
	}
	if _, err := os.Stat(filepath.Join(state, "install-id")); !os.IsNotExist(err) {
		t.Fatal("opting out kept the install id")
	}
}

func TestSetupYesLeavesTelemetryUnanswered(t *testing.T) {
	state := t.TempDir()
	if got, err := telemetrySetting(state); err != nil || got != "unanswered" {
		t.Fatalf("fresh state %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(state, config.SettingsFile)); !os.IsNotExist(err) {
		t.Fatal("reading the answer saved one")
	}
	mustExecute(t, state, "config", "set", "telemetry", "on")
	if got, err := telemetrySetting(state); err != nil || got != "on" {
		t.Fatalf("saved answer %q %v", got, err)
	}
}
func TestRunCompletedEventCarriesTheModelCallsUsage(t *testing.T) {
	var u collected.RunUsage
	u.Add(collected.ReviewCall{ChargedUSD: decimal.RequireFromString("0.0312"), Tokens: collected.CallTokens{Known: true, Input: 52000, CachedInput: 30000, CacheWrite: 1500, Output: 2000}})
	u.Add(collected.ReviewCall{ChargedUSD: decimal.RequireFromString("0.01")})
	got := runCompletedEvent(nil, telemetry.TriggerRefresh, 0, nil, u)
	want := telemetry.RunCompleted{Trigger: telemetry.TriggerRefresh, SessionCount: telemetry.SessionsZero, StopReason: telemetry.StopNone,
		ModelCalls: 2, EstimatedCalls: 1, InputTokens: 52000, OutputTokens: 2000, CachedTokens: 30000, CacheWriteTokens: 1500, ChargedUSD: 0.0412}
	if got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestRunCompletedEventBucketsTheRun(t *testing.T) {
	r := &store.Run{Sessions: 12}
	got := runCompletedEvent(r, telemetry.TriggerScheduled, 95*time.Second, nil, collected.RunUsage{})
	want := telemetry.RunCompleted{Trigger: telemetry.TriggerScheduled, DurationSeconds: 95, SessionCount: telemetry.SessionsUnder50, StopReason: telemetry.StopNone}
	if got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	failed := runCompletedEvent(r, telemetry.TriggerManual, 0, fmt.Errorf("pass: %w", context.Canceled), collected.RunUsage{})
	if failed.StopReason != telemetry.StopInterrupted {
		t.Fatalf("failed run %+v", failed)
	}
	if e := runCompletedEvent(nil, telemetry.TriggerManual, 0, nil, collected.RunUsage{}); e.SessionCount != telemetry.SessionsZero {
		t.Fatalf("run without a saved run %+v", e)
	}
}
