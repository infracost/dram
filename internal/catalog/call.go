package catalog

import (
	"slices"

	"github.com/infracost/dram/internal/collected"
	"github.com/shopspring/decimal"
)

// CallRate is a model's API price per million tokens of each class.
type CallRate struct {
	Input, CacheRead, CacheWrite, Output decimal.Decimal
}

// RateFor returns model's API rate. When the catalog cannot price model it
// returns, per class, the highest rate among the models of providers, and
// exact is false.
func (c *Catalog) RateFor(model string, providers ...string) (r CallRate, exact bool) {
	if m, ok := c.Lookup(model); ok {
		if r, ok := callRate(m); ok {
			return r, true
		}
	}
	for _, m := range c.Models {
		if !slices.Contains(providers, m.Provider()) {
			continue
		}
		if p, ok := callRate(m); ok {
			r = CallRate{Input: decimal.Max(r.Input, p.Input), CacheRead: decimal.Max(r.CacheRead, p.CacheRead), CacheWrite: decimal.Max(r.CacheWrite, p.CacheWrite), Output: decimal.Max(r.Output, p.Output)}
		}
	}
	return r, false
}

// callRate is m's base Rate per class. Cache reads and writes without their
// own price cost the input price; Anthropic's cache write is the 5-minute one.
func callRate(m Model) (CallRate, bool) {
	rate := Rate(m, "")
	if rate == nil {
		return CallRate{}, false
	}
	p := rate.USDPerMillion
	if p.Input == nil || p.Output == nil {
		return CallRate{}, false
	}
	or := func(v ...*decimal.Decimal) decimal.Decimal {
		for _, d := range v {
			if d != nil {
				return *d
			}
		}
		return *p.Input
	}
	return CallRate{Input: *p.Input, CacheRead: or(p.CacheRead), CacheWrite: or(p.CacheWrite, p.CacheWrite5m), Output: *p.Output}, true
}

// Cost prices one call's tokens exactly.
func (r CallRate) Cost(t collected.CallTokens) decimal.Decimal {
	fresh := max(0, t.Input-t.CachedInput-t.CacheWrite)
	total := r.Input.Mul(decimal.NewFromInt(fresh)).
		Add(r.CacheRead.Mul(decimal.NewFromInt(t.CachedInput))).
		Add(r.CacheWrite.Mul(decimal.NewFromInt(t.CacheWrite))).
		Add(r.Output.Mul(decimal.NewFromInt(t.Output)))
	return total.Shift(-6)
}
