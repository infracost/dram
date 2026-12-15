package render

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/testutil"
)

var resultFixtures = []struct{ name, op, json string }{
	{"setup", "setup", `{"configured":true,"name":"Example","next_step":"dram report","state_dir":"/state"}`},
	{"setup-everywhere", "setup", `{"configured":true,"name":"","next_step":"dram report","state_dir":"/state"}`},
	{"setup-installed", "setup", `{"configured":true,"name":"","next_step":"dram report","schedule":{"command":["/bin/x"],"executable":"/home/u/.local/bin/dram","executable_copied":false,"executable_on_path":true,"files":["/u/a.service","/u/a.timer"],"installed":true,"interval_seconds":21600,"log":"/state/service/service.log","mechanism":"systemd","note":"User timers run while you are logged in.","platform":"linux"},"state_dir":"/state"}`},
	{"schedule-install-windows", "schedule-install", `{"command":["C:\\x.exe"],"executable":"C:\\x.exe","executable_copied":false,"executable_on_path":false,"files":["C:\\state\\service\\task.xml"],"installed":true,"interval_seconds":86400,"log":"C:\\state\\service\\service.log","mechanism":"task_scheduler","note":"Runs only while you are logged on, with your own agent logins.","platform":"windows","task":"\\Infracost\\Dram background run"}`},
	{"schedule-install-minutes", "schedule-install", `{"command":[],"domain":"gui/501","executable":"/bin/x","executable_copied":false,"executable_on_path":true,"files":["/p.plist"],"installed":true,"interval_seconds":900,"log":"/l","mechanism":"launchd","platform":"darwin"}`},
	{"schedule-uninstall", "schedule-uninstall", `{"platform":"linux","removed":["/u/a.timer","/u/a.service"]}`},
	{"schedule-uninstall-none", "schedule-uninstall", `{"platform":"linux","removed":[]}`},
	{"schedule-status-full", "schedule-status", `{"agent_pauses":[{"agent":"codex","basis":"","detail":"limit","resets_at":"2026-10-10T00:00:00Z"}],"installation":{"command":["/bin/x"],"installed_at":"2026-10-01T00:00:00Z","interval_seconds":21600,"mechanism":"systemd"},"installed":true,"last_run":{"error":"boom\nsecond line","findings":3,"finished_at":"2026-10-09T08:00:00Z","started_at":"2026-10-09T07:00:00Z","status":"partial"},"next_run":"10/17/2026","platform":"linux","scheduler_loaded":true,"state_dir":"/state"}`},
	{"schedule-status-no-activity", "schedule-status", `{"installation":{"command":null,"installed_at":"0001-01-01T00:00:00Z","interval_seconds":3600,"mechanism":"systemd"},"installed":true,"last_run":{"finished_at":"2026-10-09T08:00:00Z","started_at":"2026-10-09T07:00:00Z","status":"partial"},"platform":"linux","scheduler_loaded":false,"state_dir":"/state"}`},
	{"schedule-status-not-run", "schedule-status", `{"installation":{"command":null,"installed_at":"0001-01-01T00:00:00Z","interval_seconds":21600,"mechanism":"launchd"},"installed":true,"platform":"darwin","scheduler_loaded":true,"state_dir":"/state"}`},
	{"schedule-status-foreign", "schedule-status", `{"installed":false,"platform":"linux","scheduler_loaded":true,"state_dir":"/state"}`},
	{"schedule-status-none", "schedule-status", `{"installed":false,"platform":"windows","scheduler_loaded":false,"state_dir":"/state"}`},
}

func renderResultFixture(t *testing.T, op, raw string) string {
	t.Helper()
	var b bytes.Buffer
	var err error
	switch op {
	case "schedule-install":
		err = ScheduleOn(&b, decodeFixture[collected.ScheduleOnResult](t, raw))
	case "schedule-uninstall":
		err = ScheduleOff(&b, decodeFixture[collected.ScheduleOffResult](t, raw))
	case "schedule-status":
		err = ScheduleStatus(&b, decodeFixture[collected.ScheduleStatus](t, raw))
	case "setup":
		err = Setup(&b, decodeFixture[collected.SetupResult](t, raw))
	default:
		t.Fatal("unknown operation", op)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func decodeFixture[T any](t *testing.T, raw string) *T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil || strings.TrimSuffix(b.String(), "\n") != raw {
		t.Fatalf("%T does not keep its JSON:\n got %s\nwant %s", v, b.String(), raw)
	}
	return &v
}

func TestAIResultPresentationGolden(t *testing.T) {
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	for _, f := range resultFixtures {
		t.Run(f.name, func(t *testing.T) {
			got := renderResultFixture(t, f.op, f.json)
			path := filepath.Join("testdata", "results", f.name+".txt")
			testutil.Golden(t, path, got)
		})
	}
}
