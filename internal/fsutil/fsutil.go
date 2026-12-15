// Package fsutil has path helpers, atomic file writes and the state lock.
package fsutil

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func Absolute(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, path[min(len(path), 2):])
	}
	p, _ := filepath.Abs(path)
	if resolved, e := filepath.EvalSymlinks(p); e == nil {
		return resolved
	}
	return filepath.Clean(p)
}

func Inside(path, root string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// Tilde shows a path under the home directory, or under its symlink-resolved
// form, as ~/....
func Tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	homes := []string{home}
	if resolved, err := filepath.EvalSymlinks(home); err == nil && resolved != home {
		homes = append(homes, resolved)
	}
	for _, h := range homes {
		if rel, err := filepath.Rel(h, path); err == nil && Inside(path, h) {
			return filepath.Join("~", rel)
		}
	}
	return path
}

func ReadJSON(path string, out any) error {
	b, err := os.ReadFile(path) // #nosec G304 -- callers name a file in saved state, an agent config or one given on the command line
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func AtomicJSON(path string, value any) error {
	b, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		return e
	}
	return AtomicBytes(path, append(b, '\n'))
}

func AtomicBytes(path string, b []byte) error {
	return atomicWrite(path, 0700, 0600, func(w io.Writer) error {
		_, e := w.Write(b)
		return e
	})
}

func CopyExecutable(from, to string) error {
	return atomicWrite(to, 0o755, 0o755, func(w io.Writer) error {
		in, e := os.Open(from) // #nosec G304 -- the running executable
		if e != nil {
			return e
		}
		defer func() { _ = in.Close() }()
		_, e = io.Copy(w, in)
		return e
	})
}

func atomicWrite(path string, dirMode, mode os.FileMode, write func(io.Writer) error) error {
	if e := os.MkdirAll(filepath.Dir(path), dirMode); e != nil { // #nosec G301 -- 0755 only for a directory of executables others may run
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path))
	if e != nil {
		return e
	}
	defer func() { _ = os.Remove(f.Name()) }()
	e = write(f)
	if e == nil {
		e = f.Chmod(mode)
	}
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
