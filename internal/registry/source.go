package registry

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// IsPath reports whether a source is a directory on this machine rather than
// a repository to fetch: a share a company puts its own packs on.
func IsPath(src string) bool {
	if strings.HasPrefix(src, "~") || filepath.IsAbs(src) {
		return true
	}
	return strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") ||
		strings.HasPrefix(src, `.\`) || strings.HasPrefix(src, `..\`)
}

// readIndex reads what a source offers, cloning it only when it is a
// repository. A path is read where it is.
func readIndex(ctx context.Context, src, ref, name string) ([]byte, error) {
	if IsPath(src) {
		b, err := os.ReadFile(filepath.Join(expand(src), name)) // #nosec G304 -- a fixed name under a directory the person named
		return b, err
	}
	tmp, err := os.MkdirTemp("", "dram-index-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	repoDir := filepath.Join(tmp, "repo")
	if _, err := clone(ctx, src, ref, repoDir); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(repoDir, name)) // #nosec G304 -- a fixed name inside a directory this call made
}

// take puts the one pack at path into tmp and says where, with the commit it
// came from when there is one. A path source has no commit.
func take(ctx context.Context, src, ref, path, tmp string) (dir, sha string, err error) {
	if IsPath(src) {
		from, err := safeJoin(expand(src), path)
		if err != nil {
			return "", "", err
		}
		dir = filepath.Join(tmp, "pack")
		if err := copyTree(from, dir, path); err != nil {
			return "", "", err
		}
		return dir, "", nil
	}
	repoDir := filepath.Join(tmp, "repo")
	sha, err = clone(ctx, src, ref, repoDir)
	if err != nil {
		return "", "", err
	}
	dir, err = safeJoin(repoDir, path)
	return dir, sha, err
}

// safeJoin walks to rel one component at a time, refusing a link anywhere
// along the way. A link above the pack directory would otherwise reach out of
// the repository without appearing inside it.
func safeJoin(base, rel string) (string, error) {
	at := base
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" {
			continue
		}
		at = filepath.Join(at, seg)
		info, err := os.Lstat(at)
		if err != nil {
			return at, nil // The caller reports a path that is not there.
		}
		if info.Mode()&os.ModeSymlink != 0 {
			short, _ := filepath.Rel(base, at)
			return "", fmt.Errorf("%s is a link, which a pack path may not cross", filepath.ToSlash(short))
		}
	}
	return at, nil
}

// copyTree copies a pack off a share. Links are refused before anything is
// copied, so none is followed out of the directory.
func copyTree(from, to, as string) error {
	info, err := os.Lstat(from)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a directory", from)
	}
	if err := refuseSymlinks(from, as); err != nil {
		return err
	}
	if err := os.MkdirAll(to, 0o750); err != nil {
		return err
	}
	return os.CopyFS(to, os.DirFS(from))
}

// expand resolves a leading ~ so a share can be named the way it is written
// down.
func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, p[min(len(p), 2):])
		}
	}
	return p
}
