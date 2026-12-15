package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
)

// Store is what has been added and installed. It is one file, so a registry
// and the packs taken from it cannot end up disagreeing.
type Store struct {
	Registries []Registry  `json:"registries"`
	Installed  []Installed `json:"installed"`
}

// Registry is a repository offering packs, with the index last read from it,
// so searching and listing need no network.
type Registry struct {
	Repo    string            `json:"repo"`
	Ref     string            `json:"ref,omitempty"`
	Name    string            `json:"name,omitempty"`
	Packs   []pack.IndexEntry `json:"packs"`
	Fetched time.Time         `json:"fetched"`
}

// StoreName is the saved state, under the state directory.
const StoreName = "packs.json"

// LoadStore reads the saved state. A state directory with none is empty, not
// an error: nothing has been added yet.
func LoadStore(state string) (*Store, error) {
	var s Store
	err := fsutil.ReadJSON(filepath.Join(state, StoreName), &s)
	if os.IsNotExist(err) {
		return &Store{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", StoreName, err)
	}
	return &s, nil
}

// Save writes the state in one go, so a failure leaves the previous state.
func (s *Store) Save(state string) error {
	if err := os.MkdirAll(state, 0o750); err != nil {
		return err
	}
	sort.Slice(s.Registries, func(i, j int) bool { return s.Registries[i].Repo < s.Registries[j].Repo })
	sort.Slice(s.Installed, func(i, j int) bool { return s.Installed[i].ID < s.Installed[j].ID })
	return fsutil.AtomicJSON(filepath.Join(state, StoreName), s)
}

// Registry finds an added registry by repository.
func (s *Store) Registry(repo string) (*Registry, bool) {
	for i := range s.Registries {
		if s.Registries[i].Repo == repo {
			return &s.Registries[i], true
		}
	}
	return nil, false
}

// Pack finds an installed pack by id.
func (s *Store) Pack(id string) (*Installed, bool) {
	for i := range s.Installed {
		if s.Installed[i].ID == id {
			return &s.Installed[i], true
		}
	}
	return nil, false
}

// Offered finds which added registry offers a pack id. Two offering the same
// pack is refused rather than resolved, because either could be meant.
func (s *Store) Offered(id string) (Registry, pack.IndexEntry, error) {
	var from []Registry
	var entry pack.IndexEntry
	for _, r := range s.Registries {
		e, ok := indexOf(r).Entry(id)
		if !ok {
			continue
		}
		if len(from) == 0 {
			entry = e
		}
		from = append(from, r)
	}
	if len(from) == 1 {
		return from[0], entry, nil
	}
	if len(from) > 1 {
		return Registry{}, entry, fmt.Errorf("%s is offered by %s and %s; remove one of them", id, from[0].Repo, from[1].Repo)
	}
	if len(s.Registries) == 0 {
		return Registry{}, entry, fmt.Errorf("no registry offers %s, because none has been added", id)
	}
	return Registry{}, entry, fmt.Errorf("no added registry offers %s", id)
}

// setRegistry adds a registry or replaces what was known about it.
func (s *Store) setRegistry(r Registry) {
	if at, ok := s.Registry(r.Repo); ok {
		*at = r
		return
	}
	s.Registries = append(s.Registries, r)
}

// setInstalled records a pack, replacing an earlier install of the same id.
func (s *Store) setInstalled(i Installed) {
	if at, ok := s.Pack(i.ID); ok {
		*at = i
		return
	}
	s.Installed = append(s.Installed, i)
}

func indexOf(r Registry) *pack.IndexFile {
	return &pack.IndexFile{Index: pack.IndexVersion, Name: r.Name, Packs: r.Packs}
}
