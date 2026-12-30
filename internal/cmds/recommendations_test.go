package cmds

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/packs"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedRecs saves two verified candidates, as a refresh would.
func seedRecs(t *testing.T, state string) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Hour)
	usd, minutes := decimal.RequireFromString("12.5"), 34
	c := &propose.Candidates{RefreshedAt: &at, Calls: map[string]propose.Call{
		recsCallKey("claude-1"):        {AccountLabel: "claude", At: at, Status: propose.CallDone, Proposed: 2},
		recsCallKey("codex-1"):         {AccountLabel: "codex", At: at, Status: propose.CallFailed, Error: "codex usage limit", Problem: "codex: the last refresh couldn't propose: codex usage limit"},
		recsCallKey("claude-2"):        {AccountLabel: "claude-work", At: at, Status: propose.CallSkipped, Budget: "total", Error: "the AI budget has $0.00 left", Action: "raise it", Problem: "claude-work: the last refresh didn't propose: the AI budget has $0.00 left. raise it."},
		recsCallKey("claude-2/acme/x"): {AccountLabel: "claude-work", At: at, Status: propose.CallSkipped, Budget: "total", Error: "the AI budget has $0.00 left", Action: "raise it", Problem: "claude-work: the last refresh didn't propose: the AI budget has $0.00 left. raise it."},
		recsCallKey("claude-4"):        {AccountLabel: "claude-home", At: at, Status: propose.CallSkipped, Budget: "total", Error: "the AI budget has $1.20 left", Action: "raise it", Problem: "claude-home: the last refresh didn't propose: the AI budget has $1.20 left. raise it."},
		recsCallKey("claude-3"):        {AccountLabel: "claude-old", At: at, Status: propose.CallSkipped, Error: "an agent that can't run"},
	}, Items: map[string]*propose.Candidate{
		"rec-a": {Verified: true, Item: store.Recommendation{ItemID: "rec-a", Kind: "script", Name: "A prs script", AccountKey: "claude-1", Text: map[store.Slot]string{store.SlotSummary: "6 prompts that ran gh pr view", store.SlotReport: "You ask for PR status by hand.", store.SlotNextStep: "Write ~/bin/prs", store.SlotFixPrompt: "Make this change."}, Savings: &store.Savings{MinutesPerMonth: &minutes, USDPerMonth: &usd, Basis: "The wait and spend."}, Signal: &store.Signal{Type: "shell", Value: "gh pr view"}}},
		"rec-b": {Verified: true, Item: store.Recommendation{ItemID: "rec-b", Kind: "hook", Name: "A hook", AccountKey: "claude-1", Text: map[store.Slot]string{store.SlotReport: "p", store.SlotFixPrompt: "Add the hook."}}},
	}}
	if err := propose.SaveCandidates(state, c); err != nil {
		t.Fatal(err)
	}
	// The list reads the saved run, as a real refresh amends it; the
	// candidates file only says when the last call ran and how it went.
	run := &store.Run{SchemaVersion: store.SchemaVersion, ID: store.NewID(at), StartedAt: at, FinishedAt: at}
	for _, id := range []string{"rec-a", "rec-b"} {
		one := c.Items[id].Item
		one.PackID, one.PatternID, one.PackKind, one.Status = "infracost/recommend", "infracost/recommend", "builtin", store.Opportunity
		run.Recommendations = append(run.Recommendations, one)
	}
	if err := store.Save(state, run); err != nil {
		t.Fatal(err)
	}
}

func TestRecsCancelsAFixTheLatestRefreshDropped(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	seedRecs(t, state)
	mustExecute(t, state, "recs", "fix", "rec-a")
	// A later run no longer has rec-a, as when its evidence ages out of the window.
	at := time.Now().UTC()
	run := &store.Run{SchemaVersion: store.SchemaVersion, ID: store.NewID(at), StartedAt: at, FinishedAt: at}
	b := store.Recommendation{ItemID: "rec-b", Kind: "hook", Name: "A hook", AccountKey: "claude-1", PackID: "infracost/recommend", PatternID: "infracost/recommend", Status: store.Opportunity}
	run.Recommendations = append(run.Recommendations, b)
	if err := store.Save(state, run); err != nil {
		t.Fatal(err)
	}
	var v propose.Rec
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "restore", "rec-a", "--json")), &v); err != nil || v.Status != status.Open || v.ItemID != "rec-a" {
		t.Fatalf("cancel of a dropped fix %+v %v", v, err)
	}
	var l propose.List
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "--all", "--json")), &l); err != nil || len(l.Items) != 1 || l.Items[0].ItemID != "rec-b" {
		t.Fatalf("after cancel the dropped item should be unlisted %+v %v", l.Items, err)
	}
}

