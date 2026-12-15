package telemetry

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/infracost/dram/internal/testutil"
)

func compareGolden(t *testing.T, name string, value any) {
	t.Helper()
	got, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	testutil.Golden(t, filepath.Join("testdata", name), string(got)+"\n")
}
func fixtureEvents() []Event {
	return []Event{
		SetupCompleted{ClaudeFound: true, CodexFound: false, CopilotFound: true, ScheduleOn: true},
		RunCompleted{Trigger: TriggerScheduled, DurationSeconds: 95, SessionCount: SessionsUnder50, StopReason: StopTimeLimit},
		ReportViewed{Format: FormatHTML, FromNotification: true},
		LoggedIn{Method: LoginDevice},
		EvidenceViewed{Resolved: true},
	}
}

func TestSentPayloadsGolden(t *testing.T) {
	c := &collector{}
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, installIDFile), []byte("00000000000000000000000000000000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	Send(context.Background(), on(state, c.server(t)), fixtureEvents())
	if len(c.bodies) != len(fixtureEvents()) {
		t.Fatalf("sent %d of %d events", len(c.bodies), len(fixtureEvents()))
	}
	for _, b := range c.bodies {
		env := b["env"].(map[string]any)
		env["eventId"], env["os"], env["arch"] = "EVENT_ID", "OS", "ARCH"
	}
	slices.SortFunc(c.bodies, func(a, b map[string]any) int { return cmp.Compare(a["event"].(string), b["event"].(string)) })
	compareGolden(t, "payloads.golden.json", c.bodies)
}
