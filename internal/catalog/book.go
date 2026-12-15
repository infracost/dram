package catalog

import (
	"maps"
	"slices"

	"github.com/infracost/dram/internal/collected"
	"github.com/shopspring/decimal"
)

const scenario = "Standard direct API token rates, observed cache behavior, global routing"

var assumptions = []string{
	"Matches recorded model IDs to cost.dev direct/realtime/global/USD offerings, refreshed at most daily. When cost.dev is unreachable the last cached copy is used.",
	"Uses current standard rates for historical usage, not necessarily the prices effective on each usage date.",
	"Assumes standard processing and global routing. Excludes Fast/Priority uplifts, Batch discounts, regional uplifts, negotiated discounts, taxes, gateway fees, subscription allocation and separate server-side tool charges.",
	"Preserves observed cache hits rather than assuming all input is uncached. Equivalent API caching and prompt behavior are assumptions, not a guarantee of the same bill when migrating.",
	"Claude records with inconsistent cache-write aggregates and TTL details produce an uncertainty range; normalized observed token totals are not silently rewritten. Reasoning is not charged twice.",
	"API cost estimates are associated with usage records and models, not arbitrarily split among tasks sharing a session.",
}

// RateBook is the rates of the recorded models and the catalog they came from.
type RateBook struct {
	Currency, AsOf, Scenario     string
	Assumptions                  []string
	CatalogDataVersion           map[string]string
	CatalogSource, CatalogSHA256 string
	Models                       map[string]*collected.Rate // only models the catalog prices
	Unavailable                  bool                       // no catalog was fetched or cached
}

// Book builds the rate book for the recorded models from a catalog.
func Book(c *Catalog, models []string) RateBook {
	rates := map[string]*collected.Rate{}
	for _, name := range models {
		if m, ok := c.Lookup(name); ok {
			if r := Rate(m, c.Source); r != nil {
				rates[name] = r
			}
		}
	}
	return RateBook{Currency: "USD", AsOf: c.Date(), Scenario: scenario, Assumptions: slices.Clone(assumptions), CatalogDataVersion: maps.Clone(c.DataVersion), CatalogSource: c.Source, CatalogSHA256: c.Hash(), Models: rates, Unavailable: len(c.Models) == 0}
}

// Rate is a catalog model's rate, or nil without both input and output prices.
func Rate(m Model, source string) *collected.Rate {
	if m.Prices.Input == "" || m.Prices.Output == "" {
		return nil
	}
	anthropic := m.Provider() == "anthropic"
	r := &collected.Rate{CatalogModelID: m.ID, SourceURL: source, USDPerMillion: perMillion(m.Prices, anthropic), InputTiersUnknown: m.TiersUnknown}
	for _, t := range m.Tiers {
		r.InputTiers = append(r.InputTiers, collected.RateTier{AboveInputTokens: t.AboveInputTokens, USDPerMillion: perMillion(t.Prices, anthropic)})
	}
	return r
}

func perMillion(p Prices, anthropic bool) collected.TokenPrices {
	out := collected.TokenPrices{Input: usd(p.Input), Output: usd(p.Output), CacheRead: usd(p.CachedInput)}
	if anthropic {
		out.CacheWrite5m, out.CacheWrite1h = usd(p.CacheWrite5m), usd(p.CacheWrite1h)
	} else {
		out.CacheWrite = usd(p.CacheWrite5m)
	}
	return out
}

// usd is a catalog price, or nil when there is none.
func usd(s string) *decimal.Decimal {
	d, err := decimal.NewFromString(s)
	if err != nil {
		return nil
	}
	return &d
}