// recsCallKey is how propose keys the built-in patterns' shared call for an
// account: by the account alone.
func recsCallKey(account string) string { return account }

func TestRecsListsShowsAndActsOnRecommendations(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	seedRecs(t, state)
	var l propose.List
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "--json")), &l); err != nil || len(l.Items) != 2 || l.Items[0].ItemID != "rec-a" || l.Counts[status.Open] != 2 || l.Calls[recsCallKey("claude-3")].Status != propose.CallSkipped {
		t.Fatalf("list %+v %v", l, err)
	}
	budgetLine := "The last refresh skipped calls for claude-work, claude-home: the AI budget has too little left for the last 30 days."
	if len(l.Problems) != 2 || !strings.HasPrefix(l.Problems[0], budgetLine) || l.Problems[1] != "codex: the last refresh couldn't propose: codex usage limit" {
		t.Fatalf("problems %q", l.Problems)
	}
	text := mustExecute(t, state, "recs")
	if strings.Contains(text, "an agent that can't run") || strings.Contains(text, "didn't propose") {
		t.Errorf("a skip without an action, or a per-call budget line, is in the list:\n%s", text)
	}
	if n := strings.Count(text, "skipped calls for"); n != 1 {
		t.Errorf("budget line %d times:\n%s", n, text)
	}
	for _, want := range []string{"A prs script", " script ", "6 prompts that ran gh pr view", "time 34 min per month", "cost $13 per month", "rec-a", " config ", "time -", "cost -", "rec-b", "! codex: the last refresh couldn't propose: codex usage limit", "! The last refresh skipped calls for claude-work, claude-home"} {
		if !strings.Contains(text, want) {
			t.Errorf("list lacks %q:\n%s", want, text)
		}
	}
	if full := mustExecute(t, state, "recs", "--full"); !strings.Contains(full, "The wait and spend.") || !strings.Contains(full, "    Make this change.") || !strings.Contains(full, "    Add the hook.") {
		t.Fatalf("full:\n%s", full)
	}
	if show := mustExecute(t, state, "recs", "show", "rec-a"); !strings.Contains(show, "The wait and spend.") || !strings.Contains(show, "Make this change.") || !strings.Contains(show, "Signal: shell gh pr view") {
		t.Fatalf("show:\n%s", show)
	}
	if prompt := mustExecute(t, state, "recs", "fix", "rec-a", "--how", "in this session"); strings.TrimSpace(prompt) != "Make this change." {
		t.Fatalf("fix printed %q", prompt)
	}
	// Fixing again without a note keeps the one given.
	mustExecute(t, state, "recs", "fix", "rec-a")
	// A fix started and then abandoned is restored to open.
	var reopened propose.Rec
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "restore", "rec-a", "--json")), &reopened); err != nil || reopened.Status != status.Open {
		t.Fatalf("restore of a fix in progress %+v %v", reopened, err)
	}
	if _, err := execute(t, state, "recs", "restore", "rec-a"); err == nil || !strings.Contains(err.Error(), "already open") {
		t.Fatalf("restore of an open item: %v", err)
	}
	mustExecute(t, state, "recs", "fix", "rec-a", "--how", "in this session")
	mustExecute(t, state, "recs", "dismiss", "rec-b", "--reason", "I like asking")
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "--json")), &l); err != nil || len(l.Items) != 1 || l.Items[0].Status != status.InProgress || l.Items[0].Note != "in this session" {
		t.Fatalf("after fix and dismiss %+v %v", l.Items, err)
	}
	if text := mustExecute(t, state, "recs"); !strings.Contains(text, "1 more snoozed, fixed or dismissed") {
		t.Fatalf("hint:\n%s", text)
	}
	var v propose.Rec
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "restore", "rec-b", "--json")), &v); err != nil || v.Status != status.Open || v.At != nil {
		t.Fatalf("restore %+v %v", v, err)
	}
	mustExecute(t, state, "recs", "snooze", "rec-b")
	if text := mustExecute(t, state, "recs"); !strings.Contains(text, "1 more snoozed, fixed or dismissed") {
		t.Fatalf("a snoozed item is listed:\n%s", text)
	}
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "restore", "rec-b", "--json")), &v); err != nil || v.Status != status.Open {
		t.Fatalf("restore of a snooze %+v %v", v, err)
	}
	if _, err := execute(t, state, "recs", "show", "rec-z"); err == nil || !strings.Contains(err.Error(), "no recommendation rec-z") {
		t.Fatalf("unknown id: %v", err)
	}
	mustExecute(t, state, "recs", "done", "rec-b")
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "--all", "--json")), &l); err != nil || len(l.Items) != 2 || l.Items[1].Status != status.Fixed {
		t.Fatalf("all %+v %v", l.Items, err)
	}
	if text := mustExecute(t, state, "recs", "--all"); strings.Contains(text, "more snoozed, fixed or dismissed") {
		t.Fatalf("--all hides nothing:\n%s", text)
	}
	// An item the latest run no longer has can't be restored.
	run, err := store.LoadLatest(state)
	if err != nil {
		t.Fatal(err)
	}
	run.Recommendations = slices.DeleteFunc(run.Recommendations, func(r store.Recommendation) bool { return r.ItemID == "rec-b" })
	if err := store.Save(state, run); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, state, "recs", "restore", "rec-b"); err == nil || !strings.Contains(err.Error(), "can't come back") {
		t.Fatalf("restore of a dropped item: %v", err)
	}
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "--all", "--json")), &l); err != nil || len(l.Items) != 2 {
		t.Fatalf("the dropped item is still listed: %+v %v", l.Items, err)
	}
}

