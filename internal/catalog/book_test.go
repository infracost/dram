package catalog

import (
	"encoding/json"
	"testing"

	"github.com/infracost/dram/internal/collected"
)

func usage(source, model string, in, cached, write, out int64) collected.Usage {
	total := in + out
	return collected.Usage{ID: model, Source: source, Model: model, Tokens: collected.Tokens{InputTokens: &in, CachedInputTokens: &cached, CacheWriteInputTokens: &write, OutputTokens: &out, TotalTokens: &total}}
}

func TestBookPricesNewModelsAndLeavesUnknownOnesUnpriced(t *testing.T) {
	c := fixture(t)
	book := Book(c, []string{"claude-opus-5-5", "gpt-daybreak-blue-latest"})
	if book.AsOf != c.Date() || book.CatalogSHA256 != c.Hash() || book.Currency != "USD" {
		t.Fatalf("book metadata: %+v", book)
	}
	cost, err := Estimate([]collected.Usage{usage("claude", "claude-opus-5-5", 1000, 0, 0, 100), usage("codex", "gpt-daybreak-blue-latest", 1000, 0, 0, 100)}, book)
	if err != nil {
		t.Fatal(err)
	}
	if s := cost.Rows[0]; s.Status != collected.CostEstimated || s.LowUSD.String() != "0.006" {
		t.Fatalf("claude-opus-5-5 at $4 in, $20 out: %+v", s)
	}
	if u := cost.Rows[1]; u.Status != "unpriced" || u.Reason != "No exact model price in catalog" || u.LowUSD != nil || u.Issues != nil {
		t.Fatalf("unknown model must be unpriced, not $0: %+v", u)
	}
	if cost.UnpricedRecords != 1 || cost.PricedSubtotalLowUSD.String() != "0.006" {
		t.Fatalf("totals: %v %v", cost.UnpricedRecords, cost.PricedSubtotalLowUSD)
	}
	if cost.Models["codex / gpt-daybreak-blue-latest"].Rate != nil {
		t.Fatal("an unknown model must carry no rate")
	}
}

func TestAnUnavailableCatalogSaysWhyNothingIsPriced(t *testing.T) {
	c := unavailable()
	if c.Origin() != OriginUnavailable || len(c.Models) != 0 || c.Date() != "" {
		t.Fatalf("with nothing loaded the catalog is empty: %q %d %q", c.Origin(), len(c.Models), c.Date())
	}
	cost, err := Estimate([]collected.Usage{usage("claude", "claude-opus-5-5", 1000, 0, 0, 100)}, Book(c, []string{"claude-opus-5-5"}))
	if err != nil {
		t.Fatal(err)
	}
	if u := cost.Rows[0]; u.Status != "unpriced" || u.Reason != UnavailableReason || cost.UnpricedRecords != 1 {
		t.Fatalf("unpriced for want of a catalog: %+v", u)
	}
}

