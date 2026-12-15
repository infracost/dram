package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/infracost/dram/internal/testutil"
)

const listBody = `{"data_version":{"git_commit":"abc"},"items":[
{"id":"anthropic:claude-opus-9","lineup_tier":"premium","context_window":2000000,"aliases":["claude-opus-9-20270101"],
 "prices":{"input_tokens_per_1000000":"6","output_tokens_per_1000000":"30","cached_input_tokens_per_1000000":"0.6","cache_write_5m_tokens_per_1000000":"7.5","cache_write_1h_tokens_per_1000000":"12"},
 "selected_offering":{"channel":"direct","service_mode":"realtime","region":"global","currency":"USD","price_book_id":"pb_opus9"}},
{"id":"openai:gpt-9","lineup_tier":"mid","context_window":1000000,
 "prices":{"input_tokens_per_1000000":"1","output_tokens_per_1000000":"4"},
 "selected_offering":{"channel":"direct","service_mode":"realtime","region":"global","currency":"USD","price_book_id":"pb_gpt9","has_usage_based_tiers":true}},
{"id":"openai:gpt-9-eu","prices":{"input_tokens_per_1000000":"9","output_tokens_per_1000000":"9"},
 "selected_offering":{"channel":"direct","service_mode":"realtime","region":"eu","currency":"EUR"}}
]}`

const detailBody = `{"all_price_books":[
{"id":"pb_gpt9_bedrock","components":[]},
{"id":"pb_gpt9","components":[
 {"dimension":"input_tokens","price":"1","tiers":{"basis_dimension":"input_tokens","ranges":[{"lte":272000,"price":"1"},{"gt":272000,"price":"2"}]}},
 {"dimension":"output_tokens","price":"4","tiers":{"basis_dimension":"input_tokens","ranges":[{"lte":272000,"price":"4"},{"gt":272000,"price":"6"}]}}
]}]}`

func fakeCostDev(t *testing.T, fail *atomic.Bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail != nil && fail.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch {
		case r.URL.Path == "/v1/models" && r.URL.Query().Get("lifecycle") == "all":
			_, _ = w.Write([]byte(listBody))
		case r.URL.Path == "/v1/models/openai:gpt-9":
			_, _ = w.Write([]byte(detailBody))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s, &calls
}

func TestFetchParsesPricesTiersAndOfferings(t *testing.T) {
	s, _ := fakeCostDev(t, nil)
	now := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	r, err := Fetch(context.Background(), s.Client(), s.URL, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := r.Catalog
	if !c.TakenAt.Equal(testutil.At("2027-01-02T03:04:05Z")) || c.Date() != "2027-01-02" || c.DataVersion["git_commit"] != "abc" || c.Origin() != originNetwork {
		t.Fatalf("metadata: %+v", c)
	}
	opus, ok := c.Lookup("claude-opus-9-20270101")
	if !ok || opus.Prices.CacheWrite1h != "12" || opus.Prices.CachedInput != "0.6" || !c.Premium("claude-opus-9") || c.ContextWindow("claude-opus-9") != 2000000 {
		t.Fatalf("opus: %+v", opus)
	}
	gpt, _ := c.Lookup("gpt-9")
	if len(gpt.Tiers) != 1 || gpt.Tiers[0].AboveInputTokens != 272000 || gpt.Tiers[0].Prices.Input != "2" || gpt.Tiers[0].Prices.Output != "6" {
		t.Fatalf("tiers: %+v", gpt.Tiers)
	}
	eu, ok := c.Lookup("gpt-9-eu")
	if !ok || eu.Prices != (Prices{}) || eu.Offering != nil {
		t.Fatalf("a non-standard offering must not supply prices: %+v", eu)
	}
}

func TestFetchKeepsTheListWhenATierDetailFails(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/models/") {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(listBody))
	}))
	defer s.Close()
	r, err := Fetch(context.Background(), s.Client(), s.URL, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	gpt, _ := r.Catalog.Lookup("gpt-9")
	if !gpt.TiersUnknown || gpt.Tiers != nil || len(r.Warnings) != 1 {
		t.Fatalf("tiers must be unknown, not flat: %+v %v", gpt, r.Warnings)
	}
	if opus, _ := r.Catalog.Lookup("claude-opus-9"); opus.Prices.Input != "6" {
		t.Fatal("list result lost")
	}
	previous := &Catalog{Models: []Model{{ID: "openai:gpt-9", Prices: gpt.Prices, Offering: gpt.Offering, Tiers: []Tier{{AboveInputTokens: 272000, Prices: Prices{Input: "2", Output: "6"}}}}}}
	r, err = Fetch(context.Background(), s.Client(), s.URL, time.Now(), previous)
	if err != nil {
		t.Fatal(err)
	}
	if gpt, _ = r.Catalog.Lookup("gpt-9"); gpt.TiersUnknown || len(gpt.Tiers) != 1 || gpt.Tiers[0].Prices.Input != "2" {
		t.Fatalf("tiers from the previous catalog for the same price book: %+v", gpt)
	}
	repriced := &Catalog{Models: []Model{{ID: "openai:gpt-9", Prices: Prices{Input: "0.5", Output: "4"}, Offering: gpt.Offering, Tiers: previous.Models[0].Tiers}}}
	r, err = Fetch(context.Background(), s.Client(), s.URL, time.Now(), repriced)
	if err != nil {
		t.Fatal(err)
	}
	if gpt, _ = r.Catalog.Lookup("gpt-9"); !gpt.TiersUnknown {
		t.Fatalf("tiers from a catalog with other base prices must not be reused: %+v", gpt)
	}
}