func TestRecsReadOnlyCommandsChangeNothingAndRefuseAStatusFileTheyCantRead(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	seedRecs(t, state)
	before := hashTree(t, state)
	for _, args := range [][]string{{"recs"}, {"recs", "--json"}, {"recs", "--all"}, {"recs", "show", "rec-a"}, {"recs", "show", "rec-a", "--json"}} {
		mustExecute(t, state, args...)
		if hashTree(t, state) != before {
			t.Fatalf("%v changed the state directory", args)
		}
	}
	if err := os.WriteFile(filepath.Join(state, "recommendation-statuses.json"), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, state, "recs"); err == nil || !strings.Contains(err.Error(), "could not read") {
		t.Fatalf("malformed status file: %v", err)
	}
}

func TestRecsWithoutARefreshSaysHowToGetSome(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if text := mustExecute(t, state, "recs"); !strings.Contains(text, "No recommendations yet") {
		t.Fatalf("%s", text)
	}
}

// recsAgent answers proposal calls without proposing anything.
type recsAgent struct{ calls []agent.Request }

func (a *recsAgent) Run(_ context.Context, r agent.Request) (agent.Response, error) {
	a.calls = append(a.calls, r)
	return agent.Response{Output: []byte(`{"infracost.recommend":[]}`), Model: r.Model, Tokens: collected.CallTokens{Known: true, Input: 10_000, Output: 500}}, nil
}

// A refresh deletes the record of a pack that is gone, unless a pack did not
// load: then it cannot tell gone from skipped, and keeps every record.
func TestARefreshPrunesCallsOnlyWhenEveryPackLoaded(t *testing.T) {
	gone := "acme/gone\x00\x00acme/gone\x00claude-1"
	for _, tc := range []struct {
		name    string
		sources []pack.Source
		kept    bool
	}{
		{name: "every pack loaded", kept: false},
		{name: "a pack did not load", sources: []pack.Source{{ID: "acme/broken", Dir: filepath.Join(t.TempDir(), "missing"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}}, kept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			set, err := pack.LoadAll(packs.FS(), packs.Roots, tc.sources, pack.Policy{OptedIn: []string{"github.com/acme/packs"}})
			require.NoError(t, err)
			require.Equal(t, tc.kept, len(set.Skipped()) > 0)
			require.NoError(t, propose.SaveCandidates(dir, &propose.Candidates{Calls: map[string]propose.Call{
				gone:       {Status: propose.CallFailed, Problem: "claude: acme/gone: the last refresh couldn't propose: x"},
				"claude-1": {Status: propose.CallDone},
			}}))

			require.NoError(t, pruneCalls(dir, set))
			c, err := propose.LoadCandidates(dir)
			require.NoError(t, err)
			_, ok := c.Calls[gone]
			assert.Equal(t, tc.kept, ok)
			assert.Contains(t, c.Calls, "claude-1", "the built-in patterns' shared call is kept")
		})
	}
}