func TestAFreeEstimateKeepsItsCostsInJSON(t *testing.T) {
	c := fixture(t)
	m, _ := c.Lookup("claude-opus-5-5")
	rate := Rate(m, c.Source)
	free, err := json.Marshal(EstimateRecord(usage("claude", "claude-opus-5-5", 0, 0, 0, 0), rate))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(free, &got); err != nil {
		t.Fatal(err)
	}
	if got["status"] != collected.CostEstimated || got["low_usd"] != "0" || got["high_usd"] != "0" {
		t.Fatalf("a $0 estimate must say $0: %s", free)
	}
	unpriced, err := json.Marshal(EstimateRecord(usage("claude", "claude-opus-5-5", 0, 0, 0, 0), nil))
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(unpriced, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["low_usd"]; ok {
		t.Fatalf("an unpriced row has no cost: %s", unpriced)
	}
}

func TestEstimateRecordUsesCatalogInputTiers(t *testing.T) {
	c := fixture(t)
	tests := []struct {
		model     string
		source    string
		input     int64
		wantLong  bool
		wantLow   string
		explained string
	}{
		{"gpt-5.6-sol", "codex", 272000, false, "1.108", "at the threshold"},
		{"gpt-5.6-sol", "codex", 300000, true, "2.43", "above 272k input is $8 in and $30 out"},
		{"claude-haiku-5-5", "claude", 100001, true, "0.0525005", "above 100k input every class is 5x"},
	}
	for _, tt := range tests {
		t.Run(tt.explained, func(t *testing.T) {
			m, ok := c.Lookup(tt.model)
			if !ok {
				t.Fatalf("%s not in snapshot", tt.model)
			}
			got := EstimateRecord(usage(tt.source, tt.model, tt.input, 0, 0, 1000), Rate(m, c.Source))
			if got.LongContext == nil || *got.LongContext != tt.wantLong || got.LowUSD.String() != tt.wantLow {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestEstimateRecordRefusesAMissingRate(t *testing.T) {
	c := fixture(t)
	m, _ := c.Lookup("claude-3-opus-20240229")
	rate := Rate(m, c.Source)
	if got := EstimateRecord(usage("claude", "claude-3-opus", 1000, 0, 0, 100), rate); got.Status != collected.CostEstimated {
		t.Fatalf("input and output only: %+v", got)
	}
	got := EstimateRecord(usage("claude", "claude-3-opus", 1000, 500, 0, 100), rate)
	if got.Status != "unpriced" || got.Reason != "Rate unavailable: cache_read" {
		t.Fatalf("cache reads without a cache-read rate must not be free: %+v", got)
	}
	if Rate(Model{ID: "openai:o3-deep-research"}, c.Source) != nil {
		t.Fatal("a model without input and output prices has no rate")
	}
}

func TestUnknownTiersLeaveTheModelUnpriced(t *testing.T) {
	m := Model{ID: "openai:gpt-9", Prices: Prices{Input: "1", Output: "4"}, TiersUnknown: true}
	got := EstimateRecord(usage("codex", "gpt-9", 1000, 0, 0, 10), Rate(m, ""))
	if got.Status != "unpriced" || got.Reason != "Input-size price tiers unavailable" {
		t.Fatalf("unknown tiers must not be flat-rated: %+v", got)
	}
}

func TestRecordedUnpricedReasonWins(t *testing.T) {
	u := usage("copilot", "claude-sonnet-5", 100, 80, 0, 20)
	u.UnpricedReason = "Copilot native usage retained"
	got := EstimateRecord(u, Rate(Model{ID: "anthropic:claude-sonnet-5", Prices: Prices{Input: "3", CachedInput: "0.3", Output: "15"}}, ""))
	if got.Status != "unpriced" || got.Reason != u.UnpricedReason || got.Issues != nil {
		t.Fatalf("a record its parser could not normalize must stay unpriced: %+v", got)
	}
}

func TestCacheWritesReadsIntegerCounts(t *testing.T) {
	tests := []struct {
		native   string
		five     int64
		hour     int64
		explains string
	}{
		{`{"cache_creation":{"ephemeral_5m_input_tokens":30,"ephemeral_1h_input_tokens":70}}`, 30, 70, "both TTLs"},
		{`{"cache_creation":{"ephemeral_1h_input_tokens":70}}`, 0, 70, "one TTL"},
		{`{"cache_creation":{"ephemeral_5m_input_tokens":1.5,"ephemeral_1h_input_tokens":70}}`, 0, 0, "a fraction zeroes the details"},
		{`{"cache_creation":{"ephemeral_5m_input_tokens":"30","ephemeral_1h_input_tokens":null}}`, 0, 0, "a string or null is zero"},
		{`{"cache_creation":[1]}`, 0, 0, "not an object"},
		{`{}`, 0, 0, "no details"},
		{``, 0, 0, "no native record"},
	}
	for _, tt := range tests {
		t.Run(tt.explains, func(t *testing.T) {
			if five, hour := CacheWrites(json.RawMessage(tt.native)); five != tt.five || hour != tt.hour {
				t.Fatalf("got %d, %d", five, hour)
			}
		})
	}
}
