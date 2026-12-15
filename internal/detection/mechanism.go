package detection

import (
	"fmt"
	"log/slog"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
)

// mechanisms is what a pattern's continuous.mechanisms are judged against:
// the setup as read, and each session's agent, config root and directory.
type mechanisms struct {
	setup    *collected.Setup
	sessions map[string]collected.SessionMeta
}

func mechanismsOf(r *collected.Report) mechanisms {
	m := mechanisms{setup: r.Setup, sessions: map[string]collected.SessionMeta{}}
	if r.Activity != nil {
		for _, s := range r.Activity.Sessions {
			m.sessions[s.Meta.SessionID] = s.Meta
		}
	}
	return m
}

// heldBy lists the ids of the pattern's mechanisms that hold for every
// session it was counted against. Without a setup none is judged. A
// mechanism it cannot read is left out, not the pattern's finding.
func (m mechanisms) heldBy(pat *pack.Pattern, counted []checks.Occurrence) []string {
	entries, _ := pat.Section("continuous")["mechanisms"].([]any)
	if m.setup == nil || len(entries) == 0 {
		return nil
	}
	scopes := m.scopes(counted)
	if len(scopes) == 0 {
		return nil
	}
	var out []string
	for i, e := range entries {
		one, _ := e.(map[string]any)
		block, _ := one["block"].(string)
		if !checks.MechanismImplemented(block) {
			continue
		}
		all := true
		for _, s := range scopes {
			held, _, err := checks.Holds(block, one, s)
			if err != nil {
				slog.Warn("mechanism skipped", "pattern", pat.Manifest.ID, "mechanism", mechanismID(one, i), "err", err)
			}
			if !held {
				all = false
				break
			}
		}
		if all {
			out = append(out, mechanismID(one, i))
		}
	}
	return out
}

// mechanismID names a continuous.mechanisms entry: its id, else its block
// and place in the list.
func mechanismID(entry map[string]any, i int) string {
	if id, _ := entry["id"].(string); id != "" {
		return id
	}
	block, _ := entry["block"].(string)
	return fmt.Sprintf("%s[%d]", block, i)
}

// scopes are the distinct configurations the counted sessions ran under.
func (m mechanisms) scopes(counted []checks.Occurrence) []checks.Scope {
	type key struct{ source, root, project string }
	seen := map[key]bool{}
	var out []checks.Scope
	for _, o := range counted {
		meta := m.sessions[o.SessionID]
		project := m.projectOf(meta.Cwd)
		k := key{meta.Source, meta.Root, project}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, checks.Scope{Source: meta.Source, Account: m.setup.Accounts[meta.Root], Project: m.setup.Projects[project]})
	}
	return out
}

// projectOf is the project a directory is in: the deepest one at or above it.
func (m mechanisms) projectOf(dir string) string {
	best := ""
	if dir == "" {
		return best
	}
	for p := range m.setup.Projects {
		if fsutil.Inside(dir, p) && len(p) > len(best) {
			best = p
		}
	}
	return best
}
