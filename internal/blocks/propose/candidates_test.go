package propose

import (
	"encoding/json"
	"github.com/infracost/dram/internal/store"
	"strings"
	"testing"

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
