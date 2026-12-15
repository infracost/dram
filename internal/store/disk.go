package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

// Dir is the directory under a state directory that holds saved runs.
const Dir = "runs"

// LatestName is the pointer file naming the newest saved run.
const LatestName = "latest.json"

// Latest is runs/latest.json: which run report reads.
type Latest struct {
	SchemaVersion int    `json:"schema_version"`
	Run           string `json:"run"`
}

// NewID is a run id that sorts by time and cannot collide with another run
// started in the same second.
func NewID(at time.Time) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return at.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b)
}

// Save writes a run and points latest at it. Only the newest run is ever
// written again, by an amend that replaces what a model proposed for it;
// runs before it are never rewritten. It numbers the run first, so an amend
// renumbers what it changed.
func Save(state string, r *Run) error {
	Number(r)
	dir := filepath.Join(state, Dir)
	if err := fsutil.AtomicJSON(filepath.Join(dir, r.ID+".json"), r); err != nil {
		return err
	}
	return fsutil.AtomicJSON(filepath.Join(dir, LatestName), Latest{SchemaVersion: SchemaVersion, Run: r.ID})
}

// Load reads one saved run by id. An id is a file name in runs/, never a
// path, so it cannot read a file outside the state directory.
func Load(state, id string) (*Run, error) {
	if id == "" || id != filepath.Base(id) || id == ".." {
		return nil, fmt.Errorf("%q is not a run id", id)
	}
	r := &Run{}
	if err := fsutil.ReadJSON(filepath.Join(state, Dir, id+".json"), r); err != nil {
		return nil, err
	}
	if err := CheckSchema("The saved run", r.SchemaVersion, "run it again"); err != nil {
		return nil, err
	}
	return r, nil
}

// LoadLatest reads the newest saved run, reporting os.ErrNotExist when no
// run has been saved.
func LoadLatest(state string) (*Run, error) {
	var l Latest
	if err := fsutil.ReadJSON(filepath.Join(state, Dir, LatestName), &l); err != nil {
		return nil, err
	}
	if l.Run == "" {
		return nil, os.ErrNotExist
	}
	return Load(state, l.Run)
}

// IDs are the saved run ids, newest last.
func IDs(state string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(state, Dir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == LatestName || filepath.Ext(name) != ".json" {
			continue
		}
		out = append(out, name[:len(name)-len(".json")])
	}
	sort.Strings(out)
	return out, nil
}

// Keep is how many runs are kept; older ones are removed after a save.
const Keep = 30

// Prune removes all but the newest Keep runs.
func Prune(state string) error {
	ids, err := IDs(state)
	if err != nil {
		return err
	}
	if len(ids) <= Keep {
		return nil
	}
	for _, id := range ids[:len(ids)-Keep] {
		if err := os.Remove(filepath.Join(state, Dir, id+".json")); err != nil {
			return fmt.Errorf("removing run %s: %w", id, err)
		}
	}
	return nil
}