func TestLoadKeepsTieredModelsPricedWhenATierDetailFails(t *testing.T) {
	var failDetail atomic.Bool
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch {
		case r.URL.Path == "/v1/models":
			_, _ = w.Write([]byte(listBody))
		case r.URL.Path == "/v1/models/openai:gpt-9" && !failDetail.Load():
			_, _ = w.Write([]byte(detailBody))
		default:
			http.Error(w, "nope", http.StatusInternalServerError)
		}
	}))
	defer s.Close()
	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	o := options{BaseURL: s.URL, Now: func() time.Time { return now }}
	load(context.Background(), dir, o)

	failDetail.Store(true)
	now = now.Add(25 * time.Hour)
	c := load(context.Background(), dir, o)
	if gpt, _ := c.Lookup("gpt-9"); c.Origin() != originNetwork || gpt.TiersUnknown || len(gpt.Tiers) != 1 {
		t.Fatalf("tiers from the stale cache: origin %q, %+v", c.Origin(), gpt)
	}

	empty := t.TempDir()
	c = load(context.Background(), empty, o)
	if gpt, _ := c.Lookup("gpt-9"); !gpt.TiersUnknown {
		t.Fatalf("no earlier catalog has gpt-9, so its tiers are unknown: %+v", gpt)
	}
	// With nothing cached before, it is cached, so commands that never fetch
	// still have prices.
	if offline := load(context.Background(), empty, options{}); len(offline.Models) == 0 {
		t.Fatal("a fresh install with one tier unknown must still cache its prices")
	}
	before := calls.Load()
	load(context.Background(), empty, o)
	if calls.Load() == before {
		t.Fatal("the next run must ask cost.dev again")
	}
}

func TestFetchWarnsOnUnparseableTier(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/models/") {
			_, _ = w.Write([]byte(`{"all_price_books":[{"id":"pb_gpt9","components":[{"dimension":"input_tokens","price":"1","tiers":{"basis_dimension":"output_tokens","ranges":[]}}]}]}`))
			return
		}
		_, _ = w.Write([]byte(listBody))
	}))
	defer s.Close()
	r, err := Fetch(context.Background(), s.Client(), s.URL, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if gpt, _ := r.Catalog.Lookup("gpt-9"); !gpt.TiersUnknown || len(r.Warnings) == 0 {
		t.Fatalf("unparseable tier: %+v %v", gpt, r.Warnings)
	}
}

