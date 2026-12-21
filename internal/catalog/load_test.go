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

func TestLoadIfStale(t *testing.T) {
	t0 := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	stamped := func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, StampFile))
		return err == nil
	}
	// seed caches a catalog taken at t0.
	seed := func(t *testing.T, dir string) {
		t.Helper()
		s, _ := fakeCostDev(t, nil)
		load(context.Background(), dir, options{BaseURL: s.URL, Now: func() time.Time { return t0 }})
	}
	tests := []struct {
		name string
		run  func(t *testing.T, dir string)
	}{
		{"a fresh cache makes no request", func(t *testing.T, dir string) {
			seed(t, dir)
			s, calls := fakeCostDev(t, nil)
			load(context.Background(), dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0.Add(time.Hour) }})
			if calls.Load() != 0 {
				t.Fatalf("%d requests", calls.Load())
			}
		}},
		{"a stale cache fetches once, then not again", func(t *testing.T, dir string) {
			seed(t, dir)
			s, calls := fakeCostDev(t, nil)
			o := options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0.Add(25 * time.Hour) }}
			if c := load(context.Background(), dir, o); c.Origin() != originNetwork {
				t.Fatalf("origin %q", c.Origin())
			}
			before := calls.Load()
			if c := load(context.Background(), dir, o); c.Origin() != OriginCache || calls.Load() != before {
				t.Fatalf("origin %q, %d new requests", c.Origin(), calls.Load()-before)
			}
		}},
		{"a missing cache fetches", func(t *testing.T, dir string) {
			s, calls := fakeCostDev(t, nil)
			if c := load(context.Background(), dir, options{BaseURL: s.URL, IfStale: true}); c.Origin() != originNetwork || calls.Load() == 0 {
				t.Fatalf("origin %q", c.Origin())
			}
		}},
		{"a failing server leaves the stale cache in use and writes the stamp", func(t *testing.T, dir string) {
			seed(t, dir)
			var fail atomic.Bool
			fail.Store(true)
			s, _ := fakeCostDev(t, &fail)
			c := load(context.Background(), dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0.Add(48 * time.Hour) }})
			if c.Origin() != OriginCache || !stamped(dir) {
				t.Fatalf("origin %q, stamped %v", c.Origin(), stamped(dir))
			}
		}},
		{"a server that hangs past the timeout writes the stamp", func(t *testing.T, dir string) {
			seed(t, dir)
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
			c := load(ctx, dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0.Add(48 * time.Hour) }})
			if c.Origin() != OriginCache || !stamped(dir) {
				t.Fatalf("origin %q, stamped %v", c.Origin(), stamped(dir))
			}
		}},
		{"a cancelled caller writes no stamp", func(t *testing.T, dir string) {
			seed(t, dir)
			s, _ := fakeCostDev(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			c := load(ctx, dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0.Add(48 * time.Hour) }})
			if c.Origin() != OriginCache || stamped(dir) {
				t.Fatalf("origin %q, stamped %v", c.Origin(), stamped(dir))
			}
		}},
		{"tiers left unknown keep a cache with every tier known", func(t *testing.T, dir string) {
			seed(t, dir)
			// Other base prices, so the fetch cannot reuse the cached tiers.
			c := readCache(filepath.Join(dir, CacheFile))
			for i := range c.Models {
				if c.Models[i].ID == "openai:gpt-9" {
					c.Models[i].Prices.Input = "0.5"
				}
			}
			writeCache(filepath.Join(dir, CacheFile), c)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/v1/models/") {
					http.Error(w, "nope", http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(listBody))
			}))
			defer s.Close()
			got := load(context.Background(), dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0.Add(48 * time.Hour) }})
			if gpt, _ := got.Lookup("gpt-9"); got.Origin() != OriginCache || gpt.TiersUnknown || !stamped(dir) {
				t.Fatalf("origin %q, %+v, stamped %v", got.Origin(), gpt, stamped(dir))
			}
		}},
		{"tiers left unknown write the stamp", func(t *testing.T, dir string) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/v1/models/") {
					http.Error(w, "nope", http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(listBody))
			}))
			defer s.Close()
			c := load(context.Background(), dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0 }})
			if !c.TiersUnknown() || !stamped(dir) {
				t.Fatalf("tiers unknown %v, stamped %v", c.TiersUnknown(), stamped(dir))
			}
		}},
		{"the stamp holds off a fetch for an hour", func(t *testing.T, dir string) {
			seed(t, dir)
			writeStamp(filepath.Join(dir, StampFile), t0.Add(48*time.Hour))
			s, calls := fakeCostDev(t, nil)
			now := t0.Add(48*time.Hour + 59*time.Minute)
			o := options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return now }}
			if c := load(context.Background(), dir, o); c.Origin() != OriginCache || calls.Load() != 0 {
				t.Fatalf("origin %q after %d requests", c.Origin(), calls.Load())
			}
			now = t0.Add(49 * time.Hour)
			if c := load(context.Background(), dir, o); c.Origin() != originNetwork {
				t.Fatalf("an expired stamp must not block a fetch: origin %q", c.Origin())
			}
		}},
		{"a stamp in the future does not block a fetch", func(t *testing.T, dir string) {
			seed(t, dir)
			writeStamp(filepath.Join(dir, StampFile), t0.Add(72*time.Hour))
			s, _ := fakeCostDev(t, nil)
			if c := load(context.Background(), dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0.Add(48 * time.Hour) }}); c.Origin() != originNetwork {
				t.Fatalf("origin %q", c.Origin())
			}
		}},
		{"a successful fetch deletes the stamp", func(t *testing.T, dir string) {
			writeStamp(filepath.Join(dir, StampFile), t0.Add(-2*time.Hour))
			s, _ := fakeCostDev(t, nil)
			load(context.Background(), dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0 }})
			if stamped(dir) {
				t.Fatal("stamp kept")
			}
		}},
		{"Always fetches inside the backoff", func(t *testing.T, dir string) {
			seed(t, dir)
			now := t0.Add(48 * time.Hour)
			writeStamp(filepath.Join(dir, StampFile), now)
			s, _ := fakeCostDev(t, nil)
			if c := load(context.Background(), dir, options{BaseURL: s.URL, Now: func() time.Time { return now }}); c.Origin() != originNetwork {
				t.Fatalf("origin %q", c.Origin())
			}
		}},
		{"a corrupt stamp does not block a fetch", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, StampFile), []byte("junk"), 0o600); err != nil {
				t.Fatal(err)
			}
			s, _ := fakeCostDev(t, nil)
			if c := load(context.Background(), dir, options{BaseURL: s.URL, IfStale: true, Now: func() time.Time { return t0 }}); c.Origin() != originNetwork {
				t.Fatalf("origin %q", c.Origin())
			}
		}},
		{"Always writes no stamp after a failure", func(t *testing.T, dir string) {
			var fail atomic.Bool
			fail.Store(true)
			s, _ := fakeCostDev(t, &fail)
			load(context.Background(), dir, options{BaseURL: s.URL, Now: func() time.Time { return t0 }})
			if stamped(dir) {
				t.Fatal("stamp written")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t, t.TempDir())
		})
	}
}

