package cmds

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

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
	want := []telemetry.Event{
		telemetry.RecommendationCreated{PackRef: telemetry.PackRef{Pack: telemetry.PackInstalled, PackID: "acme/cost", PatternID: "acme/cost"}, Kind: telemetry.KindOther, SinceFirstSetup: telemetry.SinceUnder1h},
		telemetry.RecommendationCreated{PackRef: telemetry.PackRef{Pack: telemetry.PackBuiltin, PackID: "infracost/recommend", PatternID: "infracost/recommend"}, Kind: telemetry.KindScript, SinceFirstSetup: telemetry.SinceUnder1h, AfterConfirmedFix: true},
		telemetry.RecommendationChecked{Outcome: telemetry.CheckConfirmed, PackRef: telemetry.PackRef{Pack: telemetry.PackBuiltin, PackID: "infracost/recommend", PatternID: "infracost/recommend"}, Kind: telemetry.KindSkill, Signal: telemetry.SignalShell, DaysSinceFix: telemetry.AgeUnder7d, SinceFirstSetup: telemetry.SinceUnder1h, FirstConfirmed: true},
		telemetry.RecommendationChecked{Outcome: telemetry.CheckReopened, PackRef: telemetry.PackRef{Pack: telemetry.PackBuiltin, PackID: "infracost/recommend", PatternID: "infracost/recommend"}, Kind: telemetry.KindScript, Signal: telemetry.SignalShell, DaysSinceFix: telemetry.AgeUnder1d, SinceFirstSetup: telemetry.SinceUnder1h},
	}
	ids := map[telemetry.RecID]bool{}
	for i := range want {
		e, id := withoutRecID(got.events[i])
		if e != want[i] || id == "" || ids[id] {
			t.Errorf("event %d: %+v (recId %q)\nwant %+v", i, e, id, want[i])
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
	if again := recLifeOf(state, before, after, was, now); again.events[2].(telemetry.RecommendationChecked).FirstConfirmed {
		t.Fatal("a second confirmation was the first")
	}
}

// withoutRecID is e with its recId taken out, and the recId.
func withoutRecID(e telemetry.Event) (telemetry.Event, telemetry.RecID) {
	switch x := e.(type) {
	case telemetry.RecommendationCreated:
		id := x.RecID
		x.RecID = ""
		return x, id
	case telemetry.RecommendationChecked:
		id := x.RecID
		x.RecID = ""
		return x, id
	}
	return e, ""
}

func TestAnActionSaysHowOldTheRecommendationIs(t *testing.T) {
	sink := newEventSink(t)
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "telemetry", "on")
	after := seedLife(t, state, lifeItem("rec-a", "script"), lifeItem("rec-b", "script"))
	recLifeOf(state, &propose.Candidates{}, after, status.Statuses{}, time.Now().Add(-4*24*time.Hour))
	mustExecute(t, state, "recs", "fix", "rec-a")
	mustExecute(t, state, "recs", "fix", "rec-b")
	if got := sink.sent(); len(got) != 2 || got[0]["age"] != "under-7d" || got[0]["kind"] != "script" {
		t.Fatalf("sent %v", got)
	}
}

func TestARefreshSendsAtMostMaxCreatedCreatedEvents(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	items := []store.Recommendation{}
	for i := range maxCreated + 2 {
		items = append(items, lifeItem(fmt.Sprintf("rec-%03d", i), "script"))
	}
	after := seedLife(t, state, items...)
	got := recLifeOf(state, &propose.Candidates{}, after, status.Statuses{}, time.Now())
	if got.recsNew != maxCreated+2 || got.dropped != 2 || len(got.events) != maxCreated {
		t.Fatalf("new %d dropped %d events %d", got.recsNew, got.dropped, len(got.events))
	}
}

func TestOnlyConfirmationsChangesAreChecked(t *testing.T) {
	i := lifeItem("rec-a", "script")
	k := status.Key(i)
	at := time.Now()
	for name, c := range map[string]struct {
		was, is status.Entry
		want    int
	}{
		"marked done by hand":   {status.Entry{Status: status.InProgress, At: at}, status.Entry{Status: status.Fixed, At: at}, 0},
		"still in progress":     {status.Entry{Status: status.InProgress, At: at}, status.Entry{Status: status.InProgress, At: at}, 0},
		"confirmed":             {status.Entry{Status: status.InProgress, At: at}, status.Entry{Status: status.Fixed, Note: propose.NoteConfirmed + " x"}, 1},
		"open before":           {status.Entry{Status: status.Open, At: at}, status.Entry{Status: status.Open, Note: propose.NoteNotFixed + " x"}, 0},
		"reopened":              {status.Entry{Status: status.InProgress, At: at}, status.Entry{Status: status.Open, Note: propose.NoteNotFixed + " x"}, 1},
		"dismissed in progress": {status.Entry{Status: status.InProgress, At: at}, status.Entry{Status: status.Dismissed, Note: propose.NoteConfirmed}, 0},
	} {
		if got := checkedFixes(status.Statuses{k: c.was}, status.Statuses{k: c.is}); len(got) != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A checked fix's signal type is sent as an enum, so each type a proposal
// can name must be one telemetry knows rather than other.
func TestTelemetryKnowsEverySignalType(t *testing.T) {
	for _, name := range propose.SignalTypes() {
		if telemetry.RecSignalOf(name) == telemetry.SignalOther {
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
