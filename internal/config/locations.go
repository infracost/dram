package config

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"

	"github.com/infracost/dram/internal/fsutil"
)

// HistoryRoot is one place session history is looked for. Kind records how
// the location was chosen: "config" (saved), "default" or "env".
type HistoryRoot struct{ Source, Root, Kind string }

// The sources and agents, which share names today.
const (
	Claude  = "claude"
	Codex   = "codex"
	Copilot = "copilot"
)

// locationKinds rank how a history root was found, strongest first. A root
// found several ways keeps the strongest kind; "env" alone means only an
// environment variable named it, which a scheduler will not see.
var locationKinds = map[string]int{"config": 0, "default": 1, "env": 2}

// HistoryRoots lists the history locations a run reads, each once with its
// strongest kind. Once any source has saved locations only those are read;
// otherwise each source's standard directories and environment variable are.
func HistoryRoots(locations map[string][]string) []HistoryRoot {
	candidates := []HistoryRoot{}
	for _, source := range Sources {
		for _, p := range locations[source] {
			candidates = append(candidates, HistoryRoot{source, fsutil.Absolute(p), "config"})
		}
	}
	explicit := len(candidates) > 0
	home, _ := os.UserHomeDir()
	if !explicit {
		for _, source := range Sources {
			prefix := "." + source
			candidates = append(candidates, HistoryRoot{source, filepath.Join(home, prefix), "default"})
			paths, _ := filepath.Glob(filepath.Join(home, prefix+"-*"))
			for _, p := range paths {
				if st, e := os.Stat(p); e == nil && st.IsDir() {
					candidates = append(candidates, HistoryRoot{source, p, "default"})
				}
			}
		}
		for _, pair := range [][2]string{{"CODEX_HOME", Codex}, {"CLAUDE_CONFIG_DIR", Claude}, {"COPILOT_HOME", Copilot}} {
			if p := os.Getenv(pair[0]); p != "" {
				candidates = append(candidates, HistoryRoot{pair[1], p, "env"})
			}
		}
	}
	slices.SortFunc(candidates, func(a, b HistoryRoot) int {
		return cmp.Or(cmp.Compare(a.Root, b.Root), cmp.Compare(a.Source, b.Source), cmp.Compare(locationKinds[a.Kind], locationKinds[b.Kind]))
	})
	// A root named several ways keeps its strongest kind.
	kinds := map[string]string{}
	for _, c := range candidates {
		key := c.Source + ":" + fsutil.Absolute(c.Root)
		if k, ok := kinds[key]; !ok || locationKinds[c.Kind] < locationKinds[k] {
			kinds[key] = c.Kind
		}
	}
	out := []HistoryRoot{}
	seen := map[string]bool{}
	for _, c := range candidates {
		key := c.Source + ":" + fsutil.Absolute(c.Root)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, HistoryRoot{Source: c.Source, Root: c.Root, Kind: kinds[key]})
	}
	return out
}
