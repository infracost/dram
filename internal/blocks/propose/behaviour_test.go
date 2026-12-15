package propose

import (
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/history/historytest"
)

// behaviourHistory is the structural fixture, digested.
func behaviourHistory() *history.Digest {
	return history.NewDigest(history.IndexReport(historytest.BehaviourHistory().R), account, windowStart)
}

func TestStructuralSignalsMatchWhatTheTotalsCount(t *testing.T) {
	d := behaviourHistory()
	for _, c := range []struct {
		s    Signal
		want int
	}{
		{Signal{Type: signalShortPrompt}, 3},
		{Signal{Type: signalShortPrompt, Value: "3"}, 6},
		{Signal{Type: signalCommandOnly, Value: "/usage"}, 40},
		{Signal{Type: signalCommandOnly, Value: "usage"}, 40},
		{Signal{Type: signalCommandOnly, Value: "usage", Project: "other"}, 0},
	} {
		if got := len(occurrencesOf(d, c.s, defaultThresholds())); got != c.want {
			t.Errorf("%+v matched %d, want %d", c.s, got, c.want)
		}
	}
}

func TestConfirmCountsACommandGroupsSessionsOnTheDayOfTheFix(t *testing.T) {
	usage := Signal{Type: signalCommandOnly, Value: "usage"}
	started := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	s := status.Statuses{"a": {Status: status.InProgress, At: started, Item: store.Recommendation{PackID: shipped().PackID, PatternID: shipped().PatternID, ItemID: "a", AccountKey: account.Key, Signal: &usage, Rate: &Rate{Occurrences: 40, Sessions: 40}}}}
	if !confirm(s, behaviourHistory(), refreshed, shipped()) || s["a"].Status != status.Open {
		t.Fatalf("25 of 25 sessions on the fix's day, as before: %+v", s["a"])
	}
}

func TestAProposalCanCiteSessionsThatOnlyRanACommand(t *testing.T) {
	d := behaviourHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{{
		Kind: kindScript, Title: "Read usage without a session", Unit: "sessions that only ran /usage", Change: "Use ccusage", Effect: effectRemovesTurns,
		Citations: []string{"C1"}, Signal: Signal{Type: signalCommandOnly, Value: "/usage"},
	}}, d, status.Statuses{}, shipped())
	c.verify(d, agentSetup{}, shipped())
	x := byTitle(c)["Read usage without a session"]
	if x == nil || !x.Verified {
		t.Fatalf("not shown: %+v", x)
	}
	if x.Item.Text[store.SlotSummary] != "40 sessions that only ran /usage" || x.Item.Evidence.Count != 40 || x.Item.Evidence.Sessions != 40 {
		t.Fatalf("headline %q evidence %+v", x.Item.Text[store.SlotSummary], x.Item.Evidence)
	}
	if !strings.Contains(x.Item.Savings.Basis, "made no model calls") {
		t.Fatalf("basis %q", x.Item.Savings.Basis)
	}
	// A later digest that numbers the groups differently still finds the citation.
	if len(x.Citations) != 1 || x.Citations[0] != "cmd:usage@/work/cli-ai" {
		t.Fatalf("citations %v", x.Citations)
	}
	// Only the sessions after a fix count toward its rate.
	if n := sessionsFor(d, Signal{Type: signalCommandOnly, Value: "usage"}, time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)); n != 25 {
		t.Fatalf("sessions since the fix %d", n)
	}
}
