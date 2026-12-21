package pipeline

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
)

// factsOf merges the observations of every loaded file, up to end, into
// facts per session id. A record several sessions' files hold belongs to
// the one the others name as their fork parent; otherwise it is left out,
// since file order and timestamps cannot say which session wrote it.
func factsOf(parsed []sessions.Record, end time.Time) map[string]*collected.SessionFacts {
	type key struct {
		kind          collected.ObservationKind
		id, path, val string
	}
	owners := map[key][]string{}
	loaded, parent := map[string]bool{}, map[string]string{}
	for _, p := range parsed {
		id := p.Meta.SessionID
		loaded[id] = true
		if from := forkedFrom(p.Meta); from != "" {
			parent[id] = p.Meta.Source + ":" + from
		}
		for _, o := range p.Observations {
			if o.At.After(end) {
				continue
			}
			k := key{o.Kind, o.ID, o.Path, o.Value}
			if !slices.Contains(owners[k], id) {
				owners[k] = append(owners[k], id)
			}
		}
	}
	worktrees := map[string][]string{}
	files := map[string]map[string]*collected.InstructionFile{}
	for k, holders := range owners {
		owner, ok := ownerOf(holders, parent, loaded)
		if !ok {
			continue
		}
		if k.kind == collected.ObservedWorktree {
			if !slices.Contains(worktrees[owner], k.val) {
				worktrees[owner] = append(worktrees[owner], k.val)
			}
			continue
		}
		if files[owner] == nil {
			files[owner] = map[string]*collected.InstructionFile{}
		}
		f := files[owner][k.path]
		if f == nil {
			f = &collected.InstructionFile{Path: k.path}
			files[owner][k.path] = f
		}
		f.Load = f.Load || k.kind == collected.ObservedLoad
		f.Read = f.Read || k.kind == collected.ObservedRead
	}
	out := map[string]*collected.SessionFacts{}
	for id := range loaded {
		facts := &collected.SessionFacts{Worktree: collected.Unknown}
		// Conflicting startup evidence leaves the answer unknown.
		if w := worktrees[id]; len(w) == 1 {
			facts.Worktree = w[0]
		}
		for _, f := range files[id] {
			facts.InstructionFiles = append(facts.InstructionFiles, *f)
		}
		slices.SortFunc(facts.InstructionFiles, func(a, b collected.InstructionFile) int { return cmp.Compare(a.Path, b.Path) })
		out[id] = facts
	}
	return out
}

// ownerOf is the session a record belongs to. One holder owns it, unless it
// is a fork whose parent was not loaded: the record may be a copy of the
// parent's. Several holders resolve only to the one every other one descends
// from, by any number of forks, under the same rule.
func ownerOf(holders []string, parent map[string]string, loaded map[string]bool) (string, bool) {
	for _, candidate := range holders {
		if p, forked := parent[candidate]; forked && !loaded[p] {
			continue
		}
		if !slices.ContainsFunc(holders, func(h string) bool { return h != candidate && !descends(h, candidate, parent) }) {
			return candidate, true
		}
	}
	return "", false
}

// descends reports whether session id forked from ancestor, directly or
// through other forks.
func descends(id, ancestor string, parent map[string]string) bool {
	for range len(parent) {
		p, ok := parent[id]
		if !ok {
			return false
		}
		if p == ancestor {
			return true
		}
		id = p
	}
	return false
}

// forkedFrom is the source session id a Codex rollout says it forked from.
func forkedFrom(meta collected.SessionMeta) string {
	var id string
	if meta.Source != config.Codex || json.Unmarshal(meta.ForkedFromID, &id) != nil {
		return ""
	}
	return id
}
