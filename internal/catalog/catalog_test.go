package catalog

import (
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/infracost/dram/internal/testutil"
)

// fixture is the test catalog, the one catalogtest gives other packages.
func fixture(t *testing.T) *Catalog {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("catalogtest", "testdata", CacheFile))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustLookup(t *testing.T, c *Catalog, name string) string {
	t.Helper()
	m, ok := c.Lookup(name)
	if !ok {
		t.Fatalf("%s not in catalog", name)
	}
	return m.ID
}

func TestLookupNormalizesAgentModelNames(t *testing.T) {
	c := fixture(t)
	cases := []struct{ name, want string }{
		{"claude-opus-5-5", "anthropic:claude-opus-5-5"},
		{"claude-sonnet-5-5", "anthropic:claude-sonnet-5-5"},
		{"claude-opus-5", "anthropic:claude-opus-5"},
		{"claude-opus-5[1m]", "anthropic:claude-opus-5"},
		{"claude-sonnet-5-20260514", "anthropic:claude-sonnet-5"},
		{"claude-haiku-4-5-20251001", "anthropic:claude-haiku-4-5"},
		{"claude-opus-4-1-20250805", "anthropic:claude-opus-4-1"},
		{"claude-3-5-haiku-20241022", "anthropic:claude-3.5-haiku"},
		{"claude-3-5-sonnet-20241022", "anthropic:claude-3.5-sonnet-v2"},
		{"claude-3-7-sonnet", "anthropic:claude-3.7-sonnet"},
		{"anthropic:claude-opus-5-5", "anthropic:claude-opus-5-5"},
		{"anthropic/claude-sonnet-4.5", "anthropic:claude-sonnet-4-5"},
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", "anthropic:claude-sonnet-4-5"},
		{"claude-3-5-sonnet@20240620", "anthropic:claude-3.5-sonnet"},
		{"opus5", "anthropic:claude-opus-5"},
		{"haiku45", "anthropic:claude-haiku-4-5"},
		{"gpt-5.6-sol", "openai:gpt-5.6-sol"},
		{"gpt-5.6", "openai:gpt-5.6-sol"},
		{"openai:gpt-6-astra", "openai:gpt-6-astra"},
		{"openai/gpt-5.4-mini", "openai:gpt-5.4-mini"},
		{"gpt-5.4-mini", "openai:gpt-5.4-mini"},
		{"gpt-5.4", "openai:gpt-5.4"},
		{"gpt-5.3-codex", "openai:gpt-5.3-codex"},
		{"gpt-4o-2024-11-20", "openai:gpt-4o"},
		{"gpt-4o-mini-2024-07-18", "openai:gpt-4o-mini"},
		{"claude-sonnet-4.5", "anthropic:claude-sonnet-4-5"},
		{"claude-opus-4.6", "anthropic:claude-opus-4-6"},
		{"claude-haiku-4.5", "anthropic:claude-haiku-4-5"},
		{"gemini-2.5-pro", "google:gemini-2.5-pro"},
		{"grok-code-fast-1", "xai:grok-build-0.1"},
		{"GPT-5.6 Sol", "openai:gpt-5.6-sol"},
		{" Claude-Opus-5-5 ", "anthropic:claude-opus-5-5"},
	}
	for _, tc := range cases {
		m, ok := c.Lookup(tc.name)
		if !ok || m.ID != tc.want {
			t.Errorf("Lookup(%q) = %q, %v; want %q", tc.name, m.ID, ok, tc.want)
		}
	}
}

func TestLookupLeavesUnknownModelsUnknown(t *testing.T) {
	c := fixture(t)
	for _, name := range []string{"", "unknown", "<synthetic>", "m", "gpt-daybreak-blue-latest", "gpt-5.6-sol-mini", "gpt-5.4-nano-preview", "claude-opus-9", "opus", "gpt-5.1-codex-max"} {
		if m, ok := c.Lookup(name); ok {
			t.Errorf("Lookup(%q) = %q; want unknown", name, m.ID)
		}
		if m, _ := c.Lookup(name); c.Premium(name) || c.ContextWindow(name) != 0 || m.LineupTier != "" {
			t.Errorf("%q has metadata; want none", name)
		}
	}
}

func TestPremiumIsAnUpperTierAtTheInputFloor(t *testing.T) {
	c := fixture(t)
	for name, want := range map[string]bool{
		"claude-opus-5-5":                true,
		"claude-opus-5-5[1m]":            true,
		"claude-opus-5-5-20261001":       true,
		"anthropic.claude-opus-5-5-v1:0": true,
		"anthropic/claude-opus-5.5":      true,
		"claude-opus-5":                  true,
		"claude-opus-4-8":                true,
		"gpt-5.6-sol":                    true,
		"gpt-5.6":                        true,
		"claude-fable-5":                 true,
		"gpt-6-astra":                    true,
		"claude-mythos-5":                false,
		"gpt-5.5-pro":                    false,
		"claude-opus-4-6":                false,
		"claude-opus-4-1-20250805":       false,
		"minimax-m2.1":                   false,
		"devstral-2":                     false,
		"kimi-k2.6":                      false,
		"glm-4.6":                        false,
		"gpt-5":                          false,
		"claude-sonnet-5":                false,
		"claude-haiku-4-5":               false,
		"gpt-daybreak-blue-latest":       false,
	} {
		if got := c.Premium(name); got != want {
			m, _ := c.Lookup(name)
			t.Errorf("Premium(%q) = %v (tier %q); want %v", name, got, m.LineupTier, want)
		}
	}
	ids := c.premiumIDs()
	for _, id := range ids {
		m, _ := c.Lookup(id)
		if m.LineupTier != "premium" && m.LineupTier != "top" {
			t.Errorf("%s in cohort with tier %q", id, m.LineupTier)
		}
	}
	floor, _ := new(big.Rat).SetString(premiumMinInputUSDPerMillion)
	for _, m := range c.Models {
		in, ok := new(big.Rat).SetString(m.Prices.Input)
		if c.Premium(m.ID) && (!ok || in.Cmp(floor) < 0) {
			t.Errorf("%s is premium at $%s input", m.ID, m.Prices.Input)
		}
	}
	for _, name := range []string{"claude-fable-5", "claude-opus-5", "claude-opus-4-8", "gpt-6-astra", "gpt-5.6-sol", "claude-opus-5-5"} {
		if !slices.Contains(ids, mustLookup(t, c, name)) {
			t.Errorf("%s missing from the cohort", name)
		}
	}
	if len(c.PremiumDigest()) != 12 {
		t.Fatal("digest length")
	}
}

