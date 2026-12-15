// Package registry gets packs that are not built into the binary, from a
// repository or a share. Validation belongs to internal/pack.
package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/tasks"
)

// Installed is one pack on disk and where it came from. The commit is
// recorded, not just the ref, so the pack cannot change between runs.
type Installed struct {
	ID        string    `json:"id"`
	Repo      string    `json:"repo"`
	Ref       string    `json:"ref"`
	SHA       string    `json:"sha"`
	Digest    string    `json:"digest"`
	Version   string    `json:"version"`
	Installed time.Time `json:"installed"`
}

// Now is read for the install time, so a test can fix it.
var Now = time.Now

// clone is how a repository is fetched. A test replaces it, so these tests
// need no network and no git.
var clone = tasks.Clone

// Root is where installed packs live under the state directory.
func Root(state string) string { return filepath.Join(state, "packs") }

// FetchIndex reads the index a repository offers at ref, or at its default
// branch when ref is empty.
func FetchIndex(ctx context.Context, repo, ref string) (*pack.IndexFile, error) {
	b, err := readIndex(ctx, repo, ref, pack.IndexName)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%s has no %s, so it offers no packs", repo, pack.IndexName)
	}
	if err != nil {
		return nil, err
	}
	idx, err := pack.ParseIndex(b, repo)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", repo, err)
	}
	return idx, nil
}

// Install fetches the pack an index entry names and puts it under root, as
// root/<id>. The pack is validated first, so a bad one leaves nothing behind.
func Install(ctx context.Context, e pack.IndexEntry, ref, root string) (*Installed, error) {
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	dir, sha, err := take(ctx, e.Repo, ref, e.Path, tmp)
	if err != nil {
		return nil, err
	}
	p, err := check(e, dir)
	if err != nil {
		return nil, err
	}
	digest, err := digestOf(dir)
	if err != nil {
		return nil, err
	}
	if err := swap(dir, filepath.Join(root, filepath.FromSlash(e.ID))); err != nil {
		return nil, err
	}
	return &Installed{ID: e.ID, Repo: e.Repo, Ref: ref, SHA: sha, Digest: digest, Version: p.Manifest.Version, Installed: Now().UTC()}, nil
}

// check reads the fetched pack and refuses one the index described wrongly.
func check(e pack.IndexEntry, dir string) (*pack.Pack, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s: %s has no %s", e.ID, e.Repo, e.Path)
	}
	if err := refuseSymlinks(dir, e.Path); err != nil {
		return nil, fmt.Errorf("%s: %w", e.ID, err)
	}
	// Labeled with the pack id, not the directory it was fetched to, which
	// a pack author has never seen.
	p, err := pack.Load(os.DirFS(dir), ".", e.ID)
	if err != nil {
		return nil, err
	}
	if p.Manifest.ID != e.ID {
		return nil, fmt.Errorf("%s offers %s, but that pack calls itself %s", e.Repo, e.ID, p.Manifest.ID)
	}
	return p, nil
}

// NoLinks refuses a pack tree that contains a link, which is what a fetched
// pack is held to, so validate holds a local tree to the same rule.
func NoLinks(dir, as string) error { return refuseSymlinks(dir, as) }

// refuseSymlinks rejects a pack containing a link. A pack is data read from
// a repository anyone may publish, and a link could reach outside it.
func refuseSymlinks(dir, as string) error {
	return filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		return fmt.Errorf("%s is a link, which a pack may not contain", path.Join(as, filepath.ToSlash(rel)))
	})
}

// swap puts the new pack where the old one was, keeping the old until the new
// is in place, so a failure leaves what was working.
func swap(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o750); err != nil {
		return err
	}
	old := ""
	if _, err := os.Stat(to); err == nil {
		old = to + ".replaced"
		// An earlier run killed between the two renames leaves this behind.
		if err := os.RemoveAll(old); err != nil {
			return err
		}
		if err := os.Rename(to, old); err != nil {
			return err
		}
	}
	if err := os.Rename(from, to); err != nil {
		if old != "" {
			_ = os.Rename(old, to)
		}
		return err
	}
	if old != "" {
		return os.RemoveAll(old)
	}
	return nil
}

// Mark is what identifies the pack that was installed: the commit it came
// from, or its content, which is all a share has.
func (i Installed) Mark() string {
	if i.SHA != "" {
		return i.SHA
	}
	return i.Digest
}

// digestOf hashes a pack's files and their paths, so a pack taken from a
// share can still be told apart from the version before it.
func digestOf(dir string) (string, error) {
	sum := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		_, _ = fmt.Fprintf(sum, "%s\x00", filepath.ToSlash(rel))
		f, err := os.Open(p) // #nosec G304 G122 -- a file under a directory this call just made, already refused links
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = io.Copy(sum, f)
		return err
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
