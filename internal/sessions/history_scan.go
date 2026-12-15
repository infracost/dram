package sessions

import (
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
)

// recentWindow is how recent a location's last session must be to count as
// active.
const recentWindow = 30 * 24 * time.Hour

// LocationActivity summarizes one history root.
type LocationActivity struct {
	Source string                    `json:"source"`
	Root   string                    `json:"root"`
	Kind   string                    `json:"kind"`
	Status collected.InventoryStatus `json:"status"`
	Files  int                       `json:"files"`
	Recent int                       `json:"recent"`
	Latest time.Time                 `json:"latest,omitempty"`
	// EnvOnly means only CLAUDE_CONFIG_DIR, CODEX_HOME or COPILOT_HOME named
	// this root; a scheduled run will not see it unless it is saved.
	EnvOnly bool `json:"env_only,omitempty"`
}

// Active reports whether the location had a session in the recent window.
func (l LocationActivity) Active() bool { return l.Recent > 0 }

// ScanLocations lists every history root the configuration would read, with
// how many sessions each had recently. Each transcript file is one session.
func ScanLocations(locations map[string][]string) []LocationActivity {
	inventory, files := Discover(locations)
	cutoff := time.Now().Add(-recentWindow).UnixNano()
	type tally struct {
		recent int
		latest int64
	}
	byRoot := map[string]*tally{}
	for _, f := range files {
		key := f.Source + ":" + f.Root
		t := byRoot[key]
		if t == nil {
			t = &tally{}
			byRoot[key] = t
		}
		if f.Mtime >= cutoff {
			t.recent++
		}
		t.latest = max(t.latest, f.Mtime)
	}
	out := make([]LocationActivity, 0, len(inventory))
	for _, e := range inventory {
		root := fsutil.Absolute(e.Root)
		l := LocationActivity{Source: e.Source, Root: root, Kind: *e.Kind, Status: e.Status, Files: int(*e.Files), EnvOnly: *e.Kind == "env"}
		if t := byRoot[e.Source+":"+root]; t != nil {
			l.Recent = t.recent
			l.Latest = time.Unix(0, t.latest)
		}
		out = append(out, l)
	}
	return out
}

// ScanPath checks one user-supplied history root for a source.
func ScanPath(source, path string) LocationActivity {
	for _, l := range ScanLocations(map[string][]string{source: {path}}) {
		return l
	}
	return LocationActivity{Source: source, Root: fsutil.Absolute(path), Status: collected.InventoryMissing}
}

// RecentFolders counts the sessions each working folder had in the recent
// window across locations, reading only the start of each transcript.
func RecentFolders(locations []LocationActivity) map[string]int {
	roots := map[string][]string{}
	for _, l := range locations {
		roots[l.Source] = append(roots[l.Source], l.Root)
	}
	_, files := Discover(roots)
	cutoff := time.Now().Add(-recentWindow).UnixNano()
	out := map[string]int{}
	for _, f := range files {
		if f.Mtime < cutoff {
			continue
		}
		cwd, _ := Peek(f.Path)
		out[cwd]++
	}
	return out
}
