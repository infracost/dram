package cmds

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	historyblock "github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
)

// lifeItem is a built-in recommendation as a refresh leaves it.
func lifeItem(id, kind string) store.Recommendation {
	return store.Recommendation{
		PackID: "infracost/recommend", PatternID: "infracost/recommend", PackKind: "builtin", ItemID: id, Kind: kind,
		Name: "Item " + id, AccountKey: "claude-1", Status: store.Opportunity, Signal: &store.Signal{Type: "shell", Value: "gh pr view"},
		Text: map[store.Slot]string{store.SlotReport: "p", store.SlotFixPrompt: "Fix it."},
	}
}

// seedLife saves the items as the latest refresh's verified candidates and
// the saved run's records, and returns the candidates.
func seedLife(t *testing.T, state string, items ...store.Recommendation) *propose.Candidates {
	t.Helper()
	at := time.Now().UTC().Add(-time.Minute)
	c := &propose.Candidates{RefreshedAt: &at, Calls: map[string]propose.Call{}, Items: map[string]*propose.Candidate{}}
	run := &store.Run{SchemaVersion: store.SchemaVersion, ID: store.NewID(at), StartedAt: at, FinishedAt: at}
	for _, i := range items {
		c.Items[status.Key(i)] = &propose.Candidate{Verified: true, Item: i}
		run.Recommendations = append(run.Recommendations, i)
	}
	if err := propose.SaveCandidates(state, c); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(state, run); err != nil {
		t.Fatal(err)
	}
	return c
}