func TestLoadFetchesThenServesCacheForADay(t *testing.T) {
	s, calls := fakeCostDev(t, nil)
	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	o := options{BaseURL: s.URL, Now: func() time.Time { return now }}
	c := load(context.Background(), dir, o)
	if c.Origin() != originNetwork || calls.Load() != 2 {
		t.Fatalf("origin %q after %d calls", c.Origin(), calls.Load())
	}
	if _, err := os.Stat(filepath.Join(dir, CacheFile)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(23 * time.Hour)
	c = load(context.Background(), dir, o)
	if c.Origin() != OriginCache || calls.Load() != 2 {
		t.Fatalf("fresh cache not used: origin %q after %d calls", c.Origin(), calls.Load())
	}
	if _, ok := c.Lookup("claude-opus-9"); !ok {
		t.Fatal("cache lost models")
	}
	now = now.Add(2 * time.Hour)
	c = load(context.Background(), dir, o)
	if c.Origin() != originNetwork || calls.Load() != 4 {
		t.Fatalf("stale cache not refreshed: origin %q after %d calls", c.Origin(), calls.Load())
	}
}

func TestLoadFallsBackToStaleCacheThenNothing(t *testing.T) {
	var fail atomic.Bool
	s, _ := fakeCostDev(t, &fail)
	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	o := options{BaseURL: s.URL, Now: func() time.Time { return now }}
	if c := load(context.Background(), dir, o); c.Origin() != originNetwork {
		t.Fatalf("origin %q", c.Origin())
	}
	fail.Store(true)
	now = now.Add(72 * time.Hour)
	c := load(context.Background(), dir, o)
	if _, ok := c.Lookup("claude-opus-9"); c.Origin() != OriginCache || !ok {
		t.Fatalf("stale cache not used when cost.dev is down: %q", c.Origin())
	}
	if c := load(context.Background(), t.TempDir(), o); c.Origin() != OriginUnavailable || len(c.Models) != 0 {
		t.Fatalf("no cache and no network should leave the catalog empty, got %q", c.Origin())
	}
	if err := os.WriteFile(filepath.Join(dir, CacheFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := load(context.Background(), dir, o); c.Origin() != OriginUnavailable {
		t.Fatalf("a corrupt cache should count as no cache, got %q", c.Origin())
	}
}

func TestLoadTimesOut(t *testing.T) {
	block := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer s.Close()
	defer close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	c := load(ctx, t.TempDir(), options{BaseURL: s.URL})
	if c.Origin() != OriginUnavailable || time.Since(start) > timeout {
		t.Fatalf("origin %q after %s", c.Origin(), time.Since(start))
	}
}

func TestLoadOfflineNeverCallsTheNetwork(t *testing.T) {
	s, calls := fakeCostDev(t, nil)
	t.Setenv(EnvVar, "off")
	if c := load(context.Background(), t.TempDir(), optionsFromEnv()); c.Origin() != OriginUnavailable || calls.Load() != 0 {
		t.Fatalf("origin %q after %d calls", c.Origin(), calls.Load())
	}
	t.Setenv(EnvVar, s.URL)
	if c := load(context.Background(), t.TempDir(), optionsFromEnv()); c.Origin() != originNetwork {
		t.Fatalf("override URL not used: %q", c.Origin())
	}
	t.Setenv(EnvVar, "")
	if optionsFromEnv().BaseURL != DefaultBaseURL {
		t.Fatal("default endpoint")
	}
}

func TestEncodeRoundTrips(t *testing.T) {
	c := fixture(t)
	b, err := c.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if back.Hash() != c.Hash() {
		t.Fatal("hash changed across encode and decode")
	}
}

func TestLoadWithoutAnEndpointUsesACacheOfAnyAge(t *testing.T) {
	s, calls := fakeCostDev(t, nil)
	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	load(context.Background(), dir, options{BaseURL: s.URL, Now: func() time.Time { return now }})
	before := calls.Load()
	later := now.Add(90 * 24 * time.Hour)
	c := load(context.Background(), dir, options{Now: func() time.Time { return later }})
	if c.Origin() != OriginCache || calls.Load() != before {
		t.Fatalf("origin %q, %d new requests", c.Origin(), calls.Load()-before)
	}
}

func TestLoadRefreshesACacheTakenInTheFuture(t *testing.T) {
	s, calls := fakeCostDev(t, nil)
	dir := t.TempDir()
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	o := options{BaseURL: s.URL, Now: func() time.Time { return now }}
	load(context.Background(), dir, o)
	before := calls.Load()
	now = now.Add(-time.Hour)
	if c := load(context.Background(), dir, o); c.Origin() != originNetwork || calls.Load() == before {
		t.Fatalf("a cache taken in the future must not count as fresh: origin %q", c.Origin())
	}
}
