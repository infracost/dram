package propose

import (
	"fmt"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/history/historytest"
)

func TestSignalsCountStructureOnly(t *testing.T) {
	d := history.NewDigest(history.IndexReport(historytest.DigestHistory().R), account, since)
	for _, tc := range []struct {
		s    Signal
		want int
	}{
		{Signal{Type: signalSkill, Value: "/review"}, 1},
		{Signal{Type: SignalTool, Value: "Edit"}, 1},
		{Signal{Type: signalShell, Value: "gh pr view"}, 1},
		{Signal{Type: signalShell, Value: "gh pr list"}, 0},
		{Signal{Type: signalToolError, Value: "gh pr"}, 1},
		{Signal{Type: signalToolError}, 1},
		{Signal{Type: signalDeclined, Value: "Bash"}, 1},
		{Signal{Type: signalBackgroundUnseen}, 1},
		{Signal{Type: signalFollowUpChangesFiles, Value: "review"}, 1},
		{Signal{Type: signalModelSwitch}, 1},
		{Signal{Type: signalContext, Value: "150000"}, 1},
		{Signal{Type: signalContext}, 1},
		{Signal{Type: signalCompaction}, 1},
		{Signal{Type: signalJob, Value: "J1"}, 2},
		{Signal{Type: signalModel, Value: "claude-opus-5-5"}, 5},
		// A subagent's calls count for the prompt that ran it, as for a job run.
		{Signal{Type: signalModel, Value: "claude-haiku-5-5"}, 3},
		{Signal{Type: signalJob, Value: d.JobList[0].Key}, 2},
		{Signal{Type: signalModel, Value: "claude-opus-5-5", Project: "costdev"}, 2},
		{Signal{Type: signalDeclined, Value: "rm -rf"}, 1},
		{Signal{Type: signalToolError, Value: "Bash"}, 1},
		{Signal{Type: signalSkill, Value: "artifact"}, 0},
		{Signal{Type: signalProject, Value: "cli-ai"}, 3},
		{Signal{Type: signalSkill, Value: "review", Project: "other"}, 0},
		{Signal{Type: SignalNone}, 0},
	} {
		if got := len(occurrencesOf(d, tc.s, defaultThresholds())); got != tc.want {
			t.Errorf("%+v: %d occurrences, want %d", tc.s, got, tc.want)
		}
	}
	for _, bad := range []Signal{{Type: "phrase", Value: "still going"}, {Type: signalShell}, {Type: signalContext, Value: "lots"}, {Type: signalCacheRebuild, Value: "weekend"}} {
		if _, err := normalized(bad, defaultThresholds()); err == nil {
			t.Errorf("%+v is valid", bad)
		}
	}
}

func TestAPluginSkillMatchesByItsBareName(t *testing.T) {
	if !sameSkill("tools:scan", "scan") || !sameSkill("scan", "/scan") || sameSkill("scanner", "scan") {
		t.Fatal("sameSkill")
	}
}

// pollingHistory has sessions from day 18 on; each of the sessions in asks
// runs gh pr view, the rest don't.
func pollingHistory(days []int, asks map[int]bool) *history.Digest {
	h := historytest.New()
	for _, day := range days {
		s := h.SessionOf(fmt.Sprintf("claude:s%d", day), day, historytest.Attended("cli-ai"))
		s.Prompt(0, "work").Answer(1)
		if asks[day] {
			s.Prompt(2, "status").Tool(2.5, `Bash {"command":"gh pr view"}`).Answer(3)
		}
	}
	return history.NewDigest(history.IndexReport(h.R), account, since)
}

