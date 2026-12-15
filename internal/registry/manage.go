package registry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
)

// LockName is the lock every change to the saved state takes, so two runs
// cannot install over each other.
const LockName = "packs"

// DefaultHost is where a repository named owner/name is looked for.
const DefaultHost = "github.com"

// Qualify reads a source the way it was typed: a path, an https page a person
// copied, a full host/owner/name, or owner/name on the usual host.
func Qualify(repo string) string {
	if IsPath(repo) {
		// Saved absolute: the state is read from whatever directory a later
		// command runs in.
		if abs, err := filepath.Abs(expand(repo)); err == nil {
			return abs
		}
		return repo
	}
	if after, found := strings.CutPrefix(repo, "https://"); found {
		repo = strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(after, "/"), ".git"), "/")
	}
	owner, rest, found := strings.Cut(repo, "/")
	if found && !strings.Contains(owner, ".") && !strings.Contains(rest, "/") {
		return DefaultHost + "/" + repo
	}
	return repo
}

// AddRegistry reads what a repository offers and remembers it, so searching
// and listing afterwards need no network.
func AddRegistry(ctx context.Context, state, repo, ref string) (*Registry, error) {
	repo = Qualify(repo)
	idx, err := FetchIndex(ctx, repo, ref)
	if err != nil {
		return nil, err
	}
	r := Registry{Repo: repo, Ref: ref, Name: idx.Name, Packs: idx.Packs, Fetched: Now().UTC()}
	return &r, change(state, func(s *Store) error {
		s.setRegistry(r)
		return nil
	})
}

// RemoveRegistry forgets a registry and uninstalls the packs taken from it,
// so what a run loads matches what is still added. Returns the ids removed.
func RemoveRegistry(state, repo string) ([]string, error) {
	repo = Qualify(repo)
	var gone []string
	err := change(state, func(s *Store) error {
		// Installed.Repo is where a pack's files live, which an index entry
		// may point elsewhere, so it cannot say who supplied it.
		kept, offered := s.Registries[:0], map[string]bool{}
		found := false
		for _, r := range s.Registries {
			if r.Repo == repo {
				found = true
				for _, e := range r.Packs {
					offered[e.ID] = true
				}
				continue
			}
			kept = append(kept, r)
		}
		if !found {
			return fmt.Errorf("%s has not been added", repo)
		}
		// A pack a registry that is still added also offers stays installed.
		for _, r := range kept {
			for _, e := range r.Packs {
				delete(offered, e.ID)
			}
		}
		s.Registries = kept
		keptPacks := s.Installed[:0]
		for _, i := range s.Installed {
			if offered[i.ID] {
				gone = append(gone, i.ID)
				continue
			}
			keptPacks = append(keptPacks, i)
		}
		s.Installed = keptPacks
		return nil
	})
	if err != nil {
		return nil, err
	}
	// After the save, as in UninstallPack: a failure here leaves a directory
	// nobody reads rather than a store naming one that is gone.
	for _, id := range gone {
		if err := os.RemoveAll(filepath.Join(Root(state), filepath.FromSlash(id))); err != nil {
			return gone, err
		}
	}
	return gone, nil
}

// kindFor is how a pack's files reached this machine. Only a path an added
// registry names is local; a path an index entry states is a remote claim.
func kindFor(repo string, added []Registry) pack.Kind {
	if !IsPath(repo) {
		return pack.KindInstalled
	}
	for _, r := range added {
		if r.Repo == repo {
			return pack.KindLocal
		}
	}
	return pack.KindInstalled
}

// Policy is what installing and loading check a source against: the opt-ins
// saved here and whatever an administrator decided for this machine.
func Policy(state string) (pack.Policy, error) {
	m, err := config.LoadManaged()
	if err != nil {
		return pack.Policy{}, err
	}
	s, err := config.LoadSettings(state)
	if err != nil {
		return pack.Policy{}, err
	}
	return pack.PolicyFrom(s, m), nil
}

// InstallPack installs a pack an added registry offers. ref overrides the ref
// the registry was read at, for pinning one pack to a tag.
func InstallPack(ctx context.Context, state, id, ref string) (*Installed, error) {
	// Held across the fetch as well as the write: the swap of root/<id> is a
	// rename two runs must not interleave.
	release, err := lock(state)
	if err != nil {
		return nil, err
	}
	defer release()

	s, err := LoadStore(state)
	if err != nil {
		return nil, err
	}
	r, e, err := s.Offered(id)
	if err != nil {
		return nil, err
	}
	pol, err := Policy(state)
	if err != nil {
		return nil, err
	}
	if ref == "" {
		ref = refFor(e.Repo, r.Repo, r.Ref)
	}
	// Before the fetch, so the person is told why rather than finding the
	// pack installed and silently skipped on the next run.
	if err := pol.Admit(pack.Source{ID: e.ID, Repo: e.Repo, Ref: ref, Kind: kindFor(e.Repo, s.Registries)}); err != nil {
		return nil, err
	}
	got, err := Install(ctx, e, ref, Root(state))
	if err != nil {
		return nil, err
	}
	s.setInstalled(*got)
	return got, s.Save(state)
}

