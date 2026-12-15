package pack

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

// IndexFile is dram.yaml at a repository root: the packs that
// repository offers, and where each one is.
type IndexFile struct {
	Index       int          `json:"index"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Packs       []IndexEntry `json:"packs"`
}

// IndexEntry is one pack on offer. It is a claim about a pack, not the pack:
// install reads the pack itself and refuses one that disagrees.
type IndexEntry struct {
	ID          string `json:"id"`
	Path        string `json:"path"`
	Repo        string `json:"repo"`
	Description string `json:"description"`
}

// IndexName is the file a registry is read from.
const IndexName = "dram.yaml"

// IndexVersion is the index format this build reads.
const IndexVersion = 1

// ParseIndex reads an index offered by repo, in host/owner/name form. Each
// entry's repo defaults to that one, so a pack's own repository and a registry
// aggregating other people's share one format.
func ParseIndex(b []byte, repo string) (*IndexFile, error) {
	var raw any
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", IndexName, err)
	}
	// Checked before the schema, so a newer index says so rather than failing
	// on a field this build does not have.
	if err := checkIndexVersion(raw); err != nil {
		return nil, fmt.Errorf("%s: %w", IndexName, err)
	}
	if err := validateAs("registryIndex", raw); err != nil {
		return nil, fmt.Errorf("%s: %w", IndexName, err)
	}
	idx, err := decodeIndex(raw)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := range idx.Packs {
		e := &idx.Packs[i]
		if err := checkEntryPath(e.Path); err != nil {
			return nil, fmt.Errorf("%s: packs[%d].path: %w", IndexName, i, err)
		}
		if seen[e.ID] {
			return nil, fmt.Errorf("%s: packs[%d]: %s is listed twice", IndexName, i, e.ID)
		}
		seen[e.ID] = true
		if e.Repo == "" {
			e.Repo = repo
		}
	}
	return idx, nil
}

// Entry finds an offered pack by its id.
func (f *IndexFile) Entry(id string) (IndexEntry, bool) {
	for _, e := range f.Packs {
		if e.ID == id {
			return e, true
		}
	}
	return IndexEntry{}, false
}

// checkIndexVersion refuses a format this build does not read.
func checkIndexVersion(raw any) error {
	m, _ := raw.(map[string]any)
	v, ok := m["index"]
	if !ok {
		return fmt.Errorf("no index version; this build reads index %d", IndexVersion)
	}
	n, ok := v.(int)
	if !ok {
		return nil
	}
	if n > IndexVersion {
		return fmt.Errorf("index %d, but this CLI reads index %d", n, IndexVersion)
	}
	return nil
}

// checkEntryPath refuses a path that leaves the repository it came from. The
// path is joined onto a directory the CLI owns, so traversal is not cosmetic.
func checkEntryPath(p string) error {
	if path.IsAbs(p) {
		return fmt.Errorf("%s is absolute", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("%s leaves the repository", p)
		}
	}
	return nil
}

func decodeIndex(raw any) (*IndexFile, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var f IndexFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", IndexName, err)
	}
	return &f, nil
}

// ProjectFile is .dram/packs.yaml: the packs a project pins for
// itself, committed alongside the code they apply to.
type ProjectFile struct {
	Packs []ProjectPack `json:"packs"`
}

// ProjectPack is one pack a project pins, and where to get it.
type ProjectPack struct {
	ID   string `json:"id"`
	Repo string `json:"repo"`
	Ref  string `json:"ref"`
}

// ProjectDir is the directory a project keeps its pack choices in.
const ProjectDir = ".dram"

// ProjectName is the file inside ProjectDir that pins the packs.
const ProjectName = "packs.yaml"

// ParseProject reads a project's pinned packs.
func ParseProject(b []byte) (*ProjectFile, error) {
	var raw any
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", ProjectName, err)
	}
	if err := validateAs("projectFile", raw); err != nil {
		return nil, fmt.Errorf("%s: %w", ProjectName, err)
	}
	b2, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var f ProjectFile
	if err := json.Unmarshal(b2, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", ProjectName, err)
	}
	seen := map[string]bool{}
	for i, p := range f.Packs {
		if seen[p.ID] {
			return nil, fmt.Errorf("%s: packs[%d]: %s is pinned twice", ProjectName, i, p.ID)
		}
		seen[p.ID] = true
	}
	return &f, nil
}
