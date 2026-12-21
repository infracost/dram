package propose

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/status"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func usd(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// charge records a settled call of kind, as the rolling window holds it.
func charge(t *testing.T, b *pipeline.Budget, kind, amount string) {
	t.Helper()
	c := collected.ReviewCall{At: time.Now().UTC(), Kind: kind, Agent: "claude", Model: "m", EstimateUSD: usd(amount), ChargedUSD: usd(amount), Status: collected.CallOK}
	id, err := b.Reserve(c)
	require.NoError(t, err)
	require.NoError(t, b.Settle(id, c))
}

func TestAPacedCallSpendsTheSevenDayPaceAndAManualOneTheThirtyDayBudget(t *testing.T) {
	tests := []struct {
		name      string
		charges   map[string]string
		paced     bool
		wantAllot string
		wantPaced bool
	}{
		{"recommend charges come out of the pace", map[string]string{"recommend": "4.00"}, true, "0.67", true},
		{"a manual refresh gets the 30-day remainder", map[string]string{"recommend": "4.00"}, false, "16.00", false},
		{"review calls leave the pace untouched", map[string]string{"review": "4.00"}, true, "4.67", true},
		{"an overshoot comes out of the next allotment", map[string]string{"recommend": "1.12"}, true, "3.55", true},
		{"a spent 30-day budget binds before the pace", map[string]string{"review": "19.00"}, true, "1.00", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, b := proposer(t, 20, &fakeRunner{})
			for kind, amount := range tt.charges {
				charge(t, b, kind, amount)
			}
			pl := &planned{fixed: usd("0.10"), full: usd("100"), priced: true}
			p.allot([]*planned{pl}, tt.paced, time.Now())
			assert.Equal(t, tt.wantAllot, pl.allot.StringFixed(2))
			assert.Equal(t, tt.wantPaced, pl.paced)
		})
	}
}

func TestFixedCostComesFirstAndTheCheapestFullReadsAreFunded(t *testing.T) {
	p, _ := proposer(t, 30, &fakeRunner{})
	// $7 of pace: the $2 read in full, the $4 one in full, $1 left for the
	// $9 one, whose $1.50 fixed cost doesn't fit. A refused account gets
	// nothing and takes nothing.
	big := &planned{fixed: usd("1.50"), full: usd("9"), priced: true}
	small := &planned{fixed: usd("0.50"), full: usd("2"), priced: true}
	mid := &planned{fixed: usd("0.50"), full: usd("4"), priced: true}
	paused := &planned{fixed: usd("0.10"), full: usd("1"), priced: true, refused: &skipError{reason: "paused"}}
	p.allot([]*planned{big, small, mid, paused}, true, time.Now())
	assert.True(t, paused.allot.IsZero())
	assert.Equal(t, "2.00", small.allot.StringFixed(2))
	assert.Equal(t, "4.00", mid.allot.StringFixed(2))
	assert.Equal(t, "1.00", big.allot.StringFixed(2))
	_, _, err := p.sampled(big)
	var skip *skipError
	require.ErrorAs(t, err, &skip)
	assert.Contains(t, skip.reason, "the last 7 days' share of the AI budget has $1.00 left, too little to read one session")
	assert.Contains(t, skip.action, "recommendations refresh reads now")
	assert.Equal(t, budgetPace, skip.budget)
}

// sampledCall plans a call for the work history with an allotment that
// covers its fixed cost and about half its sessions, set by the pace.
func sampledCall(t *testing.T, p *Proposer, c *Candidates, tg proposeTarget, now time.Time) *planned {
	t.Helper()
	pl, ok := p.plan(c, status.Statuses{}, tg, "claude-opus-5-5", now, group{shipped()}, true)
	require.True(t, ok)
	p.allot([]*planned{pl}, true, now)
	require.True(t, pl.paced)
	pl.allot = pl.fixed.Add(pl.full.Sub(pl.fixed).Div(decimal.NewFromInt(2)))
	return pl
}

func TestAnAllotmentBelowTheFullReadBuysASampleTheLedgerAccepts(t *testing.T) {
	f := &fakeRunner{answer: oneProposal}
	p, b := proposer(t, 100, f)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	pl, ok := p.plan(c, status.Statuses{}, target(), "claude-opus-5-5", refreshed, group{shipped()}, false)
	require.True(t, ok)
	half := pl.fixed.Add(pl.full.Sub(pl.fixed).Div(decimal.NewFromInt(2)))
	charge(t, b, "review", usd("100").Sub(half).String())
	p.allot([]*planned{pl}, false, time.Now())
	require.True(t, pl.allot.GreaterThan(pl.fixed) && pl.allot.LessThan(pl.full), "allot %s, fixed %s, full %s", pl.allot, pl.fixed, pl.full)
	require.NoError(t, p.send(context.Background(), c, status.Statuses{}, pl))
	run := c.Calls[account.Key]
	require.Equal(t, CallDone, run.Status, run.Error)
	assert.True(t, run.Read.Sampled)
	assert.Positive(t, run.Read.SessionsShown)
	assert.False(t, run.Read.Paced)
}

