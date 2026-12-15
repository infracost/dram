package tasks

import (
	"encoding/json"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/testutil"
)

func i64(n int64) *int64 { return &n }

type call struct {
	sessionID, model, at string
	line                 int64
	in, cached, write    int64
	ttl                  string
}

// rebuildReport prices Claude at $5 a million input, $0.50 cached, $6.25 and
// $10 for five-minute and one-hour cache writes, and GPT at $2 input and
// $0.20 cached with no separate write.
func rebuildReport(calls ...call) *collected.Report {
	r := &collected.Report{Activity: &collected.Activity{
		APICost: &collected.APICost{Models: map[string]collected.ModelCost{
			"opus":   {Model: "claude-opus-5", Rate: &collected.Rate{USDPerMillion: collected.TokenPrices{Input: usdPrice("5"), CacheRead: usdPrice("0.5"), CacheWrite5m: usdPrice("6.25"), CacheWrite1h: usdPrice("10"), Output: usdPrice("25")}}},
			"sonnet": {Model: "claude-sonnet-5", Rate: &collected.Rate{USDPerMillion: collected.TokenPrices{Input: usdPrice("2"), CacheRead: usdPrice("0.2"), CacheWrite5m: usdPrice("2.5"), CacheWrite1h: usdPrice("4"), Output: usdPrice("10")}}},
			"gpt":    {Model: "gpt-6", Rate: &collected.Rate{USDPerMillion: collected.TokenPrices{Input: usdPrice("2"), CacheRead: usdPrice("0.2"), Output: usdPrice("10")}}},
		}},
		Personal: &collected.Personal{SessionIDs: []string{"personal"}},
	}}
	for i, c := range calls {
		id := c.sessionID + string(rune('a'+i))
		native, _ := json.Marshal(map[string]any{"cache_creation": map[string]int64{"ephemeral_" + c.ttl + "_input_tokens": c.write}})
		r.Usage = append(r.Usage, collected.Usage{ID: id, SessionID: c.sessionID, Model: c.model, Source: "claude", Timestamp: testutil.At(c.at), Ref: &collected.Ref{Path: c.sessionID, Line: c.line}, Native: native,
			Tokens: collected.Tokens{InputTokens: i64(c.in), CachedInputTokens: i64(c.cached), CacheWriteInputTokens: i64(c.write)}})
		r.Activity.APICost.Rows = append(r.Activity.APICost.Rows, collected.CostRow{UsageID: id, Status: "estimated", HighUSD: usd("1")})
	}
	return r
}

func TestCacheRebuildCauses(t *testing.T) {
	r := rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		// 30 minutes later, inside the hour: read from the cache.
		call{"s", "claude-opus-5", "2026-10-12T09:30:00Z", 2, 110_000, 100_000, 10_000, "1h"},
		// Two hours later: the cache expired and 110k was written again.
		call{"s", "claude-opus-5", "2026-10-12T11:30:00Z", 3, 112_000, 0, 112_000, "1h"},
		// A minute later on Sonnet, which has its own cache.
		call{"s", "claude-sonnet-5", "2026-10-12T11:31:00Z", 4, 113_000, 0, 113_000, "1h"},
		// Two minutes later, same model, most of it missed: unexplained.
		call{"s", "claude-sonnet-5", "2026-10-12T11:33:00Z", 5, 114_000, 10_000, 104_000, "1h"},
		// A small miss is routine.
		call{"s", "claude-sonnet-5", "2026-10-12T11:34:00Z", 6, 120_000, 100_000, 20_000, "1h"},
	)
	c := CacheRebuilds(r)
	if len(c.Rebuilds) != 3 {
		t.Fatalf("%+v", c.Rebuilds)
	}
	idle, switched, other := c.Rebuilds[0], c.Rebuilds[1], c.Rebuilds[2]
	// 110k sent again at the one-hour write price less the read price:
	// 110,000 × ($10 − $0.50) / 1M.
	if idle.Cause != collected.RebuildIdle || idle.IdleMinutes != 120 || idle.Tokens != 110_000 || idle.TTL != "1h" || idle.ExtraUSD.String() != "1.045" {
		t.Fatalf("%+v", idle)
	}
	// 112k on Sonnet: 112,000 × ($4 − $0.20) / 1M.
	if switched.Cause != collected.RebuildModelSwitch || switched.PreviousModel != "claude-opus-5" || switched.ExtraUSD.String() != "0.4256" {
		t.Fatalf("%+v", switched)
	}
	if other.Cause != collected.RebuildOther || other.Tokens != 103_000 {
		t.Fatalf("%+v", other)
	}
	// Only idle and model-switch rebuilds are avoidable.
	if c.AvoidableHighUSD.String() != "1.4706" || c.SpendHighUSD.String() != "6" {
		t.Fatalf("avoidable %s of %s", c.AvoidableHighUSD, c.SpendHighUSD)
	}
}