func saveStatuses(t *testing.T, state string, s status.Statuses) {
	t.Helper()
	if err := status.Update(state, func(saved status.Statuses) error {
		for k, e := range s {
			saved[k] = e
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestARefreshSendsEachNewRecommendationAndEachFixItChecked(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	now := time.Now()
	fixed, reopened, kept, dismissed := lifeItem("rec-c", "new-skill"), lifeItem("rec-d", "script"), lifeItem("rec-b", "script"), lifeItem("rec-e", "script")
	added := lifeItem("rec-x", "runbook")
	added.PackID, added.PatternID, added.PackKind = "acme/cost", "acme/cost", "installed"
	after := seedLife(t, state, lifeItem("rec-a", "script"), kept, fixed, reopened, dismissed, added)
	before := &propose.Candidates{Items: map[string]*propose.Candidate{
		status.Key(kept): {Verified: true, Item: kept}, status.Key(fixed): {Verified: true, Item: fixed}, status.Key(reopened): {Verified: true, Item: reopened},
	}}
	started := now.Add(-5 * 24 * time.Hour)
	was := status.Statuses{
		status.Key(fixed):     {Status: status.InProgress, At: started, Item: fixed},
		status.Key(reopened):  {Status: status.InProgress, At: now.Add(-time.Hour), Item: reopened},
		status.Key(dismissed): {Status: status.Dismissed, At: started, Item: dismissed},
	}
	saveStatuses(t, state, was)
	// What the refresh's confirmation wrote.
	saveStatuses(t, state, status.Statuses{
		status.Key(fixed):    {Status: status.Fixed, At: now, Note: propose.NoteConfirmed + " seen 0 times", Item: fixed},
		status.Key(reopened): {Status: status.Open, At: now, Note: propose.NoteNotFixed + " seen 9 times", Item: reopened},
	})

	got := recLifeOf(state, before, after, was, now)
	if got.recsNew != 2 || got.dropped != 0 || len(got.events) != 4 {
		t.Fatalf("life %+v", got)
	}
	const since = analytics.DramRecommendationCreatedSinceFirstSetup_Under1H
	recommend, cost := telemetry.Ptr("infracost/recommend"), telemetry.Ptr("acme/cost")
	want := []any{
		analytics.DramRecommendationCreatedProperties{Pack: analytics.DramRecommendationCreatedPack_Installed, PackId: cost, PatternId: cost, Kind: analytics.DramRecommendationCreatedKind_Other, SinceFirstSetup: since},
		analytics.DramRecommendationCreatedProperties{Pack: analytics.DramRecommendationCreatedPack_Builtin, PackId: recommend, PatternId: recommend, Kind: analytics.DramRecommendationCreatedKind_Script, SinceFirstSetup: since, AfterConfirmedFix: true},
		analytics.DramRecommendationCheckedProperties{Outcome: analytics.DramRecommendationCheckedOutcome_Confirmed, Pack: analytics.DramRecommendationCheckedPack_Builtin, PackId: recommend, PatternId: recommend,
			Kind: analytics.DramRecommendationCheckedKind_Skill, Signal: analytics.DramRecommendationCheckedSignal_Shell, DaysSinceFix: analytics.DramRecommendationCheckedDaysSinceFix_Under7D, SinceFirstSetup: "under-1h", FirstConfirmed: true},
		analytics.DramRecommendationCheckedProperties{Outcome: analytics.DramRecommendationCheckedOutcome_Reopened, Pack: analytics.DramRecommendationCheckedPack_Builtin, PackId: recommend, PatternId: recommend,
			Kind: analytics.DramRecommendationCheckedKind_Script, Signal: analytics.DramRecommendationCheckedSignal_Shell, DaysSinceFix: analytics.DramRecommendationCheckedDaysSinceFix_Under1D, SinceFirstSetup: "under-1h"},
	}
	ids := map[string]bool{}
	for i := range want {
		e, id := withoutRecID(t, got.events[i].Props)
		if w, _ := withoutRecID(t, want[i]); e != w || id == "" || ids[id] {
			t.Errorf("event %d: %s (recId %q)\nwant %s", i, e, id, w)
		}
		ids[id] = true
	}
	if telemetry.ReadMilestones(state).FirstConfirmedAt == nil {
		t.Fatal("the first confirmed fix was not recorded")
	}
	if telemetry.SeenAt(state, status.Key(lifeItem("rec-a", "script"))) == nil || telemetry.SeenAt(state, status.Key(kept)) != nil {
		t.Fatal("first seen is recorded for the new recommendations only")
	}
	// The next confirmation is not the install's first.
	if again := recLifeOf(state, before, after, was, now); again.events[2].Props.(analytics.DramRecommendationCheckedProperties).FirstConfirmed {
		t.Fatal("a second confirmation was the first")
	}
}

// withoutRecID is props as JSON without its recId, and the recId.
func withoutRecID(t *testing.T, props any) (string, string) {
	t.Helper()
	b, err := json.Marshal(props)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	id, _ := m["recId"].(string)
	delete(m, "recId")
	b, _ = json.Marshal(m)
	return string(b), id
}

// A checked fix's signal type is sent as an enum, so each type a proposal
// can name must be one telemetry knows rather than other.
func TestTelemetryKnowsEverySignalType(t *testing.T) {
	for _, name := range propose.SignalTypes() {
		if telemetry.RecSignalOf[analytics.DramRecommendationCheckedSignal](name) == analytics.DramRecommendationCheckedSignal_Other {
			t.Errorf("signal type %q is sent as other", name)
		}
	}
}

func TestEveryRefreshMeasuresAnAppliedFixAndChangesNothing(t *testing.T) {
	sink := newEventSink(t)
	dir := fsutil.Absolute(t.TempDir())
	history := codexFixture(t, dir)
	now := time.Now().UTC()
	// Three sessions since the confirmation, none running gh pr view.
	for n := range 3 {
		at := now.Add(time.Duration(n-3) * 24 * time.Hour).Format(time.RFC3339)
		body := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"s%d","cwd":%q}}
{"type":"response_item","timestamp":%q,"payload":{"type":"message","role":"user","content":[{"text":"Write the release notes."}]}}
{"type":"token_usage_record","timestamp":%q,"payload":{"response_id":"r%d","usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}
`, n, dir, at, at, n)
		if err := os.WriteFile(filepath.Join(history, "sessions", fmt.Sprintf("s%d.jsonl", n)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(dir, "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	catalogtest.Seed(t, state)
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	defer func(open func(context.Context, string, agent.Config) (agent.Runner, func(), error)) { openAgent = open }(openAgent)
	openAgent = func(context.Context, string, agent.Config) (agent.Runner, func(), error) {
		return &recsAgent{}, func() {}, nil
	}

	i := lifeItem("rec-z", "script")
	i.AccountKey = historyblock.AccountOf(collected.SessionMeta{Source: "codex", Root: history}).Key
	i.Rate = &propose.Rate{Occurrences: 4, Sessions: 4}
	confirmed := status.Entry{Status: status.Fixed, At: now.Add(-20 * 24 * time.Hour), Note: propose.NoteConfirmed + " seen 0 times", Item: i}
	saveStatuses(t, state, status.Statuses{status.Key(i): confirmed})

	mustExecute(t, state, "recs", "refresh")
	mustExecute(t, state, "recs", "refresh")
	var got []map[string]any
	for n, name := range sink.names() {
		if name == "dram-recommendation-measured" {
			got = append(got, sink.sent()[n])
		}
	}
	if len(got) != 2 {
		t.Fatalf("measured %v", got)
	}
	m := got[0]
	if m["status"] != "fixed" || m["confirmed"] != true || m["patternId"] != "infracost/recommend" || m["kind"] != "script" || m["signal"] != "shell" ||
		m["occurrencesSince"] != float64(0) || m["sessionsSince"] != float64(3) || m["occurrencesBefore"] != float64(4) || m["sessionsBefore"] != float64(4) ||
		m["daysInStatus"] != float64(20) || m["fallsByPercent"] != float64(50) || m["recId"] == nil || m["recId"] != got[1]["recId"] {
		t.Fatalf("measured %v", got)
	}
	s, err := status.Load(state)
	if err != nil {
		t.Fatal(err)
	}
	if e := s[status.Key(i)]; e.Status != confirmed.Status || e.Note != confirmed.Note || !e.At.Equal(confirmed.At) {
		t.Fatalf("measuring changed the status: %+v", e)
	}
}
