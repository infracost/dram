package propose

import (
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// spend records a settled call for a pack, so a test can put the rolling
// window in the state a later call is checked against.
func spend(t *testing.T, b *pipeline.Budget, packID, trust, usd string) {
	t.Helper()
	amount, err := decimal.NewFromString(usd)
	require.NoError(t, err)
	c := collected.ReviewCall{
		At: time.Now().UTC(), Kind: "recommend", Agent: "claude", Model: "m",
		PackID: packID, PackTrust: trust, EstimateUSD: amount, ChargedUSD: amount, Status: collected.CallOK,
	}
	id, err := b.Reserve(c)
	require.NoError(t, err)
	require.NoError(t, b.Settle(id, c))
}

func call(packID, trust, usd string) collected.ReviewCall {
	amount, _ := decimal.NewFromString(usd)
	return collected.ReviewCall{PackID: packID, PackTrust: trust, EstimateUSD: amount, ChargedUSD: amount}
}

// reserveUnpaced reserves rc with an allotment that never binds, so only
// the 30-day budget and the added-pack share are checked.
func reserveUnpaced(p *Proposer, rc collected.ReviewCall) (string, error) {
	return p.reserve(rc, decimal.NewFromInt(1_000_000), false)
}

const (
	builtin    = "builtin"
	allowed    = "allowed"
	unverified = "unverified"
)

// An added pack is held to its share of the budget, and the reason says so.
func TestAnAddedPackIsCappedAtItsShare(t *testing.T) {
	b, err := pipeline.LoadBudget(t.TempDir(), decimal.NewFromInt(10))
	require.NoError(t, err)
	p := &Proposer{Budget: b, AddedPercent: 25}

	// $2 of the $2.50 share is gone; a $0.40 call still fits.
	spend(t, b, "acme/cost", unverified, "2.00")
	_, err = reserveUnpaced(p, call("acme/cost", unverified, "0.40"))
	require.NoError(t, err)

	// Past the share now, though $7 of the $10 budget is untouched.
	spend(t, b, "acme/cost", unverified, "0.40")
	_, err = reserveUnpaced(p, call("acme/cost", unverified, "0.40"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "packs that are not built in may spend $2.50 of the $10.00 budget")
	assert.Contains(t, err.Error(), "acme/cost")
	var skip *skipError
	require.ErrorAs(t, err, &skip)
	assert.Equal(t, budgetAdded, skip.budget)

	// The core pack is not capped, and the budget still has room for it.
	_, err = reserveUnpaced(p, call("infracost/recommend", builtin, "0.40"))
	require.NoError(t, err, "an added pack must not spend what the core pack needed")
}

// The cap counts every added pack together, not one at a time.
func TestTheShareIsAcrossAllAddedPacks(t *testing.T) {
	b, err := pipeline.LoadBudget(t.TempDir(), decimal.NewFromInt(10))
	require.NoError(t, err)
	p := &Proposer{Budget: b, AddedPercent: 25}

	spend(t, b, "acme/cost", unverified, "2.00")
	_, err = reserveUnpaced(p, call("other/pack", unverified, "1.00"))
	require.Error(t, err, "a second added pack shares the one allowance")
}

// A ledger written before trust was tracked has no trust, so it must
// not read as added spend and refuse everything after an upgrade.
func TestCallsFromBeforePackIDsDoNotCountAsAdded(t *testing.T) {
	b, err := pipeline.LoadBudget(t.TempDir(), decimal.NewFromInt(10))
	require.NoError(t, err)
	p := &Proposer{Budget: b, AddedPercent: 25}

	spend(t, b, "", "", "9.00")
	assert.True(t, b.AddedSpent().IsZero(), "untagged calls are not added spend")
	_, err = reserveUnpaced(p, call("acme/cost", unverified, "0.40"))
	require.NoError(t, err)
}

// 100 lifts the cap; 0 means none, which is what someone setting it to stop
// added packs spending expects it to mean.
func TestWhatTheEndsOfTheRangeMean(t *testing.T) {
	for _, c := range []struct {
		percent   int
		wantError bool
	}{
		{percent: 100, wantError: false},
		{percent: 0, wantError: true},
	} {
		b, err := pipeline.LoadBudget(t.TempDir(), decimal.NewFromInt(10))
		require.NoError(t, err)
		p := &Proposer{Budget: b, AddedPercent: c.percent}

		_, err = reserveUnpaced(p, call("acme/cost", unverified, "0.50"))
		if c.wantError {
			require.Error(t, err, "percent %d", c.percent)
			continue
		}
		require.NoError(t, err, "percent %d", c.percent)
	}
}

// Trust decides what is added, not the id. An allowed repository may ship an
// infracost/ id, and its calls are still an added pack's spending.
func TestTheCapGoesByTrustNotTheID(t *testing.T) {
	b, err := pipeline.LoadBudget(t.TempDir(), decimal.NewFromInt(10))
	require.NoError(t, err)
	p := &Proposer{Budget: b, AddedPercent: 25}

	// An admin-allowed repo shipping an infracost/ id: allowed, not built in.
	spend(t, b, "infracost/extra", allowed, "2.00")
	assert.Equal(t, "2", b.AddedSpent().String(), "an allowed pack's spend is added spend")

	_, err = reserveUnpaced(p, call("infracost/extra", allowed, "1.00"))
	require.Error(t, err, "an infracost/ id does not exempt a pack that is not built in")

	// The same id, built in, is not capped.
	_, err = reserveUnpaced(p, call("infracost/extra", builtin, "1.00"))
	require.NoError(t, err)
}

// The budget limit still applies to an added pack under its share.
func TestTheWholeBudgetStillBoundsAnAddedPack(t *testing.T) {
	b, err := pipeline.LoadBudget(t.TempDir(), decimal.NewFromInt(10))
	require.NoError(t, err)
	p := &Proposer{Budget: b, AddedPercent: 100}

	spend(t, b, "infracost/recommend", builtin, "9.80")
	_, err = reserveUnpaced(p, call("acme/cost", unverified, "0.50"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the AI budget has")
}