func TestRecsRefreshProposesOncePerChangeAndSavesNoReport(t *testing.T) {
	sink := newEventSink(t)
	// Resolved, because the settings path the agent is opened with is.
	dir := fsutil.Absolute(t.TempDir())
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	catalogtest.Seed(t, state)
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	mustExecute(t, state, "config", "set", "telemetry", "on")
	mustExecute(t, state, "config", "set", "agents.codex.recommend_model", "gpt-6-sol")
	a := &recsAgent{}
	opened := []string{}
	defer func(open func(context.Context, string, agent.Config) (agent.Runner, func(), error)) { openAgent = open }(openAgent)
	openAgent = func(_ context.Context, name string, c agent.Config) (agent.Runner, func(), error) {
		opened = append(opened, name+" "+c.ConfigDir)
		return a, func() {}, nil
	}

	var l propose.List
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "refresh", "--json")), &l); err != nil || l.RefreshedAt == nil {
		t.Fatalf("list %+v %v", l, err)
	}
	if len(a.calls) != 1 || a.calls[0].Model != "gpt-6-sol" || a.calls[0].Effort != "medium" || a.calls[0].Kind != agent.KindRecommend {
		t.Fatalf("calls %+v", a.calls)
	}
	runs := slices.Collect(maps.Values(l.Calls))
	if len(runs) != 1 || runs[0].Status != propose.CallDone || runs[0].AccountLabel != "codex-history" {
		t.Fatalf("runs %+v", l.Calls)
	}
	if _, err := os.Stat(filepath.Join(state, "reports", "latest.json")); !os.IsNotExist(err) {
		t.Fatalf("a refresh saved a report: %v", err)
	}
	if len(opened) != 1 || !strings.HasPrefix(opened[0], "codex "+history) {
		t.Fatalf("opened %v", opened)
	}
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "refresh", "--json")), &l); err != nil || len(a.calls) != 1 {
		t.Fatalf("an unchanged history was proposed from again: %d calls %v", len(a.calls), err)
	}
	if runs := slices.Collect(maps.Values(l.Calls)); runs[0].Status != propose.CallUnchanged {
		t.Fatalf("runs %+v", l.Calls)
	}
	// The refresh counts the sessions it read; the second had nothing new
	// to read, so it made no call by design.
	var refreshes []map[string]any
	for i, name := range sink.names() {
		if name == "dram-run-completed" {
			refreshes = append(refreshes, sink.sent()[i])
		}
	}
	if len(refreshes) != 2 || refreshes[0]["trigger"] != "refresh" || refreshes[0]["sessionCount"] == "zero" || refreshes[0]["modelCalls"] != float64(1) ||
		refreshes[0]["noModel"] != false || refreshes[0]["windowDays"] == float64(0) || refreshes[1]["noModel"] != true || refreshes[1]["stopReason"] != "none" {
		t.Fatalf("refresh events %v", refreshes)
	}
	// A different model reads it afresh.
	mustExecute(t, state, "config", "set", "agents.codex.recommend_model", "gpt-6-luna")
	mustExecute(t, state, "recs", "refresh")
	if len(a.calls) != 2 || a.calls[1].Model != "gpt-6-luna" {
		t.Fatalf("calls %+v", a.calls)
	}
	budget, err := pipeline.LoadBudget(state, decimal.NewFromInt(100))
	if err != nil {
		t.Fatal(err)
	}
	if _, spent := budget.Budget(); !spent.IsPositive() {
		t.Fatalf("the calls were not charged: %s", spent)
	}
}

func TestRecsRefreshEstimateCallsNoModelAndWritesNoLedger(t *testing.T) {
	dir := fsutil.Absolute(t.TempDir())
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	catalogtest.Seed(t, state)
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	mustExecute(t, state, "config", "set", "agents.codex.recommend_model", "gpt-6-sol")
	defer func(open func(context.Context, string, agent.Config) (agent.Runner, func(), error)) { openAgent = open }(openAgent)
	openAgent = func(context.Context, string, agent.Config) (agent.Runner, func(), error) {
		t.Fatal("an estimate opened an agent")
		return nil, nil, nil
	}

	var es []propose.AccountEstimate
	if err := json.Unmarshal([]byte(mustExecute(t, state, "recs", "refresh", "--estimate", "--json")), &es); err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].Account != "codex-history" || es[0].Model != "gpt-6-sol" || es[0].Sessions == 0 || !es[0].FullReadUSD.IsPositive() || !es[0].FixedUSD.IsPositive() || es[0].SessionsRead != es[0].Sessions || es[0].Skip != "" {
		t.Fatalf("estimates %+v", es)
	}
	if !es[0].PaceLeftUSD.Equal(es[0].BudgetLeftUSD.Mul(decimal.NewFromInt(7)).Div(decimal.NewFromInt(30))) {
		t.Fatalf("pace %s of %s", es[0].PaceLeftUSD, es[0].BudgetLeftUSD)
	}
	for _, name := range []string{"usage.json", "recommendation-candidates.json"} {
		if _, err := os.Stat(filepath.Join(state, name)); !os.IsNotExist(err) {
			t.Fatalf("an estimate wrote %s: %v", name, err)
		}
	}
	text := mustExecute(t, state, "recs", "refresh", "--estimate")
	for _, want := range []string{"codex-history, ", "full read         $", "7-day pace left   $", "would read        "} {
		if !strings.Contains(text, want) {
			t.Errorf("estimate lacks %q:\n%s", want, text)
		}
	}
}

