package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
)

func TestLoadFilesKeepsFileOrderAndStopsOnCancel(t *testing.T) {
	files := []sessions.SourceFile{}
	for i := range 64 {
		files = append(files, sessions.SourceFile{Path: fmt.Sprintf("/history/%02d.jsonl", i), Size: int64(i)})
	}
	load := func(f sessions.SourceFile) loadedFile {
		time.Sleep(time.Duration(63-f.Size) * 20 * time.Microsecond)
		return loadedFile{file: f, key: f.Path}
	}
	got, err := loadFiles(context.Background(), files, load)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range got {
		if l.key != files[i].Path {
			t.Fatalf("result %d is %s, want %s", i, l.key, files[i].Path)
		}
	}
	var calls atomic.Int32
	counted := func(f sessions.SourceFile) loadedFile { calls.Add(1); return load(f) }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := loadFiles(ctx, files, counted); err == nil || calls.Load() != 0 {
		t.Fatalf("a cancelled context loaded %d files: %v", calls.Load(), err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	if _, err := loadFiles(ctx, files, func(f sessions.SourceFile) loadedFile { cancel(); return counted(f) }); err == nil || int(calls.Load()) > runtime.GOMAXPROCS(0) {
		t.Fatalf("loaded %d files after canceling: %v", calls.Load(), err)
	}
}

func historyFixture(t *testing.T, sessionsCount int) (config.RunConfig, string) {
	t.Helper()
	base := tempDir(t)
	work := filepath.Join(base, "work")
	root := filepath.Join(base, "history")
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range sessionsCount {
		f, err := os.Create(filepath.Join(root, "sessions", fmt.Sprintf("rollout-%02d.jsonl", i)))
		if err != nil {
			t.Fatal(err)
		}
		day := fmt.Sprintf("2026-09-%02dT10:00:00Z", 1+i%25)
		enc := json.NewEncoder(f)
		for _, row := range []M{
			{"type": "session_meta", "timestamp": day, "payload": M{"id": fmt.Sprintf("s%02d", i), "cwd": work}},
			{"type": "response_item", "timestamp": day, "payload": M{"type": "message", "role": "user", "content": []any{M{"text": fmt.Sprintf("Fix the failing test in module %d and compare the benchmark", i)}}}},
			{"type": "response_item", "timestamp": day, "payload": M{"type": "message", "role": "assistant", "content": []any{M{"text": "Tests passed after the fix."}}}},
			{"type": "token_usage_record", "timestamp": day, "payload": M{"response_id": fmt.Sprintf("r%02d", i%7), "usage": M{"input_tokens": 100 + i, "output_tokens": 10, "total_tokens": 110 + i}}},
		} {
			if err := enc.Encode(row); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	cfg := testConfig(map[string][]string{"codex": {root}})
	cfg.Workspace, cfg.Start, cfg.End = work, stamp("2026-09-01T00:00:00Z"), stamp("2026-09-30T00:00:00Z")
	return cfg, base
}

func collectedJSON(t *testing.T, c *pass) string {
	t.Helper()
	b, err := json.Marshal([]any{c.activity, c.events, c.usage})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParallelCollectionMatchesSequential(t *testing.T) {
	cfg, base := historyFixture(t, 40)
	previous := runtime.GOMAXPROCS(1)
	sequential, err := collect(context.Background(), cfg, parseCache{dir: filepath.Join(base, "cache-sequential")})
	runtime.GOMAXPROCS(max(previous, 4))
	defer runtime.GOMAXPROCS(previous)
	if err != nil {
		t.Fatal(err)
	}
	want := collectedJSON(t, sequential)
	cache := filepath.Join(base, "cache-parallel")
	for _, pass := range []string{"parsed", "cached"} {
		parallel, err := collect(context.Background(), cfg, parseCache{dir: cache})
		if err != nil {
			t.Fatal(err)
		}
		if d := parallel.activity.Diagnostics; pass == "cached" {
			if d.CacheHits != 40 || d.ParsedFiles != 0 {
				t.Fatalf("cached pass: %+v", d)
			}
			d.CacheHits, d.ParsedFiles = 0, 40
		}
		if got := collectedJSON(t, parallel); got != want {
			t.Fatalf("%s parallel collection differs from sequential", pass)
		}
	}
}

func writeRollout(t *testing.T, root, work, name, day string, mtime time.Time) {
	t.Helper()
	path := filepath.Join(root, "sessions", name+".jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for _, row := range []M{
		{"type": "session_meta", "timestamp": day, "payload": M{"id": name, "cwd": work}},
		{"type": "response_item", "timestamp": day, "payload": M{"type": "message", "role": "user", "content": []any{M{"text": "Work on " + name}}}},
		{"type": "token_usage_record", "timestamp": day, "payload": M{"response_id": name, "usage": M{"input_tokens": 100, "output_tokens": 10, "total_tokens": 110}}},
	} {
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionSkipsFilesLastWrittenBeforeTheWindow(t *testing.T) {
	base := tempDir(t)
	work, root := filepath.Join(base, "work"), filepath.Join(base, "history")
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	writeRollout(t, root, work, "touched-recently", "2026-06-15T10:00:00Z", time.Now())
	writeRollout(t, root, work, "within-a-month", "2026-05-20T10:00:00Z", at("2026-05-20T10:00:05Z"))
	writeRollout(t, root, work, "written-late", "2026-05-15T10:00:00Z", at("2026-05-10T10:00:00Z"))
	writeRollout(t, root, work, "months-before", "2026-01-01T10:00:00Z", at("2026-01-01T10:00:05Z"))
	for _, tc := range []struct {
		name       string
		days       int
		start, end string
		sessionIDs []string
		skipped    int
	}{
		{"window from the latest record", 31, "", "", []string{"touched-recently", "within-a-month", "written-late"}, 1},
		{"explicit start", 7, "2026-05-15T05:00:00Z", "2026-06-30T00:00:00Z", []string{"touched-recently", "within-a-month", "written-late"}, 1},
		{"explicit end", 3, "", "2026-01-02T00:00:00Z", []string{"months-before"}, 0},
	} {
		cfg := testConfig(map[string][]string{"codex": {root}})
		cfg.Workspace, cfg.Days = work, tc.days
		if tc.start != "" {
			cfg.Start = stamp(tc.start)
		}
		if tc.end != "" {
			cfg.End = stamp(tc.end)
		}
		c, err := collect(context.Background(), cfg, parseCache{})
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, s := range c.activity.Sessions {
			got = append(got, s.Meta.SourceSessionID)
		}
		slices.Sort(got)
		slices.Sort(tc.sessionIDs)
		if fmt.Sprint(got) != fmt.Sprint(tc.sessionIDs) || c.activity.Diagnostics.SkippedOldFiles != tc.skipped {
			t.Errorf("%s: sessions %v skipped %d, want %v skipped %d", tc.name, got, c.activity.Diagnostics.SkippedOldFiles, tc.sessionIDs, tc.skipped)
		}
	}
}

func TestTheWindowStartMovingWithinADayKeepsTheSameWork(t *testing.T) {
	base := tempDir(t)
	work, root := filepath.Join(base, "work"), filepath.Join(base, "history")
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(root, "sessions", "rollout-boundary.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	message := func(at, role, text string) M {
		return M{"type": "response_item", "timestamp": at, "payload": M{"type": "message", "role": role, "content": []any{M{"text": text}}}}
	}
	for _, row := range []M{
		{"type": "session_meta", "timestamp": "2026-09-03T05:00:00Z", "payload": M{"id": "boundary", "cwd": work}},
		message("2026-09-03T05:00:00Z", "user", "Fix the failing upload test before lunch"),
		message("2026-09-03T05:10:00Z", "assistant", "The upload test passes now."),
		message("2026-09-03T15:00:00Z", "user", "Now compare the benchmark against main"),
		message("2026-09-03T15:10:00Z", "assistant", "The benchmark is within noise."),
		message("2026-09-08T09:00:00Z", "user", "Write up the release notes for the upload fix"),
		message("2026-09-08T09:10:00Z", "assistant", "Release notes written."),
	} {
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	ids := func(end string) []string {
		t.Helper()
		cfg := testConfig(map[string][]string{"codex": {root}})
		cfg.Workspace, cfg.End = work, stamp(end)
		c, err := collect(context.Background(), cfg, parseCache{})
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, w := range c.report().Activity.Sessions {
			for _, rec := range w.WorkRecords {
				out = append(out, rec.ID)
			}
		}
		return out
	}
	// Seven days back from these ends starts the window at 08:00 and 20:00
	// on 3 September, either side of that day's second request.
	morning, evening := ids("2026-09-10T08:00:00Z"), ids("2026-09-10T20:00:00Z")
	if len(morning) != 3 || fmt.Sprint(morning) != fmt.Sprint(evening) {
		t.Fatalf("work records changed with the window start's time of day: %v vs %v", morning, evening)
	}
}

func TestASessionWithRecordsBeforeTheWindowIsMarked(t *testing.T) {
	base := tempDir(t)
	work, root := filepath.Join(base, "work"), filepath.Join(base, "history")
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(root, "sessions", "rollout-early.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	message := func(at, role, text string) M {
		return M{"type": "response_item", "timestamp": at, "payload": M{"type": "message", "role": role, "content": []any{M{"text": text}}}}
	}
	for _, row := range []M{
		{"type": "session_meta", "timestamp": "2026-09-03T05:00:00Z", "payload": M{"id": "early", "cwd": work}},
		message("2026-09-03T05:00:00Z", "user", "Fix the failing upload test before lunch"),
		message("2026-09-03T05:10:00Z", "assistant", "The upload test passes now."),
		message("2026-09-08T09:00:00Z", "user", "Write up the release notes for the upload fix"),
		message("2026-09-08T09:10:00Z", "assistant", "Release notes written."),
	} {
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		start, end    string
		before, after bool
	}{
		{"2026-09-01T00:00:00Z", "2026-09-10T00:00:00Z", false, false},
		{"2026-09-05T00:00:00Z", "2026-09-10T00:00:00Z", true, false},
		{"2026-09-01T00:00:00Z", "2026-09-05T00:00:00Z", false, true},
	} {
		cfg := testConfig(map[string][]string{"codex": {root}})
		cfg.Workspace, cfg.Start, cfg.End = work, stamp(tc.start), stamp(tc.end)
		c, err := collect(context.Background(), cfg, parseCache{})
		if err != nil {
			t.Fatal(err)
		}
		if s := c.activity.Sessions; len(s) != 1 || s[0].StartsBeforeWindow != tc.before || s[0].EndsAfterWindow != tc.after {
			t.Errorf("window %s to %s: %+v, want before %v after %v", tc.start, tc.end, s, tc.before, tc.after)
		} else if want := stamp("2026-09-03T05:00:00Z"); !s[0].Started.Equal(want) {
			t.Errorf("window %s to %s: started %s, want %s: the window does not clip the start", tc.start, tc.end, s[0].Started, want)
		}
	}
}

func TestASessionThatCopiedAnothersRecordsIsMarked(t *testing.T) {
	base := tempDir(t)
	work, root := filepath.Join(base, "work"), filepath.Join(base, "history")
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	message := func(at, role, text string) M {
		return M{"type": "response_item", "timestamp": at, "payload": M{"type": "message", "role": role, "content": []any{M{"text": text}}}}
	}
	copied := []M{
		message("2026-09-03T05:00:00Z", "user", "Fix the failing upload test before lunch"),
		message("2026-09-03T05:10:00Z", "assistant", "The upload test passes now."),
	}
	for _, f := range []struct {
		id   string
		rows []M
	}{
		{"original", copied},
		{"resumed", append(slices.Clone(copied), message("2026-09-03T06:00:00Z", "user", "Now write up the release notes"))},
	} {
		file, err := os.Create(filepath.Join(root, "sessions", "rollout-"+f.id+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(file)
		for _, row := range append([]M{{"type": "session_meta", "timestamp": "2026-09-03T05:00:00Z", "payload": M{"id": f.id, "cwd": work}}}, f.rows...) {
			if err := enc.Encode(row); err != nil {
				t.Fatal(err)
			}
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	cfg := testConfig(map[string][]string{"codex": {root}})
	cfg.Workspace, cfg.Start, cfg.End = work, stamp("2026-09-01T00:00:00Z"), stamp("2026-09-10T00:00:00Z")
	c, err := collect(context.Background(), cfg, parseCache{})
	if err != nil {
		t.Fatal(err)
	}
	marked := 0
	for _, s := range c.activity.Sessions {
		if s.SharesRecords {
			marked++
		}
		// The resumed copy starts when its copied records do.
		if want := stamp("2026-09-03T05:00:00Z"); !s.Started.Equal(want) {
			t.Errorf("%s started %s, want %s", s.Meta.SessionID, s.Started, want)
		}
	}
	if len(c.activity.Sessions) != 2 || marked != 1 {
		t.Fatalf("%d sessions, %d marked as sharing records; want 2 and 1", len(c.activity.Sessions), marked)
	}
}

func TestCollectionStopsWhenCancelledAfterBuildingTasks(t *testing.T) {
	cfg, _ := historyFixture(t, 3)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	saved := collectStage
	defer func() { collectStage = saved }()
	collectStage = func(stage string) {
		if stage == "tasks" {
			cancel()
		}
	}
	if _, err := collect(ctx, cfg, parseCache{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("collection carried on after cancellation: %v", err)
	}
}
