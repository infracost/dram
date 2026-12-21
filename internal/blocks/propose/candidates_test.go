package propose

import (
	"encoding/json"
	"fmt"
	"github.com/infracost/dram/internal/store"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/status"
	"github.com/stretchr/testify/assert"
)

func TestCandidatesAreShownMostValuableFirst(t *testing.T) {
	price := func(s string) *decimal.Decimal { d := historytest.USD(s); return &d }
	minutes := func(n int) *int { return &n }
	c := &Candidates{Items: map[string]*Candidate{
		// 10 minutes is weighed as $10, so it sits between $12 and $9.50.
		"a": {Verified: true, Item: store.Recommendation{ItemID: "a", Savings: &store.Savings{MinutesPerMonth: minutes(10)}}},
		"b": {Verified: true, Item: store.Recommendation{ItemID: "b", Savings: &store.Savings{USDPerMonth: price("9.5")}}},
		"c": {Verified: true, Item: store.Recommendation{ItemID: "c", Savings: &store.Savings{USDPerMonth: price("12")}}},
		"d": {Verified: false, Item: store.Recommendation{ItemID: "d", Savings: &store.Savings{USDPerMonth: price("100")}}},
		"e": {Verified: true, Item: store.Recommendation{ItemID: "e", Evidence: &store.Evidence{Count: 9}}},
	}}
	ids := []string{}
	for _, i := range c.Verified(Config{}) {
		ids = append(ids, i.ItemID)
	}
	if strings.Join(ids, ",") != "c,a,b,e" {
		t.Fatalf("order %v", ids)
	}
}

func TestSavingsKeepExactDecimals(t *testing.T) {
	usd := decimal.RequireFromString("12.345678901234567890")
	b, err := json.Marshal(Savings{USDPerMonth: &usd})
	if err != nil || string(b) != `{"usd_per_month":"12.34567890123456789"}` {
		t.Fatalf("%s %v", b, err)
	}
	var back Savings
	if err := json.Unmarshal(b, &back); err != nil || !back.USDPerMonth.Equal(usd) {
		t.Fatalf("%+v %v", back, err)
	}
}

// One state directory holds every model pattern's candidates, so a second
// pattern's refresh must not delete or restamp the first pattern's.
func TestASecondPatternLeavesTheFirstPatternsCandidates(t *testing.T) {
	mine := shipped()
	theirs := Config{PackID: "other/pack", PatternID: "other/propose", MinOccurrences: 1, MinSessions: 1}
	item := func(cfg Config, id string) *Candidate {
		return &Candidate{Verified: true, Item: store.Recommendation{
			PackID: cfg.PackID, PatternID: cfg.PatternID, ItemID: id, AccountKey: "claude-1",
		}}
	}
	c := &Candidates{
		Items: map[string]*Candidate{itemKey(mine, "rec-mine"): item(mine, "rec-mine"), itemKey(theirs, "rec-theirs"): item(theirs, "rec-theirs")},
		Calls: map[string]Call{mine.callKey("claude-1"): {Status: CallDone, Input: "mine"}},
	}
	d := &history.Digest{Account: history.Account{Key: "claude-1"}}
	c.replace(nil, d, status.Statuses{}, theirs)

	assert.NotNil(t, c.Items[itemKey(mine, "rec-mine")], "the other pattern's item is untouched")
	assert.Nil(t, c.Items[itemKey(theirs, "rec-theirs")], "its own unacted item is replaced")
	assert.Equal(t, "mine", c.Calls[mine.callKey("claude-1")].Input, "each pattern records its own call")
	assert.NotEqual(t, mine.callKey("claude-1"), theirs.callKey("claude-1"))
}

// Two patterns that propose the same thing for one account hash to the same
// item id, so the file must key them apart.
func TestTwoPatternsProposingTheSameThingKeepBothItems(t *testing.T) {
	mine := shipped()
	theirs := mine
	theirs.PackID, theirs.PatternID = "other/pack", "other/propose"
	p := proposal{Kind: kindScript, Title: "A prs script", Change: "x", Effect: effectRemovesTurns, Citations: []string{"S1:p3", "S2:p3", "S3:p3"}, Signal: Signal{Type: signalShell, Value: "gh pr view"}}
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	d := workHistory()
	c.replace([]proposal{p}, d, status.Statuses{}, mine)
	c.replace([]proposal{p}, d, status.Statuses{}, theirs)

	assert.Len(t, c.Items, 2, "the second pattern must not overwrite the first")
	for _, cfg := range []Config{mine, theirs} {
		c.verify(d, workSetup(), cfg)
		assert.Len(t, c.Verified(cfg), 1, "each pattern keeps its own item")
	}
}

