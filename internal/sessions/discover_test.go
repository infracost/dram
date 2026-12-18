package sessions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/fsutil"
)

// Siblings come before their descendants, so equal copies keep the same owner.
func TestDiscoveryPreservesReferenceTieOrder(t *testing.T) {
	root := fsutil.Absolute(t.TempDir())
	base := filepath.Join(root, "projects")
	for _, p := range []string{"a/child/nested.jsonl", "a/top.jsonl", "b/top.jsonl"} {
		path := filepath.Join(base, p)
		_ = os.MkdirAll(filepath.Dir(path), 0700)
		_ = os.WriteFile(path, []byte("{}\n"), 0600)
	}
	_, files := Discover(map[string][]string{"claude": {root}})
	pos := map[string]int{}
	for i, f := range files {
		relative, _ := filepath.Rel(base, f.Path)
		pos[filepath.ToSlash(relative)] = i
	}
	nested, okNested := pos["a/child/nested.jsonl"]
	sibling, okSibling := pos["b/top.jsonl"]
	if !okNested || !okSibling {
		t.Fatalf("missing discovered files: %v", pos)
	}
	if nested < sibling {
		t.Fatal("descendant visited before sibling; duplicate usage attribution changes")
	}
}

func TestDiscoveryFindsOnlyCopilotEventLogs(t *testing.T) {
	root := fsutil.Absolute(t.TempDir())
	events := filepath.Join(root, "session-state", "s", "events.jsonl")
	for _, path := range []string{
		events,
		filepath.Join(root, "session-state", "s", "other.jsonl"),
		filepath.Join(root, "sessions", "s", "events.jsonl"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, files := Discover(map[string][]string{"copilot": {root}})
	if len(files) != 1 || files[0].Path != events {
		t.Fatalf("want only %s, got %+v", events, files)
	}
}