// A five-minute cache expires after five minutes; a provider that records no
// lifetime and no cache write is priced at its input rate.
func TestCacheRebuildLifetimes(t *testing.T) {
	c := CacheRebuilds(rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 50_000, 0, 50_000, "5m"},
		call{"s", "claude-opus-5", "2026-10-12T09:07:00Z", 2, 52_000, 0, 52_000, "5m"},
		call{"g", "gpt-6", "2026-10-12T09:00:00Z", 1, 40_000, 0, 0, ""},
		call{"g", "gpt-6", "2026-10-12T09:10:00Z", 2, 41_000, 0, 0, ""},
	))
	if len(c.Rebuilds) != 2 {
		t.Fatalf("%+v", c.Rebuilds)
	}
	for _, rb := range c.Rebuilds {
		if rb.Cause != collected.RebuildIdle {
			t.Fatalf("%+v", rb)
		}
	}
	// 40,000 × ($2 − $0.20) / 1M and 50,000 × ($6.25 − $0.50) / 1M.
	bySession := map[string]string{}
	for _, rb := range c.Rebuilds {
		bySession[rb.SessionID] = rb.ExtraUSD.String()
	}
	if bySession["g"] != "0.072" || bySession["s"] != "0.2875" {
		t.Fatal(bySession)
	}
}

// Personal sessions stay out, as they do from the rest of the analysis, and
// calls without per-call input cannot be compared.
func TestCacheRebuildsSkipPersonalAndUnknown(t *testing.T) {
	r := rebuildReport(
		call{"personal", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"personal", "claude-opus-5", "2026-10-12T12:00:00Z", 2, 100_000, 0, 100_000, "1h"},
		call{"u", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"u", "claude-opus-5", "2026-10-12T12:00:00Z", 2, 100_000, 0, 100_000, "1h"},
	)
	r.Usage[2].Tokens.InputTokens = nil
	c := CacheRebuilds(r)
	if len(c.Rebuilds) != 0 || c.SpendHighUSD.String() != "2" {
		t.Fatalf("%+v spend %s", c.Rebuilds, c.SpendHighUSD)
	}
}

// An expired cache is rebuilt whatever the model, so a model switch after a
// long break is idle.
func TestCacheRebuildIdleBeatsModelSwitch(t *testing.T) {
	c := CacheRebuilds(rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"s", "claude-sonnet-5", "2026-10-12T11:00:00Z", 2, 100_000, 0, 100_000, "1h"},
	))
	// 100,000 × ($4 − $0.20) / 1M.
	if len(c.Rebuilds) != 1 || c.Rebuilds[0].Cause != collected.RebuildIdle || c.Rebuilds[0].PreviousModel != "" || c.Rebuilds[0].ExtraUSD.String() != "0.38" {
		t.Fatalf("%+v", c.Rebuilds)
	}
}

