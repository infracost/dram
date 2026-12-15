package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/sessions"
)

func claudeUsageLine(id, at string, input int) string {
	return fmt.Sprintf(`{"type":"assistant","uuid":"a-%s","sessionId":"s","timestamp":"%s","message":{"id":"%s","role":"assistant","model":"claude-haiku-4-5","content":[{"type":"text","text":"working"}],"usage":{"input_tokens":%d,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":5}}}`, id, at, id, input)
}

// A parse cached under one catalog serves another, and the samples take the
// windows of the catalog in use.
func TestParseCacheIsReusedUnderADifferentCatalog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	if err := os.WriteFile(path, []byte(claudeUsageLine("m", "2026-09-02T00:01:00Z", 100000)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	file := sessions.SourceFile{Source: "claude", Path: path, Size: info.Size(), Mtime: info.ModTime().UnixNano()}
	fixture := catalogtest.Catalog(t)
	wider := *fixture
	wider.Models = slices.Clone(fixture.Models)
	for i := range wider.Models {
		wider.Models[i].ContextWindow *= 2
	}
	limit := func(l loadedFile) int64 {
		for _, e := range l.session.Events {
			if e.ContextSignal != nil {
				return *e.ContextSignal.ContextLimit
			}
		}
		return 0
	}
	first := loadFile(file, "", parseCache{dir: dir}, fixture)
	second := loadFile(file, "", parseCache{dir: dir}, &wider)
	if !first.parsed || !second.cacheHit || limit(first) != 200000 || limit(second) != 400000 {
		t.Fatalf("first parsed %v limit %d; second cache hit %v limit %d", first.parsed, limit(first), second.cacheHit, limit(second))
	}
}

// A session that only ran a built-in command, such as a script polling
// /usage, leaves no event, so it is counted by command and place.
func TestSessionsThatOnlyRanABuiltInCommandAreCounted(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "projects", "p")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	poll := func(id, at string) string {
		return strings.Join([]string{
			fmt.Sprintf(`{"type":"user","uuid":"%s-c","sessionId":"%s","cwd":%q,"timestamp":%q,"message":{"role":"user","content":"<command-name>/usage</command-name>"}}`, id, id, base, at),
			fmt.Sprintf(`{"type":"user","uuid":"%s-o","sessionId":"%s","cwd":%q,"timestamp":%q,"message":{"role":"user","content":"<local-command-stdout>42%%</local-command-stdout>"}}`, id, id, base, at),
		}, "\n") + "\n"
	}
	for i, at := range []string{"2026-09-02T00:00:00Z", "2026-09-03T00:00:00Z", "2026-09-04T00:00:00Z", "2026-08-01T00:00:00Z"} {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("u%d.jsonl", i)), []byte(poll(fmt.Sprintf("u%d", i), at)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := testConfig(map[string][]string{"claude": {base}})
	cfg.Start, cfg.End = stamp("2026-09-01T00:00:00Z"), stamp("2026-09-08T00:00:00Z")
	c, err := collect(context.Background(), cfg, parseCache{})
	if err != nil {
		t.Fatal(err)
	}
	got := c.report().Activity.CommandOnly
	if len(got) != 1 || got[0].Command != "/usage" || got[0].Sessions != 3 || got[0].Cwd != base || !got[0].Last.Equal(stamp("2026-09-04T00:00:00Z")) || got[0].Days["2026-09-04"] == 0 {
		t.Fatalf("command only %+v", got)
	}
}
