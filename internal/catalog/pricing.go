package catalog

// This file estimates the API-equivalent cost of usage records from a
// rate book built from the model catalog.

import (
	"encoding/json"
	"errors"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/shopspring/decimal"
)

// Estimate prices every usage record, totaling each source and model.
func Estimate(usage []collected.Usage, book RateBook) (*collected.APICost, error) {
	if book.Currency != "USD" {
		return nil, errors.New("only USD rate books are supported")
	}
	cost := &collected.APICost{Assumptions: book.Assumptions, CatalogDataVersion: book.CatalogDataVersion, CatalogResponseSHA256: book.CatalogSHA256, CatalogSource: book.CatalogSource, Category: "counterfactual_api_token_estimate", Currency: book.Currency, Rows: []collected.CostRow{}, Models: map[string]collected.ModelCost{}, RateDate: book.AsOf, Scenario: book.Scenario}
	for _, u := range usage {
		if u.Synthetic() {
			cost.SyntheticZeroUsageRecordsExcluded++
			continue
		}
		rate := book.Models[u.Model]
		key := u.Source + " / " + u.Model
		m, ok := cost.Models[key]
		if !ok {
			m = collected.ModelCost{Model: u.Model, Source: u.Source, Rate: rate}
		}
		m.Tokens.Add(u.Tokens)
		m.Records++
		row := EstimateRecord(u, rate)
		if book.Unavailable && u.UnpricedReason == "" {
			row.Reason = UnavailableReason
		}
		cost.Rows = append(cost.Rows, row)
		if row.Status == collected.CostEstimated {
			m.PricedRecords++
			if len(row.Issues) > 0 {
				m.UncertainRecords++
			}
			m.LowUSD, m.HighUSD = m.LowUSD.Add(*row.LowUSD), m.HighUSD.Add(*row.HighUSD)
			cost.PricedSubtotalLowUSD = cost.PricedSubtotalLowUSD.Add(*row.LowUSD)
			cost.PricedSubtotalHighUSD = cost.PricedSubtotalHighUSD.Add(*row.HighUSD)
		} else {
			m.UnpricedRecords++
			cost.UnpricedRecords++
		}
		cost.Models[key] = m
	}
	return cost, nil
}

// UnavailableReason is why usage is unpriced when there is no catalog at all.
const UnavailableReason = "Price catalog unavailable (no network and no cached prices)"

// EstimateRecord prices one usage record at a rate, or says why it cannot; a
// nil rate is a model the catalog has no price for.
func EstimateRecord(u collected.Usage, r *collected.Rate) collected.CostRow {
	row := collected.CostRow{UsageID: u.ID, Model: u.Model, Ref: u.Ref, Status: "unpriced"}
	unpriced := func(reason string) collected.CostRow {
		row.Reason = reason
		return row
	}
	switch {
	case u.UnpricedReason != "":
		return unpriced(u.UnpricedReason)
	case r == nil:
		return unpriced("No exact model price in catalog")
	case r.InputTiersUnknown:
		return unpriced("Input-size price tiers unavailable")
	}
	n := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	in, read, write, out := n(u.Tokens.InputTokens), n(u.Tokens.CachedInputTokens), n(u.Tokens.CacheWriteInputTokens), n(u.Tokens.OutputTokens)
	if in < 0 || read < 0 || write < 0 || out < 0 {
		return unpriced("Negative token count")
	}
	fresh := in - read - write
	if fresh < 0 {
		return unpriced("Overlapping cache counters exceed input")
	}
	long, prices := false, r.USDPerMillion
	for _, t := range r.InputTiers {
		if in > t.AboveInputTokens {
			long, prices = true, t.USDPerMillion
		}
	}
	// missing is the first token class counted without a price.
	missing := ""
	cost := func(tokens int64, price *decimal.Decimal, class string) decimal.Decimal {
		if price == nil {
			if tokens != 0 && missing == "" {
				missing = class
			}
			return decimal.Zero
		}
		return price.Mul(decimal.NewFromInt(tokens)).Shift(-6)
	}
	base := cost(fresh, prices.Input, "input").Add(cost(read, prices.CacheRead, "cache_read")).Add(cost(out, prices.Output, "output"))
	var lo, hi decimal.Decimal
	issues := []string{}
	if u.Source == config.Claude {
		// Claude's TTL details can cover only part of the cache writes, or
		// disagree with them; either way the cost is a range.
		five, hour := CacheWrites(u.Native)
		known := cost(five, prices.CacheWrite5m, "cache_write_5m").Add(cost(hour, prices.CacheWrite1h, "cache_write_1h"))
		if rest := write - five - hour; rest >= 0 {
			lo, hi = known.Add(cost(rest, prices.CacheWrite5m, "cache_write_5m")), known.Add(cost(rest, prices.CacheWrite1h, "cache_write_1h"))
			if rest != 0 {
				issues = append(issues, "Cache-write TTL unavailable for some tokens; 5m-to-1h rate range")
			}
		} else {
			lo = decimal.Min(known, cost(write, prices.CacheWrite5m, "cache_write_5m"))
			hi = decimal.Max(known, cost(write, prices.CacheWrite1h, "cache_write_1h"))
			issues = append(issues, "Native cache_creation TTL details exceed aggregate cache-write tokens; price both interpretations")
		}
	} else {
		if write != 0 && prices.CacheWrite == nil {
			return unpriced("Cache-write rate unavailable")
		}
		lo = cost(write, prices.CacheWrite, "cache_write")
		hi = lo
	}
	if missing != "" {
		return unpriced("Rate unavailable: " + missing)
	}
	low, high := base.Add(lo), base.Add(hi)
	row.Status, row.LowUSD, row.HighUSD, row.Issues, row.FreshInputTokens, row.LongContext = collected.CostEstimated, &low, &high, issues, &fresh, &long
	return row
}

// CacheWrites is how many of a Claude call's cache writes its native usage
// records as going to the five-minute and the one-hour cache; details that do
// not decode count as zero.
func CacheWrites(native json.RawMessage) (five, hour int64) {
	var n struct {
		CacheCreation struct {
			FiveMinutes int64 `json:"ephemeral_5m_input_tokens"`
			OneHour     int64 `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation"`
	}
	if json.Unmarshal(native, &n) != nil {
		return 0, 0
	}
	return n.CacheCreation.FiveMinutes, n.CacheCreation.OneHour
}