// Whether the cache expired depends on the lifetime the earlier calls wrote
// it with, not the one the rebuilding call writes; the write is still priced
// at its own lifetime.
func TestCacheRebuildLifetimeIsTheHeldCaches(t *testing.T) {
	c := CacheRebuilds(rebuildReport(
		call{"short", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 50_000, 0, 50_000, "5m"},
		call{"short", "claude-opus-5", "2026-10-12T09:30:00Z", 2, 52_000, 0, 52_000, "1h"},
		call{"long", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 50_000, 0, 50_000, "1h"},
		call{"long", "claude-opus-5", "2026-10-12T09:10:00Z", 2, 52_000, 0, 52_000, "5m"},
	))
	bySession := map[string]collected.CacheRebuild{}
	for _, rb := range c.Rebuilds {
		bySession[rb.SessionID] = rb
	}
	// 50,000 × ($10 − $0.50) / 1M.
	if rb := bySession["short"]; rb.Cause != collected.RebuildIdle || rb.TTL != "5m" || rb.ExtraUSD.String() != "0.475" {
		t.Fatalf("%+v", rb)
	}
	if rb := bySession["long"]; rb.Cause != collected.RebuildOther || rb.TTL != "1h" {
		t.Fatalf("%+v", rb)
	}
}

// A cache write with no recorded lifetime is priced at the one-hour rate, the
// cost row's high estimate, and its cache taken to last five minutes.
func TestCacheRebuildUnknownLifetime(t *testing.T) {
	c := CacheRebuilds(rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 50_000, 0, 50_000, ""},
		call{"s", "claude-opus-5", "2026-10-12T09:10:00Z", 2, 50_000, 0, 50_000, ""},
	))
	// 50,000 × ($10 − $0.50) / 1M.
	if len(c.Rebuilds) != 1 || c.Rebuilds[0].Cause != collected.RebuildIdle || c.Rebuilds[0].ExtraUSD.String() != "0.475" {
		t.Fatalf("%+v", c.Rebuilds)
	}
}

// Only what the call wrote to the cache is priced at the write rate; input
// sent after the last cache breakpoint is priced as input.
func TestCacheRebuildInputPastTheWrite(t *testing.T) {
	c := CacheRebuilds(rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"s", "claude-opus-5", "2026-10-12T11:00:00Z", 2, 100_000, 0, 60_000, "1h"},
	))
	// 60,000 × ($10 − $0.50) / 1M + 40,000 × ($5 − $0.50) / 1M.
	if len(c.Rebuilds) != 1 || c.Rebuilds[0].ExtraUSD.String() != "0.75" {
		t.Fatalf("%+v", c.Rebuilds)
	}
}

// A call over a long-context threshold is priced at that tier, as the cost row
// prices it.
func TestCacheRebuildLongContextTier(t *testing.T) {
	r := rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 250_000, 0, 250_000, "1h"},
		call{"s", "claude-opus-5", "2026-10-12T11:00:00Z", 2, 250_000, 0, 250_000, "1h"},
	)
	r.Activity.APICost.Models["opus"].Rate.InputTiers = []collected.RateTier{{AboveInputTokens: 200_000, USDPerMillion: collected.TokenPrices{Input: usdPrice("10"), CacheRead: usdPrice("1"), CacheWrite5m: usdPrice("12.5"), CacheWrite1h: usdPrice("20"), Output: usdPrice("37.5")}}}
	c := CacheRebuilds(r)
	// 250,000 × ($20 − $1) / 1M.
	if len(c.Rebuilds) != 1 || c.Rebuilds[0].ExtraUSD.String() != "4.75" {
		t.Fatalf("%+v", c.Rebuilds)
	}
}