func TestInitIfStaleOfflineWritesNoStamp(t *testing.T) {
	t.Setenv(EnvVar, "off")
	dir := t.TempDir()
	if c := Init(context.Background(), dir, IfStale); c.Origin() != OriginUnavailable {
		t.Fatalf("origin %q", c.Origin())
	}
	if _, err := os.Stat(filepath.Join(dir, StampFile)); !os.IsNotExist(err) {
		t.Fatalf("stamp written: %v", err)
	}
}

func TestStaleAndCached(t *testing.T) {
	now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		age  time.Duration
		want bool
	}{{48 * time.Hour, false}, {72 * time.Hour, false}, {73 * time.Hour, true}, {-time.Hour, false}} {
		if got := (&Catalog{TakenAt: now.Add(-tt.age)}).Stale(now); got != tt.want {
			t.Errorf("age %s: stale %v", tt.age, got)
		}
	}
	if (&Catalog{}).Stale(now) {
		t.Error("a catalog with no TakenAt must not be stale")
	}
	dir := t.TempDir()
	if Cached(dir) != nil {
		t.Fatal("no cache must read as nil")
	}
	s, _ := fakeCostDev(t, nil)
	load(context.Background(), dir, options{BaseURL: s.URL})
	if c := Cached(dir); c == nil || c.Origin() != OriginCache {
		t.Fatal("cache not read")
	}
}