func TestConfirmClosesAFixWhoseSignalFellAndReopensOneWhoseDidNot(t *testing.T) {
	started := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	prs := Signal{Type: signalShell, Value: "gh pr view"}
	inProgress := func(id string, signal Signal) status.Entry {
		return status.Entry{Status: status.InProgress, At: started, Item: store.Recommendation{PackID: shipped().PackID, PatternID: shipped().PatternID, ItemID: id, AccountKey: account.Key, Signal: &signal, Rate: &Rate{Occurrences: 4, Sessions: 4}}}
	}
	now := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)

	// Two sessions since the fix: too few to tell.
	s := status.Statuses{"a": inProgress("a", prs)}
	if confirm(s, pollingHistory([]int{21, 22}, nil), now, shipped()) || s["a"].Status != status.InProgress {
		t.Fatalf("too early: %+v", s["a"])
	}
	// One ask in four sessions, down from four in four: fixed.
	s = status.Statuses{"a": inProgress("a", prs), "none": inProgress("none", Signal{Type: SignalNone}), "gone": {Status: status.Dismissed, At: started, Item: store.Recommendation{ItemID: "gone", AccountKey: account.Key, Signal: &prs, Rate: &Rate{Occurrences: 4, Sessions: 4}}}}
	if !confirm(s, pollingHistory([]int{21, 22, 23, 24}, map[int]bool{22: true}), now, shipped()) || s["a"].Status != status.Fixed {
		t.Fatalf("fixed: %+v", s["a"])
	}
	if !strings.Contains(s["a"].Note, "seen 1 time in 4 sessions since the fix") {
		t.Fatalf("how %q", s["a"].Note)
	}
	if s["none"].Status != status.InProgress || s["gone"].Status != status.Dismissed {
		t.Fatalf("untouched: %+v %+v", s["none"], s["gone"])
	}
	// Two asks in four sessions is exactly half: fixed.
	s = status.Statuses{"a": inProgress("a", prs)}
	if !confirm(s, pollingHistory([]int{21, 22, 23, 24}, map[int]bool{21: true, 22: true}), now, shipped()) || s["a"].Status != status.Fixed {
		t.Fatalf("half: %+v", s["a"])
	}
	// Three in four: better, not yet half; it stays in progress.
	s = status.Statuses{"a": inProgress("a", prs)}
	if confirm(s, pollingHistory([]int{21, 22, 23, 24}, map[int]bool{21: true, 22: true, 23: true}), now, shipped()) || s["a"].Status != status.InProgress {
		t.Fatalf("improving: %+v", s["a"])
	}
	// Four in four, as before: reopened.
	// Another pattern's item is judged by its own pattern's thresholds, so
	// this one leaves it alone.
	theirs := inProgress("theirs", prs)
	theirs.Item.PackID, theirs.Item.PatternID = "acme/tuned", "acme/tuned"
	s = status.Statuses{"a": inProgress("a", prs), "theirs": theirs, "other": {Status: status.InProgress, At: started, Item: store.Recommendation{ItemID: "other", AccountKey: "codex-1", Signal: &prs, Rate: &Rate{Occurrences: 4, Sessions: 4}}}}
	if !confirm(s, pollingHistory([]int{21, 22, 23, 24}, map[int]bool{21: true, 22: true, 23: true, 24: true}), now, shipped()) || s["a"].Status != status.Open || s["a"].Note == "" || s["other"].Status != status.InProgress || s["theirs"].Status != status.InProgress {
		t.Fatalf("reopened: %+v", s)
	}
	// A session that started before the fix and went on after it counts.
	h := historytest.New()
	straddles := h.SessionOf("claude:x", 20, historytest.Attended("cli-ai"))
	straddles.Prompt(0, "before").Answer(1).Prompt(5*60, "after the fix").Answer(5*60 + 1)
	if n := sessionsFor(history.NewDigest(history.IndexReport(h.R), account, since), prs, started); n != 1 {
		t.Fatalf("sessions for %d", n)
	}
}

func TestConfirmLeavesAFixWhoseSignalCountsRunsOfWhatItChanges(t *testing.T) {
	started := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	h := historytest.New()
	for _, day := range []int{21, 22, 23, 24} {
		h.SessionOf(fmt.Sprintf("claude:s%d", day), day, historytest.Attended("cli-ai")).Command(0, "plugin:pr").Answer(1)
	}
	d := history.NewDigest(history.IndexReport(h.R), account, since)
	for _, tc := range []struct {
		existing, value string
		status          string
	}{
		{"/pr", "pr", status.InProgress},
		{"pr", "plugin:pr", status.InProgress},
		{"plugin:pr", "/pr", status.InProgress},
		{"/review", "pr", status.Open},
		{"", "pr", status.Open},
	} {
		signal := Signal{Type: signalSkill, Value: tc.value}
		s := status.Statuses{"a": {Status: status.InProgress, At: started, Note: "by hand", Item: store.Recommendation{PackID: shipped().PackID, PatternID: shipped().PatternID, ItemID: "a", AccountKey: account.Key, Kind: kindSkillChange, Existing: tc.existing, Signal: &signal, Rate: &Rate{Occurrences: 4, Sessions: 4}}}}
		confirm(s, d, started.Add(30*24*time.Hour), shipped())
		if s["a"].Status != tc.status || tc.status == status.InProgress && s["a"].Note != "by hand" {
			t.Errorf("existing %q, signal %q: %+v", tc.existing, tc.value, s["a"])
		}
	}
}
