package catalog

import (
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/testutil"
)

func TestRateForPricesKnownModelsAndBoundsUnknownOnes(t *testing.T) {
	c := (&Catalog{TakenAt: testutil.At("2027-01-01T00:00:00Z"), Models: []Model{
		{ID: "anthropic:cheap", Prices: Prices{Input: "1", Output: "5", CachedInput: "0.1", CacheWrite5m: "1.25"}},
		{ID: "anthropic:dear", Prices: Prices{Input: "15", Output: "75"}},
		{ID: "openai:other", Prices: Prices{Input: "100", Output: "100"}},
	}}).build()
	r, exact := c.RateFor("cheap", "anthropic")
	if !exact || r.Input.String() != "1" || r.CacheRead.String() != "0.1" || r.CacheWrite.String() != "1.25" || r.Output.String() != "5" {
		t.Fatalf("cheap = %+v, %v", r, exact)
	}
	r, exact = c.RateFor("unknown-model", "anthropic")
	if exact || r.Input.String() != "15" || r.Output.String() != "75" || r.CacheRead.String() != "15" {
		t.Fatalf("unknown model must be charged at the agent's most expensive rate: %+v, %v", r, exact)
	}
	cost := CallRate{Input: r.Input, CacheRead: r.CacheRead, CacheWrite: r.CacheWrite, Output: r.Output}.Cost(collected.CallTokens{Input: 1_000_000, Output: 2_000_000})
	if cost.String() != "165" {
		t.Fatalf("cost = %s", cost)
	}
	cheap, _ := c.RateFor("cheap")
	got := cheap.Cost(collected.CallTokens{Input: 1000, CachedInput: 600, CacheWrite: 200, Output: 100})
	// fresh 200 at 1, reads 600 at 0.1, writes 200 at 1.25, output 100 at 5, per million
	if got.String() != "0.00101" {
		t.Fatalf("cached cost = %s", got)
	}
}