func TestASampledCallReadsSomeSessionsUnderWholeWindowLabels(t *testing.T) {
	f := &fakeRunner{answer: oneProposal}
	p, _ := proposer(t, 100, f)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	pl := sampledCall(t, p, c, target(), refreshed)
	require.NoError(t, p.send(context.Background(), c, status.Statuses{}, pl))
	run := c.Calls[account.Key]
	require.Equal(t, CallDone, run.Status, "%+v", run)
	require.NotNil(t, run.Read)
	assert.True(t, run.Read.Sampled)
	assert.Equal(t, 4, run.Read.Sessions)
	assert.Less(t, run.Read.SessionsShown, 4)
	assert.Positive(t, run.Read.SessionsShown)
	assert.True(t, run.Read.AllotmentUSD.Equal(pl.allot))
	assert.True(t, run.Read.FullReadUSD.Equal(pl.full))
	assert.True(t, run.CompleteAt.IsZero(), "a sampled read is not a full one")
	prompt := f.calls[0].Prompt
	assert.Contains(t, prompt, "not sampled, to fit the AI budget")
	assert.Contains(t, prompt, "- 4 attended sessions", "totals cover the whole window")
	lines := c.SampledLines(refreshed)
	require.Len(t, lines, 1)
	assert.True(t, strings.HasPrefix(lines[0], account.Label+": read "), lines[0])
	assert.Contains(t, lines[0], "left of the last 7 days' share of the AI budget")
}

func TestASampledCallKeepsOnlyTheItemsWhoseEvidenceItDidNotRead(t *testing.T) {
	d := target().digest
	ref := func(label string) string {
		r, ok := d.Ref(label)
		require.True(t, ok, label)
		return r
	}
	keep := map[*history.Session]bool{}
	for _, s := range d.Sessions {
		keep[s] = s.Label == "S3"
	}
	c := &Candidates{Items: map[string]*Candidate{"again": {Proposal: proposal{Title: "new"}}}}
	earlier := map[string]*Candidate{
		"unread": {Citations: []string{ref("S1:p3"), ref("S2:p3")}},
		"seen":   {Citations: []string{ref("S1:p3"), ref("S3:p3")}},
		"again":  {Proposal: proposal{Title: "old"}, Citations: []string{ref("S1:p3")}},
	}
	c.restoreUnread(earlier, d, keep)
	assert.Contains(t, c.Items, "unread")
	assert.NotContains(t, c.Items, "seen", "the sample read its evidence and didn't propose it again")
	assert.Equal(t, "new", c.Items["again"].Proposal.Title)
}

func TestASmallerAllotmentOnTheSameHistoryIsUnchanged(t *testing.T) {
	f := &fakeRunner{answer: oneProposal}
	p, _ := proposer(t, 100, f)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped()))
	full := c.Calls[account.Key]
	require.Equal(t, CallDone, full.Status)
	require.False(t, full.CompleteAt.IsZero(), "a full read sets CompleteAt")

	_, ok := p.plan(c, status.Statuses{}, target(), "claude-opus-5-5", refreshed.Add(time.Hour), group{shipped()}, true)
	assert.False(t, ok)
	again := c.Calls[account.Key]
	assert.Equal(t, CallUnchanged, again.Status)
	assert.Len(t, f.calls, 1)
	assert.True(t, again.CompleteAt.Equal(full.CompleteAt))
}

func TestCompleteAtSurvivesASampledReadAndAnUnchangedOne(t *testing.T) {
	f := &fakeRunner{answer: oneProposal}
	p, _ := proposer(t, 100, f)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	key := account.Key
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped()))
	first := c.Calls[key].CompleteAt

	// A new setup changes the input, so the next call is planned and sampled.
	tg := target()
	tg.setup.account.Skills[0].Body = "Report findings, then fix them."
	pl := sampledCall(t, p, c, tg, refreshed.Add(time.Hour))
	require.NoError(t, p.send(context.Background(), c, status.Statuses{}, pl))
	require.True(t, c.Calls[key].Read.Sampled)
	assert.True(t, c.Calls[key].CompleteAt.Equal(first))

	_, ok := p.plan(c, status.Statuses{}, tg, "claude-opus-5-5", refreshed.Add(2*time.Hour), group{shipped()}, true)
	require.False(t, ok, "a paced call on the same history is unchanged")
	assert.Equal(t, CallUnchanged, c.Calls[key].Status)
	assert.True(t, c.Calls[key].CompleteAt.Equal(first))
	assert.Empty(t, c.SampledLines(refreshed.Add(2*time.Hour)), "an unchanged call read nothing this run")

	_, ok = p.plan(c, status.Statuses{}, tg, "claude-opus-5-5", refreshed.Add(3*time.Hour), group{shipped()}, false)
	assert.True(t, ok, "a manual refresh may read in full what a sample left out")
}