// Propose returns what the pattern asked for, not the whole file, so
// detection does not restamp another pattern's items with this one's.
func TestVerifiedLeavesTheOtherPatternsItems(t *testing.T) {
	mine := shipped()
	theirs := Config{PackID: "other/pack", PatternID: "other/propose"}
	item := func(cfg Config, id string) *Candidate {
		return &Candidate{Verified: true, Item: store.Recommendation{
			PackID: cfg.PackID, PatternID: cfg.PatternID, ItemID: id,
		}}
	}
	c := &Candidates{Items: map[string]*Candidate{"rec-mine": item(mine, "rec-mine"), "rec-theirs": item(theirs, "rec-theirs")}}

	got := c.Verified(mine)
	assert.Len(t, got, 1)
	assert.Equal(t, "rec-mine", got[0].ItemID)
}

func TestProblems(t *testing.T) {
	now := time.Date(2026, 3, 1, 6, 0, 0, 0, time.UTC)
	earlier := now.Add(-24 * time.Hour)
	skip := func(label, budget, amount string, at time.Time) Call {
		return Call{AccountLabel: label, At: at, Status: CallSkipped, Budget: budget, Error: "has $" + amount + " left", Action: "act", Problem: label + ": the last refresh didn't propose: $" + amount}
	}
	failed := func(label string, at time.Time) Call {
		return Call{AccountLabel: label, At: at, Status: CallFailed, Problem: label + ": acme/x: the last refresh couldn't propose: boom"}
	}
	// 2 accounts, each with the shared call and 2 added patterns.
	spread := func(budget string) map[string]Call {
		out := map[string]Call{}
		for _, a := range []string{"claude", "codex"} {
			for i, k := range []string{"", "/acme/x", "/acme/y"} {
				out[a+k] = skip(a, budget, fmt.Sprintf("%d.10", i), now)
			}
		}
		return out
	}
	with := func(calls map[string]Call, key string, c Call) map[string]Call {
		calls[key] = c
		return calls
	}
	cases := []struct {
		name     string
		calls    map[string]Call
		problems []string
		notes    []string
	}{
		{name: "pace on every call is one line", calls: spread(budgetPace), problems: []string{budgetProblem(budgetPace, []string{"claude", "codex"})}},
		{name: "total on every call is one line", calls: spread(budgetTotal), problems: []string{budgetProblem(budgetTotal, []string{"claude", "codex"})}},
		{
			name:     "a failed added pattern keeps its line after the budget line",
			calls:    with(spread(budgetPace), "codex/acme/z", failed("codex", now)),
			problems: []string{budgetProblem(budgetPace, []string{"claude", "codex"}), "codex: acme/x: the last refresh couldn't propose: boom"},
		},
		{
			name:     "a pattern's failed list keeps its line",
			calls:    map[string]Call{"claude": {AccountLabel: "claude", At: now, Status: CallDone, Problem: "claude: the last refresh couldn't read every pattern's answer: the answer has no list for infracost/second"}},
			problems: []string{"claude: the last refresh couldn't read every pattern's answer: the answer has no list for infracost/second"},
		},
		{name: "a pause gives no line", calls: map[string]Call{"claude": {AccountLabel: "claude", At: now, Status: CallSkipped, Error: "paused"}}, problems: []string{}},
		{
			name:     "total takes in pace",
			calls:    map[string]Call{"a": skip("A", budgetPace, "1", now), "b": skip("B", budgetTotal, "2", now)},
			problems: []string{budgetProblem(budgetTotal, []string{"B", "A"})},
		},
		{
			name:     "an account under total and pace is named once",
			calls:    map[string]Call{"a": skip("A", budgetTotal, "1", now), "a/acme/x": skip("A", budgetPace, "1", now)},
			problems: []string{budgetProblem(budgetTotal, []string{"A"})},
		},
		{
			name:     "added comes before pace",
			calls:    map[string]Call{"a": skip("A", budgetPace, "1", now), "b": skip("B", budgetAdded, "2", now)},
			problems: []string{budgetProblem(budgetAdded, []string{"B"}), budgetProblem(budgetPace, []string{"A"})},
		},
		{
			name:     "added and total both show",
			calls:    map[string]Call{"a": skip("A", budgetAdded, "1", now), "b": skip("B", budgetTotal, "2", now)},
			problems: []string{budgetProblem(budgetTotal, []string{"B"}), budgetProblem(budgetAdded, []string{"A"})},
		},
		{name: "a $0 budget is a note", calls: spread(budgetOff), problems: []string{}, notes: []string{budgetProblem(budgetOff, []string{"claude", "codex"})}},
		{
			name:     "an older budget skip gives no line",
			calls:    map[string]Call{"a": skip("A", budgetPace, "1", earlier), "b": {AccountLabel: "B", At: now, Status: CallDone}},
			problems: []string{},
		},
		{
			name:     "an older failed call still shows",
			calls:    map[string]Call{"a": failed("A", earlier), "b": {AccountLabel: "B", At: now, Status: CallDone}},
			problems: []string{"A: acme/x: the last refresh couldn't propose: boom"},
		},
		{
			name:     "a skip saved before the upgrade keeps its own line",
			calls:    map[string]Call{"a": skip("A", "", "1", now)},
			problems: []string{"A: the last refresh didn't propose: $1"},
		},
		{
			name:     "an older skip saved before the upgrade gives no line",
			calls:    map[string]Call{"a": skip("A", "", "1", earlier), "b": {AccountLabel: "B", At: now, Status: CallDone}},
			problems: []string{},
		},
		{
			name:     "the budget line comes first",
			calls:    map[string]Call{"a": failed("A", now), "b": skip("B", budgetTotal, "1", now)},
			problems: []string{budgetProblem(budgetTotal, []string{"B"}), "A: acme/x: the last refresh couldn't propose: boom"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			problems, notes := Problems(tc.calls)
			assert.Equal(t, tc.problems, problems)
			assert.Equal(t, tc.notes, notes)
		})
	}
}

