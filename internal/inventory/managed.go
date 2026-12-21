package inventory

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Managed is the machine's Claude Code managed policy sources, read once, in
// the order Claude Code ranks them. The server-managed cache is per account,
// so For reads it.
type Managed struct{ machine []source }

// source is one managed policy source: a document per file or value, none
// when absent. err is set when the source is present but cannot be read.
type source struct {
	name string
	docs [][]byte
	err  error
}

// The names For reports a policy's source by.
const (
	managedServer     = "server"
	managedProfile    = "profile"
	managedHKLM       = "hklm"
	managedFiles      = "files"
	managedHKCU       = "hkcu"
	managedMerged     = "merged"
	managedUnreadable = "unreadable"
)

// serverCacheAge is how long Claude Code keeps using its server-managed cache
// after the last fetch.
const serverCacheAge = 24 * time.Hour

var errTooLarge = errors.New("larger than the read cap")

// ReadManaged reads the machine's managed policy sources: the macOS profile or
// HKLM, the managed-settings.json files, then HKCU.
func ReadManaged() Managed {
	high, low := osSources()
	return Managed{machine: slices.Concat(high, []source{readManagedFiles(managedDir())}, low)}
}

// For is the managed policy that applies to the Claude account at root, and
// the name of its source, "" when no source has keys.
func (m Managed) For(root string) (Inventory, string) {
	return selectManaged(append([]source{readServerCache(root, time.Now())}, m.machine...))
}

// selectManaged picks sources as Claude Code does: the highest source with a
// top-level key wins, unless it sets managedSourcesBehavior to "merge", which
// adds every source, the highest last so its values win. A present source that cannot be read stops the search,
// as no rules is safer than rules Claude Code may not apply.
func selectManaged(sources []source) (Inventory, string) {
	for _, s := range sources {
		docs, err := parseDocs(s)
		if err != nil {
			return Inventory{}, managedUnreadable
		}
		if !hasKeys(docs) {
			continue
		}
		inv, from := Inventory{}, s.name
		if !wantsMerge(docs) {
			inv.addDocs(docs)
		} else {
			from = managedMerged
			for _, other := range slices.Backward(sources) {
				all, _ := parseDocs(other)
				inv.addDocs(all)
			}
		}
		inv.sort()
		return inv, from
	}
	return Inventory{}, ""
}

func (inv *Inventory) addDocs(docs []map[string]json.RawMessage) {
	for _, d := range docs {
		inv.addClaudeSettings(d)
	}
}

func parseDocs(s source) ([]map[string]json.RawMessage, error) {
	if s.err != nil {
		return nil, s.err
	}
	var out []map[string]json.RawMessage
	for _, b := range s.docs {
		if len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, nil
}

func hasKeys(docs []map[string]json.RawMessage) bool {
	for _, d := range docs {
		if len(d) > 0 {
			return true
		}
	}
	return false
}

func wantsMerge(docs []map[string]json.RawMessage) bool {
	for _, d := range docs {
		var v string
		if json.Unmarshal(d["managedSourcesBehavior"], &v) == nil && v == "merge" {
			return true
		}
	}
	return false
}

// readServerCache reads the server-managed settings Claude Code cached for the
// account. A cache Claude Code would no longer use is absent.
func readServerCache(root string, now time.Time) source {
	s := source{name: managedServer}
	if root == "" {
		return s
	}
	path := filepath.Join(root, "remote-settings.json")
	info, err := os.Stat(path)
	if err != nil || now.Sub(info.ModTime()) > serverCacheAge {
		return s
	}
	s.docs, s.err = readPresent(path)
	return s
}

// readManagedFiles reads managed-settings.json and the managed-settings.d
// drop-ins beside it, which Claude Code merges as one source.
func readManagedFiles(dir string) source {
	s := source{name: managedFiles}
	if dir == "" {
		return s
	}
	paths := []string{filepath.Join(dir, "managed-settings.json")}
	drops, _ := filepath.Glob(filepath.Join(dir, "managed-settings.d", "*.json"))
	for _, p := range drops {
		if !strings.HasPrefix(filepath.Base(p), ".") {
			paths = append(paths, p)
		}
	}
	for _, p := range paths {
		docs, err := readPresent(p)
		if err != nil {
			return source{name: managedFiles, err: err}
		}
		s.docs = append(s.docs, docs...)
	}
	return s
}

// readPresent reads a file as one document, or none when it does not exist.
// A file over the read cap is an error, not a cut document.
func readPresent(path string) ([][]byte, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	b, ok := reader{}.read(path)
	if !ok {
		return nil, errors.New("cannot read " + path)
	}
	if len(b) >= maxFileBytes {
		return nil, errTooLarge
	}
	return [][]byte{b}, nil
}

func managedDir() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/ClaudeCode"
	case "linux":
		return "/etc/claude-code"
	case "windows":
		return `C:\Program Files\ClaudeCode`
	}
	return ""
}