// scheduledRecsState is a state directory with a codex history and a
// recording agent, as a scheduled run would find it.
func scheduledRecsState(t *testing.T) (*pipeline.StateDir, *config.Settings, *recsAgent) {
	t.Helper()
	dir := t.TempDir()
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	catalogtest.Seed(t, state)
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	mustExecute(t, state, "config", "set", "agents.codex.recommend_model", "gpt-6-sol")
	a := &recsAgent{}
	open := openAgent
	t.Cleanup(func() { openAgent = open })
	openAgent = func(context.Context, string, agent.Config) (agent.Runner, func(), error) { return a, func() {}, nil }
	s, err := config.LoadSettings(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(config.ServiceDir(state), 0o700); err != nil {
		t.Fatal(err)
	}
	return pipeline.New(state), s, a
}

func TestAScheduledRunRefreshesRecommendationsInTheTimeItHasLeft(t *testing.T) {
	w, s, a := scheduledRecsState(t)
	logRecsAfter(w, s, 30*time.Second)
	logRecsAfter(w, s, 10*time.Minute)
	log, _ := os.ReadFile(filepath.Join(config.ServiceDir(w.Path), "service.log"))
	if len(a.calls) != 1 || !strings.Contains(string(log), "recommendations: skipped, the run used its time") || !strings.Contains(string(log), "recommendations: refreshed") {
		t.Fatalf("calls %d log:\n%s", len(a.calls), log)
	}
	if s.Limits.Duration != 15*time.Minute {
		t.Fatalf("the caller's settings changed: %s", s.Limits.Duration)
	}
}

func TestAScheduledRunRefreshesRecommendationsAtMostOnceADay(t *testing.T) {
	for _, tc := range []struct {
		age   time.Duration
		calls int
		log   string
	}{
		{age: 23 * time.Hour, calls: 0, log: "recommendations: skipped, refreshed in the last day"},
		{age: 25 * time.Hour, calls: 1, log: "recommendations: refreshed"},
	} {
		t.Run(tc.age.String(), func(t *testing.T) {
			w, s, a := scheduledRecsState(t)
			at := time.Now().UTC().Add(-tc.age)
			if err := propose.SaveCandidates(w.Path, &propose.Candidates{RefreshedAt: &at}); err != nil {
				t.Fatal(err)
			}
			logRecsAfter(w, s, 10*time.Minute)
			log, _ := os.ReadFile(filepath.Join(config.ServiceDir(w.Path), "service.log"))
			if len(a.calls) != tc.calls || !strings.Contains(string(log), tc.log) {
				t.Fatalf("calls %d log:\n%s", len(a.calls), log)
			}
		})
	}
}

// A manual run proposes on the same gate the scheduled one uses, so the
// recommend pack is in the run rather than waiting on a separate command.
func TestAManualRunProposesOnceADayLikeTheScheduledOne(t *testing.T) {
	w, _, a := scheduledRecsState(t)
	mustExecute(t, w.Path, "run", "--days", "30")
	if len(a.calls) != 1 {
		t.Fatalf("a run with no recent refresh did not propose: %+v", a.calls)
	}
	// The fake proposes no items, so what is proved here is that the stage
	// ran inside the run and stamped the candidates file.
	c, err := propose.LoadCandidates(w.Path)
	if err != nil || c.RefreshedAt == nil {
		t.Fatalf("the propose stage did not finish inside the run: %+v %v", c, err)
	}
	mustExecute(t, w.Path, "run", "--days", "30")
	if len(a.calls) != 1 {
		t.Fatalf("a second run the same day proposed again: %+v", a.calls)
	}
}

// logRecsAfter is the two calls the run makes, as one, for the tests.
func logRecsAfter(w *pipeline.StateDir, s *config.Settings, left time.Duration) {
	what, _, err := recsAfterRun(context.Background(), w, s, left, func(string) {})
	logRecs(w, what, err)
}

// While the first review runs, recs says so instead of telling the person to
// refresh, which would wait on the running review anyway.
func TestRecsDuringTheFirstReviewSaysItIsRunning(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	done := markReviewRunning(state, time.Now(), time.Hour)
	t.Cleanup(done)
	text := mustExecute(t, state, "recs")
	if !strings.Contains(text, "reviewing your sessions in the background") || strings.Contains(text, "No recommendations yet") {
		t.Fatalf("%s", text)
	}
}