// A resumed session can carry on in a new file, so calls are ordered by time
// rather than by line.
func TestCacheRebuildsAcrossFiles(t *testing.T) {
	r := rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 10, 100_000, 0, 100_000, "1h"},
		call{"s", "claude-opus-5", "2026-10-12T09:05:00Z", 11, 101_000, 100_000, 1_000, "1h"},
		call{"s", "claude-opus-5", "2026-10-12T12:00:00Z", 1, 101_000, 0, 101_000, "1h"},
	)
	r.Usage[2].Ref.Path = "resumed"
	c := CacheRebuilds(r)
	if len(c.Rebuilds) != 1 || c.Rebuilds[0].UsageID != r.Usage[2].ID || c.Rebuilds[0].Cause != collected.RebuildIdle || c.Rebuilds[0].IdleMinutes != 175 {
		t.Fatalf("%+v", c.Rebuilds)
	}
}

// A call that writes to both caches is priced as the cost row's high estimate
// prices it, each part at its own rate.
func TestCacheRebuildMixedLifetimes(t *testing.T) {
	r := rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"s", "claude-opus-5", "2026-10-12T11:00:00Z", 2, 100_000, 0, 100_000, "1h"},
	)
	r.Usage[1].Native = json.RawMessage(`{"cache_creation":{"ephemeral_5m_input_tokens":90000,"ephemeral_1h_input_tokens":10000}}`)
	c := CacheRebuilds(r)
	// 90,000 × $6.25 / 1M + 10,000 × $10 / 1M − 100,000 × $0.50 / 1M.
	if len(c.Rebuilds) != 1 || c.Rebuilds[0].Cause != collected.RebuildIdle || c.Rebuilds[0].ExtraUSD.String() != "0.6125" {
		t.Fatalf("%+v", c.Rebuilds)
	}
}

// A call sending much less than the one before, as after compacting, did not
// miss the cache: what it left out was never asked for.
func TestCacheRebuildIgnoresSmallerContext(t *testing.T) {
	c := CacheRebuilds(rebuildReport(
		call{"s", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"s", "claude-opus-5", "2026-10-12T11:00:00Z", 2, 30_000, 0, 30_000, "1h"},
	))
	if len(c.Rebuilds) != 0 {
		t.Fatalf("%+v", c.Rebuilds)
	}
}

// A rebuild the cost rows could not price, or whose model has no rate, is still
// listed but costs nothing avoidable.
func TestCacheRebuildUnpriced(t *testing.T) {
	r := rebuildReport(
		call{"a", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"a", "claude-opus-5", "2026-10-12T11:00:00Z", 2, 100_000, 0, 100_000, "1h"},
		call{"b", "claude-unknown-9", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"b", "claude-unknown-9", "2026-10-12T12:00:00Z", 2, 100_000, 0, 100_000, "1h"},
	)
	r.Activity.APICost.Rows[1].Status = "unpriced"
	c := CacheRebuilds(r)
	if len(c.Rebuilds) != 2 || c.Rebuilds[0].ExtraUSD != nil || c.Rebuilds[1].ExtraUSD != nil || c.AvoidableHighUSD.String() != "0" {
		t.Fatalf("%+v avoidable %s", c.Rebuilds, c.AvoidableHighUSD)
	}
}

// Rebuilds are listed in time order across sessions.
func TestCacheRebuildsInTimeOrder(t *testing.T) {
	c := CacheRebuilds(rebuildReport(
		call{"a", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"a", "claude-opus-5", "2026-10-12T14:00:00Z", 2, 100_000, 0, 100_000, "1h"},
		call{"b", "claude-opus-5", "2026-10-12T09:00:00Z", 1, 100_000, 0, 100_000, "1h"},
		call{"b", "claude-opus-5", "2026-10-12T12:00:00Z", 2, 100_000, 0, 100_000, "1h"},
	))
	if len(c.Rebuilds) != 2 || c.Rebuilds[0].SessionID != "b" || c.Rebuilds[1].SessionID != "a" {
		t.Fatalf("%+v", c.Rebuilds)
	}
}