func TestDatedNamesNeedACatalogReason(t *testing.T) {
	c := fixture(t)
	cases := []struct{ name, want string }{
		{"gpt-4o-2024-11-20", "openai:gpt-4o"},
		{"gpt-4o-2099-01-01", ""},
		{"gpt-4o-2024-08-06", ""},
		{"claude-haiku-4-5-20251001", "anthropic:claude-haiku-4-5"},
		{"claude-haiku-4-5-20250101", ""},
		{"claude-sonnet-5-20260514", "anthropic:claude-sonnet-5"},
		{"claude-sonnet-5-2026-05-14", "anthropic:claude-sonnet-5"},
		{"claude-sonnet-5-20991231", ""},
		{"claude-sonnet-5-20261231", ""},
		{"claude-sonnet-5-20261399", ""},
		{"claude-sonnet-5-19990101", ""},
		{"claude-3-5-sonnet@20240620", "anthropic:claude-3.5-sonnet"},
		{"claude-3-5-sonnet@20240101", ""},
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", "anthropic:claude-sonnet-4-5"},
		{"us.anthropic.claude-sonnet-4-5-20250101-v1:0", ""},
	}
	for _, tc := range cases {
		m, ok := c.Lookup(tc.name)
		if tc.want == "" && ok {
			t.Errorf("Lookup(%q) = %q; want unknown", tc.name, m.ID)
		}
		if tc.want != "" && m.ID != tc.want {
			t.Errorf("Lookup(%q) = %q; want %q", tc.name, m.ID, tc.want)
		}
	}
}

func TestBuildRejectsBadPrices(t *testing.T) {
	ok := Prices{Input: "1", Output: "2"}
	c := (&Catalog{TakenAt: testutil.At("2027-01-01T00:00:00Z"), Models: []Model{
		{ID: "x:nan", Prices: Prices{Input: "NaN", Output: "2"}},
		{ID: "x:neg", Prices: Prices{Input: "1", Output: "-2"}},
		{ID: "x:text", Prices: Prices{Input: "1", Output: "2", CachedInput: "free"}},
		{ID: "x:inf", Prices: Prices{Input: "Inf", Output: "2"}},
		{ID: "x:good", Prices: ok},
		{ID: "x:badtier", Prices: ok, Tiers: []Tier{{AboveInputTokens: 1000, Prices: Prices{Input: "x", Output: "2"}}}},
		{ID: "x:zerotier", Prices: ok, Tiers: []Tier{{AboveInputTokens: 0, Prices: ok}}},
	}}).build()
	for _, id := range []string{"x:nan", "x:neg", "x:text", "x:inf"} {
		if m, _ := c.Lookup(id); m.Prices != (Prices{}) {
			t.Errorf("%s kept invalid prices %+v", id, m.Prices)
		}
	}
	if m, _ := c.Lookup("x:good"); m.Prices != ok {
		t.Errorf("good prices dropped: %+v", m.Prices)
	}
	for _, id := range []string{"x:badtier", "x:zerotier"} {
		if m, _ := c.Lookup(id); !m.TiersUnknown || m.Tiers != nil || m.Prices != ok {
			t.Errorf("%s: a bad tier must mark tiers unknown: %+v", id, m)
		}
	}
}

func TestContextWindow(t *testing.T) {
	c := fixture(t)
	for name, want := range map[string]int64{
		"claude-opus-5-5":           1000000,
		"claude-haiku-4-5-20251001": 200000,
		"claude-sonnet-4-5[1m]":     1000000,
		"claude-sonnet-4-5":         200000,
		"gpt-5.6-sol":               1050000,
	} {
		if got := c.ContextWindow(name); got != want {
			t.Errorf("ContextWindow(%q) = %d; want %d", name, got, want)
		}
	}
}

func TestFixtureCarriesWhatPricingNeeds(t *testing.T) {
	c := fixture(t)
	if len(c.Date()) != 10 || c.Hash() == "" || c.Source == "" {
		t.Fatalf("fixture metadata incomplete: %q %q", c.Date(), c.Source)
	}
	m, ok := c.Lookup("claude-opus-5-5")
	if !ok || m.Prices.Input == "" || m.Prices.Output == "" || m.Prices.CacheWrite5m == "" || m.Prices.CacheWrite1h == "" || m.Prices.CachedInput == "" {
		t.Fatalf("claude-opus-5-5 prices incomplete: %+v", m.Prices)
	}
	sol, _ := c.Lookup("gpt-5.6-sol")
	if len(sol.Tiers) != 1 || sol.Tiers[0].AboveInputTokens != 272000 || sol.Tiers[0].Prices.Output == sol.Prices.Output {
		t.Fatalf("gpt-5.6-sol long-context tier missing: %+v", sol.Tiers)
	}
	if sol.Offering == nil || sol.Offering.Channel != "direct" {
		t.Fatalf("gpt-5.6-sol offering: %+v", sol.Offering)
	}
}
