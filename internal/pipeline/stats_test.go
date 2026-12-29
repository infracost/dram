package pipeline

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/testutil"
)

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStatsPricesUsageSinceADate(t *testing.T) {
	base := t.TempDir()
	claude, codex := filepath.Join(base, "claude"), filepath.Join(base, "codex")
	project := filepath.Join(claude, "projects", "p")
	inSession := func(id, line string) string {
		return strings.Replace(line, `"sessionId":"s"`, `"sessionId":"`+id+`"`, 1)
	}
	writeLines(t, filepath.Join(project, "old.jsonl"),
		inSession("old", claudeUsageLine("before", "2026-09-28T10:00:00Z", 1000)),
		inSession("old", claudeUsageLine("after", "2026-10-02T10:00:00Z", 1000)),
		inSession("old", strings.Replace(claudeUsageLine("mystery", "2026-10-02T11:00:00Z", 1000), "claude-haiku-4-5", "claude-mystery-1", 1)),
	)
	writeLines(t, filepath.Join(project, "live.jsonl"), inSession("live", claudeUsageLine("live", "2026-10-03T10:00:00Z", 50000)))
	writeLines(t, filepath.Join(project, "live", "subagents", "agent-a.jsonl"), inSession("live", claudeUsageLine("helper", "2026-10-03T10:05:00Z", 50000)))
	writeLines(t, filepath.Join(project, "renamed.jsonl"), inSession("live", claudeUsageLine("moved", "2026-10-03T10:10:00Z", 50000)))
	if err := os.MkdirAll(filepath.Join(codex, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeRollout(t, codex, base, "rollout-1", "2026-10-04T10:00:00Z", time.Now())

	since, _ := time.Parse(time.RFC3339, "2026-10-01T00:00:00Z")
	end, _ := time.Parse(time.RFC3339, "2026-10-31T00:00:00Z")
	cache := filepath.Join(base, "cache")
	config := testConfig(map[string][]string{"claude": {claude}, "codex": {codex}})
	s, err := stats(context.Background(), config, since, end, parseCache{dir: cache, readOnly: true}, filepath.Join(base, "usage"))
	if err != nil {
		t.Fatal(err)
	}
	// Subagents count with their session, as does a file whose path doesn't
	// name it.
	if s.BySource["claude"].Sessions != 2 || s.BySource["codex"].Sessions != 1 || s.Sessions != 3 {
		t.Fatalf("sessions: %+v", s.BySource)
	}
	if _, ok := s.BySource["copilot"]; !ok {
		t.Fatalf("an agent with no usage is still listed: %+v", s.BySource)
	}
	// The Codex fixture records no model, so its usage is unpriced.
	if s.UnpricedRecords != 2 || s.BySource["claude"].UnpricedRecords != 1 {
		t.Fatalf("unpriced: %+v", s)
	}
	if s.LowUSD.IsZero() || !s.Window.Start.Equal(testutil.At("2026-10-01T00:00:00+00:00")) {
		t.Fatalf("totals: %s, window %+v", s.LowUSD, s.Window)
	}

	since, _ = time.Parse(time.RFC3339, "2026-09-01T00:00:00Z")
	wider, err := stats(context.Background(), config, since, end, parseCache{dir: cache, readOnly: true}, filepath.Join(base, "usage"))
	if err != nil {
		t.Fatal(err)
	}
	if wider.BySource["claude"].LowUSD.Equal(s.BySource["claude"].LowUSD) {
		t.Fatalf("a wider window adds the earlier record: %s", wider.BySource["claude"].LowUSD)
	}
	config.ExcludeSessions = []string{"old"}
	if saved, err := stats(context.Background(), config, since, end, parseCache{dir: cache, readOnly: true}, filepath.Join(base, "usage")); err != nil || saved.BySource["claude"].Sessions != 1 {
		t.Fatalf("the exclude_sessions setting: %+v, %v", saved, err)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("stats wrote the parse cache: %v", err)
	}
}

// TestStatsReportsCatalogAge uses t.Setenv, so it does not run in parallel.
func TestStatsReportsCatalogAge(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	t.Cleanup(down.Close)
	now := time.Now().UTC()
	tests := []struct {
		name     string
		endpoint string
		age      time.Duration
		seed     bool
		want     *collected.StatsCatalog
	}{
		{"2 days old is not stale", down.URL, 48 * time.Hour, true, &collected.StatsCatalog{}},
		{"past 3 days is stale", down.URL, 80 * time.Hour, true, &collected.StatsCatalog{Stale: true}},
		{"offline never reports stale", "off", 120 * time.Hour, true, &collected.StatsCatalog{}},
		{"no cache omits the catalog", down.URL, 0, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(catalog.EnvVar, tt.endpoint)
			base := t.TempDir()
			claude := filepath.Join(base, "claude")
			writeLines(t, filepath.Join(claude, "projects", "p", "s.jsonl"), claudeUsageLine("a", now.Add(-time.Hour).Format(time.RFC3339), 1000))
			state := filepath.Join(base, "state")
			takenAt := now.Add(-tt.age).Truncate(time.Second)
			if tt.seed {
				catalogtest.SeedAt(t, state, takenAt)
			}
			s, err := New(state).Stats(context.Background(), testConfig(map[string][]string{"claude": {claude}}), now.Add(-24*time.Hour), time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			var out struct {
				Catalog *struct {
					TakenAt *time.Time `json:"taken_at"`
					Stale   *bool      `json:"stale"`
				} `json:"catalog"`
				CatalogUnavailable bool `json:"catalog_unavailable"`
			}
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			if tt.want == nil {
				if out.Catalog != nil || !out.CatalogUnavailable {
					t.Fatalf("json %s", b)
				}
				return
			}
			if out.Catalog == nil || out.Catalog.TakenAt == nil || out.Catalog.Stale == nil || !out.Catalog.TakenAt.Equal(takenAt) || *out.Catalog.Stale != tt.want.Stale {
				t.Fatalf("json %s", b)
			}
			// A stale cache with the endpoint down still prices the usage.
			if s.HighUSD.IsZero() || s.UnpricedRecords != 0 {
				t.Fatalf("not priced: %+v", s)
			}
		})
	}
}

func TestStatsPrunesUsageNotReadLately(t *testing.T) {
	t.Setenv(catalog.EnvVar, "off")
	base := t.TempDir()
	claude := filepath.Join(base, "claude")
	now := time.Now().UTC()
	writeLines(t, filepath.Join(claude, "projects", "p", "s.jsonl"), claudeUsageLine("a", now.Add(-time.Hour).Format(time.RFC3339), 1000))
	d := New(filepath.Join(base, "state"))
	read := func() {
		t.Helper()
		if _, err := d.Stats(context.Background(), testConfig(map[string][]string{"claude": {claude}}), now.Add(-24*time.Hour), time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	read()
	entries, err := os.ReadDir(d.usageCacheDir())
	if err != nil || len(entries) != 1 {
		t.Fatalf("saved %v, %v", entries, err)
	}
	inUse, unused := filepath.Join(d.usageCacheDir(), entries[0].Name()), filepath.Join(d.usageCacheDir(), "deleted.json")
	writeLines(t, unused, "{}")
	old := now.Add(-usageWindow - time.Hour)
	for _, path := range []string{inUse, unused} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if _, err := os.Stat(unused); !os.IsNotExist(err) {
		t.Fatalf("an unused entry was kept: %v", err)
	}
	if _, err := os.Stat(inUse); err != nil {
		t.Fatalf("an entry in use was removed: %v", err)
	}
}
