package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	s, err := stats(context.Background(), config, since, end, parseCache{dir: cache, readOnly: true})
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
	wider, err := stats(context.Background(), config, since, end, parseCache{dir: cache, readOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if wider.BySource["claude"].LowUSD.Equal(s.BySource["claude"].LowUSD) {
		t.Fatalf("a wider window adds the earlier record: %s", wider.BySource["claude"].LowUSD)
	}
	config.ExcludeSessions = []string{"old"}
	if saved, err := stats(context.Background(), config, since, end, parseCache{dir: cache, readOnly: true}); err != nil || saved.BySource["claude"].Sessions != 1 {
		t.Fatalf("the exclude_sessions setting: %+v, %v", saved, err)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("stats wrote the parse cache: %v", err)
	}
}