// refFor is the ref to take a pack at. A ref belongs to the repository it was
// given for, so a pack held in another one is taken at its default branch.
func refFor(packRepo, forRepo, ref string) string {
	if packRepo == forRepo {
		return ref
	}
	return ""
}

// UninstallPack removes an installed pack and forgets it.
func UninstallPack(state, id string) error {
	release, err := lock(state)
	if err != nil {
		return err
	}
	defer release()

	s, err := LoadStore(state)
	if err != nil {
		return err
	}
	if _, ok := s.Pack(id); !ok {
		return fmt.Errorf("%s is not installed", id)
	}
	kept := s.Installed[:0]
	for _, i := range s.Installed {
		if i.ID != id {
			kept = append(kept, i)
		}
	}
	s.Installed = kept
	// Forgotten first: a failure here leaves a directory nobody reads, where
	// the other order leaves the store naming one that is gone.
	if err := s.Save(state); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(Root(state), filepath.FromSlash(id)))
}

// Dirs is every pack to load with where its files came from: packs installed
// globally, then any the project pins, which win a clash.
func Dirs(state, project string) ([]pack.Source, error) {
	out := sources{}
	s, err := LoadStore(state)
	if err != nil {
		return nil, err
	}
	for _, i := range s.Installed {
		at := filepath.Join(Root(state), filepath.FromSlash(i.ID))
		// A pack whose directory has gone is skipped, so one damaged install
		// does not stop every other pack loading.
		if _, err := os.Stat(at); err != nil {
			continue
		}
		out.set(pack.Source{ID: i.ID, Dir: at, Repo: i.Repo, Ref: i.Ref, Kind: kindFor(i.Repo, s.Registries)})
	}
	pinned, err := Project(project)
	if err != nil {
		return nil, err
	}
	if len(pinned.Packs) == 0 {
		return out, nil
	}
	fetched, err := loadFetched(state, project)
	if err != nil {
		return nil, err
	}
	for _, p := range pinned.Packs {
		at, err := safeJoin(ProjectRoot(project), p.ID)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pack.ProjectName, err)
		}
		if _, err := os.Lstat(at); err != nil {
			return nil, fmt.Errorf("%s pins %s, which is not fetched yet", pack.ProjectName, p.ID)
		}
		// A project tree arrives with the repository, so it is checked on
		// every load, not only when this CLI fetched it.
		if err := refuseSymlinks(at, p.ID); err != nil {
			return nil, fmt.Errorf("%s: %w", pack.ProjectName, err)
		}
		f, ok := fetched[p.ID]
		if err := checkFetched(f, ok, p, at); err != nil {
			return nil, err
		}
		// Pinned whatever the repo looks like, and checked on where the
		// files came from rather than on the pin that pointed at them.
		out.set(pack.Source{ID: p.ID, Dir: at, Repo: f.From, Ref: refFor(f.From, f.Repo, f.Ref), Kind: pack.KindPinned})
	}
	return out, nil
}

// sources collects the packs to load, keeping one entry per id so a later
// source replaces an earlier one rather than both being loaded.
type sources []pack.Source

func (s *sources) set(src pack.Source) {
	for i, was := range *s {
		if was.ID == src.ID {
			(*s)[i] = src
			return
		}
	}
	*s = append(*s, src)
}

// ProjectRoot is where a project's pinned packs are fetched to. It is build
// output, not source: the pins are committed, the trees are not.
func ProjectRoot(dir string) string { return filepath.Join(dir, pack.ProjectDir, "packs") }

