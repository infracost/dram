package tasks

import (
	"cmp"
	"maps"
	"slices"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/shopspring/decimal"
)

// A call rebuilds the cache when at least rebuildMinTokens, and at least
// rebuildMinPercent of the previous call's input, missed the cache. Smaller
// misses are routine: providers cache in blocks and evict parts early.
const (
	rebuildMinTokens  = 20_000
	rebuildMinPercent = 50
)

// cacheLifetime is how long a provider keeps an unused prompt cache.
// Providers that record no lifetime, such as OpenAI's automatic caching, are
// taken to keep it five minutes, the shortest of them.
var cacheLifetime = map[string]float64{"1h": 60, "5m": 5, "": 5}

// CacheRebuilds finds the model calls that sent most of a session's context
// again rather than reading it from the prompt cache, and prices the
// difference: the tokens sent again at the price they were sent at, less
// the cache-read price they would otherwise have cost. Personal sessions are
// left out, as they are from the rest of the analysis.
func CacheRebuilds(r *collected.Report) *collected.CacheRebuilds {
	out := &collected.CacheRebuilds{
		Rebuilds: []collected.CacheRebuild{},
	}
	if r.Activity.APICost == nil {
		return out
	}
	rates := map[string]*collected.Rate{}
	for _, m := range r.Activity.APICost.Models {
		if m.Rate != nil && rates[m.Model] == nil {
			rates[m.Model] = m.Rate
		}
	}
	priced := pricedHigh(r)
	bySession := map[string][]collected.Usage{}
	spend, avoidable := decimal.Zero, decimal.Zero
	for _, u := range r.Usage {
		if r.Activity.IsPersonal(u.SessionID) {
			continue
		}
		spend = spend.Add(priced[u.ID])
		if u.Tokens.InputTokens != nil && u.Ref != nil {
			bySession[u.SessionID] = append(bySession[u.SessionID], u)
		}
	}
	for _, sessionID := range slices.Sorted(maps.Keys(bySession)) {
		calls := bySession[sessionID]
		// A resumed session can span files, so the line only orders calls
		// recorded at the same time.
		slices.SortStableFunc(calls, func(a, b collected.Usage) int {
			return cmp.Or(a.Timestamp.Compare(b.Timestamp), cmp.Compare(a.Ref.Path, b.Ref.Path), cmp.Compare(a.Ref.Line, b.Ref.Line))
		})
		// held is the lifetime of the cache the earlier calls wrote, which
		// is what decides whether it had expired.
		held := cacheTTL(catalog.CacheWrites(calls[0].Native))
		for i := 1; i < len(calls); i++ {
			prev, u := calls[i-1], calls[i]
			five, hour := catalog.CacheWrites(u.Native)
			ttl := cacheTTL(five, hour)
			before := held
			if ttl != "" {
				held = ttl
			}
			heldTokens := *prev.Tokens.InputTokens
			missed := min(heldTokens, *u.Tokens.InputTokens) - valueOf(u.Tokens.CachedInputTokens)
			if missed < rebuildMinTokens || missed*100 < heldTokens*rebuildMinPercent {
				continue
			}
			idle := u.Timestamp.Sub(prev.Timestamp).Minutes()
			// An expired cache is rebuilt whatever the model, so idle wins.
			cause := collected.RebuildOther
			switch {
			case idle >= cacheLifetime[before]:
				cause = collected.RebuildIdle
			case u.Model != prev.Model:
				cause = collected.RebuildModelSwitch
			}
			rb := collected.CacheRebuild{At: u.Timestamp, Cause: cause, IdleMinutes: int(max(idle, 0)), Model: u.Model, Source: u.Source, SessionID: sessionID, TTL: before, Tokens: missed, UsageID: u.ID}
			if cause == collected.RebuildModelSwitch {
				rb.PreviousModel = prev.Model
			}
			if _, ok := priced[u.ID]; ok {
				if extra, ok := extraCost(rates[u.Model], u.Tokens, five, missed); ok {
					rb.ExtraUSD = &extra
					if cause != collected.RebuildOther {
						avoidable = avoidable.Add(extra)
					}
				}
			}
			out.Rebuilds = append(out.Rebuilds, rb)
		}
	}
	// Time order across sessions, for the detailed list.
	slices.SortStableFunc(out.Rebuilds, func(a, b collected.CacheRebuild) int {
		return a.At.Compare(b.At)
	})
	out.AvoidableHighUSD, out.SpendHighUSD = avoidable, spend
	return out
}

func pricedHigh(r *collected.Report) map[string]decimal.Decimal {
	out := map[string]decimal.Decimal{}
	if r.Activity.APICost == nil {
		return out
	}
	for _, row := range r.Activity.APICost.Rows {
		if row.Status == collected.CostEstimated {
			out[row.UsageID] = *row.HighUSD
		}
	}
	return out
}

// extraCost is what sending tokens again cost above reading them from the
// cache, priced as the cost row's high estimate prices the call: written tokens
// at its average write price, the rest at the input price. It is false when
// the rate cannot price the call or nothing extra was paid.
func extraCost(rate *collected.Rate, t collected.Tokens, five, tokens int64) (decimal.Decimal, bool) {
	if rate == nil {
		return decimal.Zero, false
	}
	prices := rate.USDPerMillion
	for _, tier := range rate.InputTiers {
		if valueOf(t.InputTokens) > tier.AboveInputTokens {
			prices = tier.USDPerMillion
		}
	}
	if prices.Input == nil {
		return decimal.Zero, false
	}
	read := decimal.Zero
	if prices.CacheRead != nil {
		read = *prices.CacheRead
	}
	write := valueOf(t.CacheWriteInputTokens)
	written := min(tokens, write)
	extra := prices.Input.Sub(read).Mul(decimal.NewFromInt(tokens - written))
	per := int64(1_000_000)
	if written > 0 {
		var paid decimal.Decimal // for all of the call's writes
		five = min(five, write)
		switch short, long := prices.CacheWrite5m, prices.CacheWrite1h; {
		case short != nil && long != nil:
			paid = short.Mul(decimal.NewFromInt(five)).Add(long.Mul(decimal.NewFromInt(write - five)))
		case prices.CacheWrite != nil:
			paid = prices.CacheWrite.Mul(decimal.NewFromInt(write))
		default:
			return decimal.Zero, false
		}
		// The written tokens' share of paid is paid*written/write, so the
		// whole sum is taken over write and divided once.
		extra = extra.Sub(read.Mul(decimal.NewFromInt(written))).Mul(decimal.NewFromInt(write)).Add(paid.Mul(decimal.NewFromInt(written)))
		per *= write
	}
	if extra.Sign() <= 0 {
		return decimal.Zero, false
	}
	return extra.DivRound(decimal.NewFromInt(per), collected.QuotientPlaces), true
}

// cacheTTL is the cache lifetime most of a call's writes were recorded at,
// 1h or 5m, or "" when it recorded none.
func cacheTTL(five, hour int64) string {
	switch {
	case hour > five:
		return "1h"
	case five > 0:
		return "5m"
	}
	return ""
}

func valueOf(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
