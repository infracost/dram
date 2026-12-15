package collected

import "github.com/shopspring/decimal"

// RunUsage is what a run's model calls used: their tokens, and what they
// were charged at catalog API rates. A call whose agent reported no usage
// adds its estimate to ChargedUSD and no tokens, and counts as estimated.
type RunUsage struct {
	CacheWrite     int64           `json:"cache_write"`
	CachedInput    int64           `json:"cached_input"`
	Calls          int             `json:"calls"`
	ChargedUSD     decimal.Decimal `json:"charged_usd"`
	EstimatedCalls int             `json:"estimated_calls"`
	Input          int64           `json:"input"`
	Output         int64           `json:"output"`
}

// Add counts one settled call. A refused call is left out, as the ledger
// removes it.
func (u *RunUsage) Add(c ReviewCall) {
	if c.Priced == PricedRefund {
		return
	}
	u.Calls++
	u.ChargedUSD = u.ChargedUSD.Add(c.ChargedUSD)
	if !c.Tokens.Known {
		u.EstimatedCalls++
		return
	}
	u.Input += c.Tokens.Input
	u.Output += c.Tokens.Output
	u.CachedInput += c.Tokens.CachedInput
	u.CacheWrite += c.Tokens.CacheWrite
}

// Plus is u with o's calls added.
func (u RunUsage) Plus(o RunUsage) RunUsage {
	u.Calls += o.Calls
	u.EstimatedCalls += o.EstimatedCalls
	u.ChargedUSD = u.ChargedUSD.Add(o.ChargedUSD)
	u.Input += o.Input
	u.Output += o.Output
	u.CachedInput += o.CachedInput
	u.CacheWrite += o.CacheWrite
	return u
}