// InstallProject fetches every pack a project pins, reading each named
// repository's index to find where the pack is. It reports what it installed.
func InstallProject(ctx context.Context, state, dir string) ([]Installed, error) {
	pinned, err := Project(dir)
	if err != nil {
		return nil, err
	}
	if len(pinned.Packs) == 0 {
		return nil, nil
	}
	if err := ignoreFetched(dir); err != nil {
		return nil, err
	}
	pol, err := Policy(state)
	if err != nil {
		return nil, err
	}
	indexes := map[string]*pack.IndexFile{}
	var out []Installed
	var record []Fetched
	for _, p := range pinned.Packs {
		// A commit on an allowed repo may be a fork's, so refuse it before
		// anything is fetched at it. Other repos are judged after the index.
		if p.Ref != "" && pol.TrustOf(pack.Source{Repo: p.Repo, Kind: pack.KindPinned}) == pack.TrustAllowed {
			if err := pol.Admit(pack.Source{ID: p.ID, Repo: p.Repo, Ref: p.Ref, Kind: pack.KindPinned}); err != nil {
				return nil, fmt.Errorf("%s: %w", pack.ProjectName, err)
			}
		}
		// Keyed by ref as well as repo: two pins on one repo at different
		// refs must not read each other's index.
		key := p.Repo + "@" + p.Ref
		idx, ok := indexes[key]
		if !ok {
			if idx, err = FetchIndex(ctx, p.Repo, p.Ref); err != nil {
				return nil, err
			}
			indexes[key] = idx
		}
		e, ok := idx.Entry(p.ID)
		if !ok {
			return nil, fmt.Errorf("%s pins %s, which %s does not offer", pack.ProjectName, p.ID, p.Repo)
		}
		// Checked against e.Repo, which is what Install takes the files
		// from; a pin's own repo is only the index that pointed at them.
		if err := pol.Admit(pack.Source{ID: p.ID, Repo: e.Repo, Ref: refFor(e.Repo, p.Repo, p.Ref), Kind: pack.KindPinned}); err != nil {
			return nil, fmt.Errorf("%s: %w", pack.ProjectName, err)
		}
		// A ref belongs to the repository it was given for. Rather than drop
		// it and float, say so, since a pin that floats is not a pin.
		if p.Ref != "" && e.Repo != p.Repo {
			return nil, fmt.Errorf("%s pins %s at %s, but %s holds that pack in %s; pin %s instead",
				pack.ProjectName, p.ID, p.Ref, p.Repo, e.Repo, e.Repo)
		}
		got, err := Install(ctx, e, refFor(e.Repo, p.Repo, p.Ref), ProjectRoot(dir))
		if err != nil {
			return nil, err
		}
		out = append(out, *got)
		record = append(record, Fetched{ID: p.ID, Repo: p.Repo, From: e.Repo, Ref: p.Ref, SHA: got.SHA, Digest: got.Digest})
	}
	return out, saveFetched(state, dir, record)
}

// ignoreFetched keeps the fetched trees out of git. The pins are the record;
// the trees are refetched from them.
func ignoreFetched(dir string) error {
	at := filepath.Join(dir, pack.ProjectDir, ".gitignore")
	if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
		return err
	}
	if _, err := os.Stat(at); err == nil {
		return nil
	}
	return os.WriteFile(at, []byte("packs/\n"), 0o600)
}

// Project reads a project's pinned packs, or nothing when it pins none.
func Project(dir string) (*pack.ProjectFile, error) {
	at := filepath.Join(dir, pack.ProjectDir, pack.ProjectName)
	b, err := os.ReadFile(at) // #nosec G304 -- a fixed name under a directory the caller named
	if os.IsNotExist(err) {
		return &pack.ProjectFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	f, err := pack.ParseProject(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(pack.ProjectDir, pack.ProjectName), err)
	}
	return f, nil
}

// lock takes the state lock, so two runs cannot install over each other.
func lock(state string) (func(), error) {
	if err := os.MkdirAll(state, 0o750); err != nil {
		return nil, err
	}
	return fsutil.LockState(state, LockName)
}

// change applies an edit to the saved state under the lock, so two runs
// cannot write over each other.
func change(state string, edit func(*Store) error) error {
	if err := os.MkdirAll(state, 0o750); err != nil {
		return err
	}
	release, err := fsutil.LockState(state, LockName)
	if err != nil {
		return err
	}
	defer release()

	s, err := LoadStore(state)
	if err != nil {
		return err
	}
	if err := edit(s); err != nil {
		return err
	}
	return s.Save(state)
}

// Change is one pack an update moved, and what it moved between.
type Change struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Update re-reads every registry and takes each pack again, reporting what
// moved. One that fails does not stop the rest; its error is returned too.
func Update(ctx context.Context, state string) ([]Change, error) {
	s, err := LoadStore(state)
	if err != nil {
		return nil, err
	}
	var problems []error
	for _, r := range s.Registries {
		if _, err := AddRegistry(ctx, state, r.Repo, r.Ref); err != nil {
			problems = append(problems, err)
		}
	}
	after, err := LoadStore(state)
	if err != nil {
		return nil, err
	}
	var moved []Change
	for _, was := range s.Installed {
		// A pack whose registry has been removed stays installed, as remove
		// promised, so there is nothing to update it from.
		if _, _, err := after.Offered(was.ID); err != nil {
			continue
		}
		now, err := InstallPack(ctx, state, was.ID, was.Ref)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if now.Mark() != was.Mark() {
			moved = append(moved, Change{ID: was.ID, From: was.Mark(), To: now.Mark()})
		}
	}
	return moved, errors.Join(problems...)
}
