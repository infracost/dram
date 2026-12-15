package registry

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
)

// Fetched records one pack a project fetched, as the pin asked for it. It is
// what tells a fetched tree from one somebody committed by hand.
type Fetched struct {
	ID   string `json:"id"`
	Repo string `json:"repo"`
	// From is the repository the files were taken from, which an index may
	// point elsewhere than the pin. It is what the allow-list is checked on.
	From   string `json:"from,omitempty"`
	Ref    string `json:"ref,omitempty"`
	SHA    string `json:"sha,omitempty"`
	Digest string `json:"digest"`
}

// FetchedName is the record of what a fetch took for one project.
const FetchedName = "fetched.json"

// fetchedPath is where that record lives: under the state directory, keyed
// by the project it describes, never in the project itself.
func fetchedPath(state, dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Clean(abs))))
	return filepath.Join(state, "projects", key, FetchedName)
}

// loadFetched reads what the last fetch recorded, by pack id. A project that
// has never fetched here has none, which is not an error.
func loadFetched(state, dir string) (map[string]Fetched, error) {
	var got []Fetched
	err := fsutil.ReadJSON(fetchedPath(state, dir), &got)
	if os.IsNotExist(err) {
		return map[string]Fetched{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", FetchedName, err)
	}
	out := make(map[string]Fetched, len(got))
	for _, f := range got {
		out[f.ID] = f
	}
	return out, nil
}

// saveFetched writes the record for everything a fetch just took.
func saveFetched(state, dir string, got []Fetched) error {
	sort.Slice(got, func(i, j int) bool { return got[i].ID < got[j].ID })
	at := fetchedPath(state, dir)
	if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
		return err
	}
	return fsutil.AtomicJSON(at, got)
}

// checkFetched refuses a tree this CLI did not fetch for this pin. A pack
// carries prompt text, so a tree committed to a repository must not just load.
func checkFetched(f Fetched, ok bool, p pack.ProjectPack, at string) error {
	run := "run " + installHint
	switch {
	// From empty means a record this build cannot vouch for, which is what
	// an upgrade from before the record moved under the state directory has.
	case !ok, f.From == "":
		return fmt.Errorf("%s pins %s, but it was not fetched here; %s", pack.ProjectName, p.ID, run)
	case f.Repo != p.Repo || f.Ref != p.Ref:
		return fmt.Errorf("%s pins %s from %s, but %s was fetched; %s", pack.ProjectName, p.ID, pinAt(p.Repo, p.Ref), pinAt(f.Repo, f.Ref), run)
	}
	digest, err := digestOf(at)
	if err != nil {
		return err
	}
	if digest != f.Digest {
		return fmt.Errorf("%s has changed since it was fetched; %s", p.ID, run)
	}
	return nil
}

// installHint is the command that fetches a project's pins.
const installHint = "dram pack install"

func pinAt(repo, ref string) string {
	if ref == "" {
		return repo
	}
	return repo + " at " + ref
}
