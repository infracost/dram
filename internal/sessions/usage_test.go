package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
)

const testMarker = "DRAM_ANALYSIS_TEST"

var usageTranscripts = map[string]struct {
	source string
	lines  []string
}{
	"claude": {"claude", []string{
		`{"type":"user","uuid":"u1","sessionId":"first","timestamp":"2026-10-01T10:00:00Z","message":{"role":"user","content":"what does \"usage\" mean, and \"model\"?"}}`,
		`{"type":"assistant","uuid":"a1","sessionId":"first","timestamp":"2026-10-01T10:00:01Z","message":{"id":"m1","role":"assistant","model":"claude-haiku-4-5","content":[{"type":"text","text":"é"}],"usage":{"input_tokens":10,"cache_creation_input_tokens":4,"cache_creation":{"ephemeral_1h_input_tokens":4},"output_tokens":1}}}`,
		`{"type":"assistant","uuid":"a2","sessionId":"first","timestamp":"2026-10-01T10:00:02Z","message":{"id":"m1","role":"assistant","model":"claude-haiku-4-5","content":[],"usage":{"input_tokens":10,"output_tokens":9}}}`,
		`not json "usage"`,
		`{"type":"assistant","uuid":"a3","sessionId":"first","timestamp":"2026-10-01T10:00:03Z","message":{"id":"m1","role":"assistant","content":[],"usage":{"input_tokens":10,"output_tokens":3}}}`,
		`{"type":"assistant","uuid":"a4","sessionId":"first","timestamp":"2026-10-01T10:00:04Z","message":{"id":"m2","role":"assistant","content":[],"usage":{"input_tokens":20,"output_tokens":3}}}`,
		`{"type":"system","sessionId":"second","timestamp":"2026-10-01T10:00:05Z"}`,
	}},
	"codex requests": {"codex", []string{
		`{"type":"session_meta","timestamp":"2026-10-01T10:00:00Z","payload":{"id":"own","cwd":"/w"}}`,
		`{"type":"session_meta","timestamp":"2026-10-01T10:00:00Z","payload":{"id":"parent","cwd":"/w"}}`,
		`{"type":"turn_context","timestamp":"2026-10-01T10:00:01Z","payload":{"model":"gpt-5","turn_id":"t1"}}`,
		`{"type":"token_usage_record","timestamp":"2026-10-01T10:00:02Z","payload":{"response_id":"r1","usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110}}}`,
		`{"type":"token_usage_record","timestamp":"2026-10-01T10:00:03Z","payload":{"usage":{"input_tokens":7,"output_tokens":1,"total_tokens":8}}}`,
	}},
	"codex counters": {"codex", []string{
		`{"type":"session_meta","timestamp":"2026-10-01T10:00:00Z","payload":{"id":"own","forked_from_id":"parent"}}`,
		`{"type":"turn_context","timestamp":"2026-10-01T10:00:01Z","payload":{"model":"gpt-5","turn_id":"t1"}}`,
		`{"type":"event_msg","timestamp":"2026-10-01T10:00:02Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"total_tokens":100},"last_token_usage":{"input_tokens":40,"total_tokens":40}}}}`,
		`{"type":"event_msg","timestamp":"2026-10-01T10:00:03Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":150,"total_tokens":150}}}}`,
		`{"type":"event_msg","timestamp":"2026-10-01T10:00:04Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":30,"total_tokens":30}}}}`,
	}},
}

// usageFile writes a transcript's text to path; mtime tells one write from
// another.
func usageFile(t *testing.T, path, source, text string, mtime int64) SourceFile {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return SourceFile{Source: source, Path: path, Size: int64(len(text)), Mtime: mtime}
}