func TestABudgetLineNamesBothCommands(t *testing.T) {
	for _, b := range []string{budgetPace, budgetTotal, budgetAdded} {
		line := budgetProblem(b, []string{"claude", "co\x1b[31mdex"})
		assert.Contains(t, line, "claude, codex", b)
		assert.Contains(t, line, "recommendations refresh", b)
		assert.Contains(t, line, "config set budget.", b)
		assert.NotContains(t, line, "$", b)
	}
	assert.Contains(t, budgetProblem(budgetPace, nil), "config set budget.usd_30d")
	assert.Contains(t, budgetProblem(budgetTotal, nil), "config set budget.usd_30d")
	assert.Contains(t, budgetProblem(budgetAdded, nil), "config set budget.added_percent")
	accounts := []string{"claude", "codex"}
	assert.Equal(t, "The last refresh skipped calls for claude, codex: the last 7 days' share of the AI budget has too little left. dram recommendations refresh reads now, from the 30-day budget. dram config set budget.usd_30d <dollars> changes the budget.", budgetProblem(budgetPace, accounts))
	assert.Equal(t, "The last refresh skipped calls for claude, codex: the AI budget has too little left for the last 30 days. dram config set budget.usd_30d <dollars> changes the budget, then dram recommendations refresh reads now.", budgetProblem(budgetTotal, accounts))
	assert.Equal(t, "The last refresh skipped calls for claude, codex: packs that are not built in have spent their share of the AI budget. dram config set budget.added_percent <percent> changes their share, then dram recommendations refresh reads now.", budgetProblem(budgetAdded, accounts))
	assert.Equal(t, "The AI budget was $0 at the last refresh, so recommendations reuse earlier reviews. dram config set budget.usd_30d <dollars> turns on new ones.", budgetProblem(budgetOff, accounts))
}
