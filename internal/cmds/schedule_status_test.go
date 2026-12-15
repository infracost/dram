package cmds

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/testutil"
)

var serviceStamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(\+00:00|Z)?`)

func serviceGolden(t *testing.T, name, got string) {
	t.Helper()
	testutil.Golden(t, filepath.Join("testdata", "schedule", name), got)
}

func passFixtures() []struct {
	name string
	run  *store.Run
	err  error
} {
	return []struct {
		name string
		run  *store.Run
		err  error
	}{
		{"failed", nil, fmt.Errorf("boom")},
		{"no-run", nil, nil},
		{"complete", &store.Run{SchemaVersion: store.SchemaVersion, Recommendations: []store.Recommendation{}}, nil},
		{"findings", &store.Run{SchemaVersion: store.SchemaVersion, Recommendations: []store.Recommendation{
			{PatternID: "fixture/one", Status: store.Opportunity},
			{PatternID: "fixture/two", Status: store.Met},
		}}, nil},
	}
}

func TestScheduledRunRecordsAndStatusKeepTheirJSON(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state with space")
	scrub := func(s string) string {
		return serviceStamp.ReplaceAllString(strings.ReplaceAll(s, state, "$STATE"), "<TIME>")
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(config.ServiceDir(state), name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, pass := range passFixtures() {
		if err := recordScheduledRun(state, time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC), pass.run, pass.err); err != nil {
			t.Fatal(err)
		}
		serviceGolden(t, "last-run."+pass.name+".json", scrub(read("last-run.json")))
	}
	serviceGolden(t, "service.log", scrub(read("service.log")))
	if err := fsutil.AtomicBytes(filepath.Join(state, "usage.json"), []byte(`{"version":1,"limits":{"codex:/h":{"agent":"codex","resets_at":"2099-01-01T00:00:00Z","detail":"limit","observed_at":"2026-10-01T00:00:00Z"}}}`)); err != nil {
		t.Fatal(err)
	}
	var scheduler collected.ScheduleStatus
	osView := `{"installation":{"command":["$EXE","run","--scheduled","--state-dir","$STATE"],"installed_at":"2026-10-09T08:00:00+00:00","interval_seconds":21600,"mechanism":"systemd"},"installed":true,"next_run":"Fri 2026-10-09 12:00:00 UTC","platform":"linux","scheduler_loaded":true,"state_dir":"$STATE"}`
	if err := json.Unmarshal([]byte(osView), &scheduler); err != nil {
		t.Fatal(err)
	}
	previous := schedulerStatus
	t.Cleanup(func() { schedulerStatus = previous })
	schedulerStatus = func(context.Context, string) *collected.ScheduleStatus { return &scheduler }
	b, err := json.Marshal(scheduleStatus(context.Background(), state))
	if err != nil {
		t.Fatal(err)
	}
	serviceGolden(t, "status.json", scrub(string(b))+"\n")
}

func TestRecordScheduledRunBoundsLog(t *testing.T) {
	state := t.TempDir()
	if err := recordScheduledRun(state, time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}
	var last collected.ScheduledRun
	if err := fsutil.ReadJSON(filepath.Join(config.ServiceDir(state), "last-run.json"), &last); err != nil || last.Status != collected.ScheduledRunComplete {
		t.Fatal(err, last)
	}
	log := filepath.Join(config.ServiceDir(state), "service.log")
	if err := os.WriteFile(log, make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := recordScheduledRun(state, time.Now(), nil, fmt.Errorf("boom")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(log); st.Size() > 200 {
		t.Fatal("log not rotated", st.Size())
	}
	if _, err := os.Stat(log + ".1"); err != nil {
		t.Fatal(err)
	}
}
