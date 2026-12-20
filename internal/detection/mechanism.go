package detection

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/setuplog"
)

// mechanisms is what a pattern's continuous.mechanisms are judged against:
// the setup history, the current setup that names each session's project,
// and each session's agent, config root, directory and start.
type mechanisms struct {
	setup    *collected.Setup
	past     *setuplog.History
	sessions map[string]collected.Session
}

// mechanism is one continuous.mechanisms entry this build runs, named by
// its pattern and place for warnings.
type mechanism struct {
	block string
	name  string
	entry map[string]any
}

func mechanismsOf(r *collected.Report, past *setuplog.History) mechanisms {
	m := mechanisms{setup: r.Setup, past: past, sessions: map[string]collected.Session{}}
	if r.Activity != nil {
		for _, s := range r.Activity.Sessions {
			m.sessions[s.Meta.SessionID] = s
		}
	}
	return m
}

// heldBy lists the ids of the pattern's mechanisms that passed for every
// session it was counted against, in the latest observation of the session's
// scope at or before it started. Without a setup none is judged.
func (m mechanisms) heldBy(pat *pack.Pattern, counted []checks.Occurrence) []string {
	entries, _ := pat.Section("continuous")["mechanisms"].([]any)
	if m.setup == nil || len(entries) == 0 || len(counted) == 0 {
		return nil
	}
	before := map[string]*setuplog.Observation{}
	for _, o := range counted {
		if _, ok := before[o.SessionID]; !ok {
			before[o.SessionID] = m.observed(o.SessionID)
		}
	}
	var out []string
	for i, e := range entries {
		one, _ := e.(map[string]any)
		block, _ := one["block"].(string)
		fp := Fingerprint(block, one)
		if fp == "" {
			continue
		}
		all := true
		for _, o := range before {
			if o == nil || !o.Mechanisms[fp] {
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

// observed is the latest observation of the session's scope made at or
// before the session started, or nil. A session with no start or no such
// observation earns nothing; an older pass never stands in.
func (m mechanisms) observed(session string) *setuplog.Observation {
	s, ok := m.sessions[session]
	if !ok {
		return nil
	}
	return m.past.At(scopeKey(s.Meta, checks.ProjectOf(m.setup, s.Meta.Cwd)), s.Started)
}

// Observe is each collected scope's enabled mechanisms as setup reads now:
// one observation per scope, dated at. It returns nothing without a setup or
// a mechanism this build runs.
func Observe(set *pack.Set, r *collected.Report, at time.Time) []setuplog.Observation {
	if set == nil || r == nil || r.Setup == nil || r.Activity == nil {
		return nil
	}
	defs := map[string]mechanism{}
	for _, p := range set.Packs() {
		for _, pat := range p.Patterns {
			if !pat.Enabled() {
				continue
			}
			entries, _ := pat.Section("continuous")["mechanisms"].([]any)
			for i, e := range entries {
				one, _ := e.(map[string]any)
				block, _ := one["block"].(string)
				if fp := Fingerprint(block, one); fp != "" {
					defs[fp] = mechanism{block: block, name: pat.Name + "/" + mechanismID(one, i), entry: one}
				}
			}
		}
	}
	if len(defs) == 0 {
		return nil
	}
	var out []setuplog.Observation
	seen := map[string]bool{}
	for _, s := range r.Activity.Sessions {
		project := checks.ProjectOf(r.Setup, s.Meta.Cwd)
		key := scopeKey(s.Meta, project)
		if seen[key] {
			continue
		}
		seen[key] = true
		scope := checks.Scope{Source: s.Meta.Source, Account: r.Setup.Accounts[s.Meta.Root], Project: r.Setup.Projects[project]}
		o := setuplog.Observation{At: at.UTC(), Scope: key, Mechanisms: map[string]bool{}}
		for fp, d := range defs {
			held, _, err := checks.Holds(d.block, d.entry, scope)
			if err != nil {
				slog.Warn("mechanism recorded as failed", "mechanism", d.name, "err", err)
			}
			o.Mechanisms[fp] = held && err == nil
		}
		out = append(out, o)
	}
	return out
}

// Fingerprint is the hash of one exact mechanism entry and its block's check
// logic version, so a changed definition or logic earns no saved credit. It
// is "" for a block this build does not run or an entry that does not encode.
func Fingerprint(block string, entry map[string]any) string {
	v := checks.MechanismVersion(block)
	if v == 0 {
		return ""
	}
	return collected.Fingerprint([]any{block, v, entry})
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

// scopeKey is the hash of the agent, account and project a session ran under.
func scopeKey(meta collected.SessionMeta, project string) string {
	return collected.Fingerprint([]string{meta.Source, meta.Root, project})
}
