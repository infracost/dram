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
		pos[relative] = i
	}
	if pos["a/child/nested.jsonl"] < pos["b/top.jsonl"] {
		t.Fatal("descendant visited before sibling; duplicate usage attribution changes")
	}
}
