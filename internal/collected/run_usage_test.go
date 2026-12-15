package collected

import (
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

func TestRunUsageAdd(t *testing.T) {
	known := ReviewCall{ChargedUSD: decimal.RequireFromString("0.03"), Priced: PricedExact, Tokens: CallTokens{Known: true, Input: 1000, CachedInput: 600, CacheWrite: 100, Output: 50}}
	unknown := ReviewCall{ChargedUSD: decimal.RequireFromString("0.02"), Priced: PricedExact}
	refused := ReviewCall{ChargedUSD: decimal.Zero, Priced: PricedRefund, Tokens: CallTokens{Known: true, Input: 500, Output: 10}}

	for _, tc := range []struct {
		name  string
		calls []ReviewCall
		want  RunUsage
	}{
		{"none", nil, RunUsage{}},
		{"known", []ReviewCall{known}, RunUsage{Calls: 1, ChargedUSD: decimal.RequireFromString("0.03"), Input: 1000, CachedInput: 600, CacheWrite: 100, Output: 50}},
		{"unknown adds its estimate and no tokens", []ReviewCall{known, unknown}, RunUsage{Calls: 2, EstimatedCalls: 1, ChargedUSD: decimal.RequireFromString("0.05"), Input: 1000, CachedInput: 600, CacheWrite: 100, Output: 50}},
		{"refused counts nothing, as the ledger removes it", []ReviewCall{refused}, RunUsage{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var u RunUsage
			for _, c := range tc.calls {
				u.Add(c)
			}
			assert.True(t, tc.want.ChargedUSD.Equal(u.ChargedUSD), "charged %s, want %s", u.ChargedUSD, tc.want.ChargedUSD)
			u.ChargedUSD, tc.want.ChargedUSD = decimal.Decimal{}, decimal.Decimal{}
			assert.Equal(t, tc.want, u)
		})
	}
}

func TestRunUsagePlus(t *testing.T) {
	a := RunUsage{Calls: 1, ChargedUSD: decimal.RequireFromString("0.01"), Input: 10, Output: 1}
	b := RunUsage{Calls: 2, EstimatedCalls: 1, ChargedUSD: decimal.RequireFromString("0.02"), Input: 5, CachedInput: 2, CacheWrite: 1, Output: 3}
	got := a.Plus(b)
	assert.True(t, decimal.RequireFromString("0.03").Equal(got.ChargedUSD))
	got.ChargedUSD = decimal.Decimal{}
	assert.Equal(t, RunUsage{Calls: 3, EstimatedCalls: 1, Input: 15, CachedInput: 2, CacheWrite: 1, Output: 4}, got)
}