// readUsage reads the file from saved, returning what it saved last after
// passing it through JSON.
func readUsage(t *testing.T, file SourceFile, saved *UsageLog) (Record, bool, *UsageLog) {
	t.Helper()
	rec, selfCall, err := ReadUsage(context.Background(), file, testMarker, saved, func(log *UsageLog) {
		b, err := json.Marshal(log)
		if err != nil {
			t.Fatal(err)
		}
		saved = &UsageLog{}
		if err := json.Unmarshal(b, saved); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return rec, selfCall, saved
}

// wantParsed checks rec has the usage and identity a full parse gives.
func wantParsed(t *testing.T, file SourceFile, text string, rec Record) {
	t.Helper()
	full, err := Parse(strings.NewReader(text), file.Path, file.Source, file.Size)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*Record{&full, &rec} {
		for i := range r.Usage {
			r.Usage[i].Ref = &collected.Ref{Path: r.Usage[i].Ref.Path, Line: r.Usage[i].Ref.Line}
		}
	}
	if !reflect.DeepEqual(full.Usage, rec.Usage) {
		t.Fatalf("usage at %d bytes:\n got %s\nwant %s", len(text), collected.Encode(rec.Usage), collected.Encode(full.Usage))
	}
	if full.Meta.SessionID != rec.Meta.SessionID || full.Meta.SourceSessionID != rec.Meta.SourceSessionID {
		t.Fatalf("session at %d bytes: got %q, want %q", len(text), rec.Meta.SessionID, full.Meta.SessionID)
	}
}

func TestReadUsageMatchesParseHoweverTheFileGrows(t *testing.T) {
	for name, tt := range usageTranscripts {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "s.jsonl")
			whole := strings.Join(tt.lines, "\n") + "\n"
			for cut := range len(whole) {
				file := usageFile(t, path, tt.source, whole[:cut], 1)
				rec, _, saved := readUsage(t, file, nil)
				wantParsed(t, file, whole[:cut], rec)
				file = usageFile(t, path, tt.source, whole, 2)
				rec, _, saved = readUsage(t, file, saved)
				wantParsed(t, file, whole, rec)
				rec, _, _ = readUsage(t, file, saved)
				wantParsed(t, file, whole, rec)
			}
		})
	}
}

func TestReadUsageStartsOverWhenTheFileWasRewritten(t *testing.T) {
	tt := usageTranscripts["claude"]
	path := filepath.Join(t.TempDir(), "s.jsonl")
	whole := strings.Join(tt.lines, "\n") + "\n"
	_, _, saved := readUsage(t, usageFile(t, path, tt.source, whole, 1), nil)
	for name, text := range map[string]string{
		"shorter":   strings.Join(tt.lines[:2], "\n") + "\n",
		"same size": strings.Replace(whole, `"input_tokens":20`, `"input_tokens":99`, 1),
		"longer":    strings.Join(tt.lines[4:], "\n") + "\n" + whole,
	} {
		t.Run(name, func(t *testing.T) {
			file := usageFile(t, path, tt.source, text, 2)
			rec, _, _ := readUsage(t, file, saved)
			wantParsed(t, file, text, rec)
		})
	}
}

func TestReadUsageKeepsProgressWhenStopped(t *testing.T) {
	defer func(n int64) { usageCheckpoint = n }(usageCheckpoint)
	usageCheckpoint = 1
	tt := usageTranscripts["claude"]
	whole := strings.Join(tt.lines, "\n") + "\n"
	file := usageFile(t, filepath.Join(t.TempDir(), "s.jsonl"), tt.source, whole, 1)
	ctx, stop := context.WithCancel(context.Background())
	var saved *UsageLog
	if _, _, err := ReadUsage(ctx, file, testMarker, nil, func(log *UsageLog) {
		b, _ := json.Marshal(log)
		saved = &UsageLog{}
		_ = json.Unmarshal(b, saved)
		if log.Line == 3 {
			stop()
		}
	}); err == nil {
		t.Fatal("a stopped read succeeded")
	}
	if saved == nil || saved.Line != 3 {
		t.Fatalf("saved %+v", saved)
	}
	rec, _, _ := readUsage(t, file, saved)
	wantParsed(t, file, whole, rec)
}

func TestReadUsageFindsSelfCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	prompt := func(text string) string {
		return `{"type":"user","uuid":"u","sessionId":"s","message":{"role":"user","content":"` + text + `"}}` + "\n"
	}
	for text, want := range map[string]bool{testMarker + " review": true, "why is " + testMarker + " here": false} {
		file := usageFile(t, path, "claude", prompt(text), 1)
		_, got, saved := readUsage(t, file, nil)
		_, again, _ := readUsage(t, file, saved)
		if got != want || again != want {
			t.Errorf("%q: self call %v then %v, want %v", text, got, again, want)
		}
	}
}

func TestReadUsageCountsUsageItCannotSave(t *testing.T) {
	defer func(n int64) { usageCheckpoint, hashTail = n, tailHash }(usageCheckpoint)
	usageCheckpoint = 1
	hashTail = func(*os.File, int64) (string, error) { return "", errors.New("read failed") }
	tt := usageTranscripts["claude"]
	whole := strings.Join(tt.lines, "\n") + "\n"
	file := usageFile(t, filepath.Join(t.TempDir(), "s.jsonl"), tt.source, whole, 1)
	rec, _, saved := readUsage(t, file, nil)
	wantParsed(t, file, whole, rec)
	if saved != nil {
		t.Fatalf("saved %+v", saved)
	}
}
