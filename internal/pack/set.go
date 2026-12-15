package pack

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"sort"
	"strings"
)

// Set is the loaded packs. A built-in pack that will not load fails the set;
// an installed one is left out of it and named in Skipped.
type Set struct {
	packs    []*Pack
	patterns map[string]*Pattern
	skipped  []Skipped
}

// Skipped is an installed pack, or one of its patterns, that this CLI will
// not run, and why.
type Skipped struct{ Source, Reason string }

// Skipped lists what was left out of the set, in source order.
func (s *Set) Skipped() []Skipped { return s.skipped }

// Refused is why the pack read from source was left out of the set, or nil.
func (s *Set) Refused(source string) error {
	for _, one := range s.skipped {
		if one.Source == source {
			return errors.New(one.Reason)
		}
	}
	return nil
}

// extendable are the pattern fields a reusing pack may add to. Every other
// field belongs to the pattern that defined it.
var extendable = map[string]bool{"parameters": true, "text": true}

// Packs lists the loaded packs, in id order.
func (s *Set) Packs() []*Pack { return s.packs }

// Pattern finds a pattern by its scoped id.
func (s *Set) Pattern(id string) (*Pattern, bool) {
	p, ok := s.patterns[id]
	return p, ok
}

// Patterns lists every pattern across the set, in id order.
func (s *Set) Patterns() []*Pattern {
	out := make([]*Pattern, 0, len(s.patterns))
	for _, p := range s.patterns {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}

// LoadSetDir reads packs from directories on disk, by source name. They are
// directories the caller named, so they count as local.
func LoadSetDir(dirs map[string]string) (*Set, error) {
	s := &Set{patterns: map[string]*Pattern{}}
	names := make([]string, 0, len(dirs))
	for name := range dirs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p, err := LoadDir(dirs[name])
		if err != nil {
			return nil, err
		}
		p.Installed = true
		p.Origin = Origin{Kind: KindLocal}
		p.Trust = TrustAllowed
		s.packs = append(s.packs, p)
	}
	return s.finish()
}

// LoadSet reads every pack from fsys and resolves reuse across them. It
// returns a set only when all of them loaded.
func LoadSet(fsys fs.FS, roots map[string]string) (*Set, error) {
	names := make([]string, 0, len(roots))
	for name := range roots {
		names = append(names, name)
	}
	sort.Strings(names)

	s := &Set{patterns: map[string]*Pattern{}}
	for _, name := range names {
		p, err := Load(fsys, name, roots[name])
		if err != nil {
			return nil, err
		}
		p.Origin = Origin{Kind: KindBuiltin}
		p.Trust = TrustBuiltin
		s.packs = append(s.packs, p)
	}
	return s.finish()
}

// finish indexes the patterns and resolves reuse, or returns nothing.
func (s *Set) finish() (*Set, error) {
	sort.Slice(s.packs, func(i, j int) bool { return s.packs[i].Manifest.ID < s.packs[j].Manifest.ID })
	for _, p := range s.packs {
		scope := strings.SplitN(p.Manifest.ID, "/", 2)[0] + "/"
		for _, pat := range p.Patterns {
			if !strings.HasPrefix(pat.Manifest.ID, scope) {
				return nil, fmt.Errorf("%s/patterns/%s/pattern.yaml: id %s is not scoped by the pack id %s", p.Source, pat.Name, pat.Manifest.ID, p.Manifest.ID)
			}
			if _, clash := s.patterns[pat.Manifest.ID]; clash {
				return nil, fmt.Errorf("%s: two packs define pattern %s", p.Source, pat.Manifest.ID)
			}
			s.patterns[pat.Manifest.ID] = pat
		}
	}
	if err := s.resolveReuse(); err != nil {
		return nil, err
	}
	if err := s.checkExecutable(); err != nil {
		return nil, err
	}
	return s, nil
}

// checkExecutable drops a pattern the CLI has no way to run, which is only
// known once reuse has resolved. A built-in one fails the set.
func (s *Set) checkExecutable() error {
	for _, p := range s.packs {
		// Over a copy: drop rewrites p.Patterns under the loop.
		for _, pat := range slices.Clone(p.Patterns) {
			if len(pat.CodeChecks()) > 0 || pat.ModelBlock() != nil {
				continue
			}
			where := fmt.Sprintf("%s/patterns/%s/pattern.yaml", p.Source, pat.Name)
			why := "it has neither detection.code nor detection.model, so nothing would run it"
			if !p.Installed {
				return fmt.Errorf("%s: %s", where, why)
			}
			s.drop(p, pat, where+": "+why)
		}
	}
	return nil
}

// drop takes one pattern out of the set and records why, so a fault in an
// installed pack costs that pattern rather than every command.
func (s *Set) drop(p *Pack, pat *Pattern, reason string) {
	p.Patterns = slices.DeleteFunc(p.Patterns, func(x *Pattern) bool { return x == pat })
	delete(s.patterns, pat.Manifest.ID)
	s.skipped = append(s.skipped, Skipped{Source: Source{ID: p.Manifest.ID, Dir: p.Source, Repo: p.Origin.Repo}.name(), Reason: reason})
}

// resolveReuse points each reusing pattern at what it reuses, after checking
// it only adds to it.
func (s *Set) resolveReuse() error {
	for _, p := range s.packs {
		if err := s.resolvePackReuse(p); err != nil {
			return err
		}
		for _, pat := range p.Patterns {
			id := pat.Manifest.Reuses
			if id == "" {
				continue
			}
			base, ok := s.patterns[id]
			if !ok {
				return fmt.Errorf("%s/patterns/%s/pattern.yaml: reuses %s, which no loaded pack defines", p.Source, pat.Name, id)
			}
			if base == pat {
				return fmt.Errorf("%s/patterns/%s/pattern.yaml: reuses itself", p.Source, pat.Name)
			}
			if base.Manifest.Reuses != "" {
				return fmt.Errorf("%s/patterns/%s/pattern.yaml: reuses %s, which itself reuses another pattern", p.Source, pat.Name, id)
			}
			if err := weakens(p.Source, pat); err != nil {
				return err
			}
			pat.Base = base
			if err := checkAdds(p, pat); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolvePackReuse checks the pack-level reuses list: each id is one a loaded
// pack defines, and any replacement text file is in this pack.
func (s *Set) resolvePackReuse(p *Pack) error {
	for _, e := range p.Manifest.Reuses {
		if _, ok := s.patterns[e.ID]; !ok {
			return fmt.Errorf("%s/pack.yaml: reuses %s, which no loaded pack defines", p.Source, e.ID)
		}
		if e.Text == "" {
			continue
		}
		if !p.hasText(e.Text) {
			return fmt.Errorf("%s/pack.yaml: reuses %s with text %s, which is not a pattern text file in this pack", p.Source, e.ID, e.Text)
		}
	}
	return nil
}

// checkAdds refuses an addition to a parameter the reused pattern does not
// take, and validates the result against the block it is passed to.
func checkAdds(p *Pack, pat *Pattern) error {
	if len(pat.Manifest.Parameters) == 0 {
		return nil
	}
	r, err := blocks()
	if err != nil {
		return err
	}
	where := fmt.Sprintf("%s/patterns/%s/pattern.yaml", p.Source, pat.Name)
	slots := addable(pat.Base)
	keys := make([]string, 0, len(pat.Manifest.Parameters))
	for key := range pat.Manifest.Parameters {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	changed := map[int]bool{}
	for _, key := range keys {
		at := -1
		for i, s := range slots {
			if _, ok := s.params[key]; ok {
				at = i
				break
			}
		}
		if at < 0 {
			return fmt.Errorf("%s: adds %s, which %s does not take", where, key, pat.Base.Manifest.ID)
		}
		slots[at].params[key] = append(list(slots[at].params[key]), pat.Manifest.Parameters[key].Add...)
		changed[at] = true
	}
	for i := range changed {
		s := slots[i]
		if err := r.check(where, s.field, s.kind, "block", s.params); err != nil {
			return err
		}
		if s.kind != "model" {
			continue
		}
		if err := r.checkMayCite(where, s.params); err != nil {
			return err
		}
	}
	return nil
}

// slot is one block in a pattern whose parameters a reuser may add to.
type slot struct {
	field, kind string
	params      map[string]any
}

// addable is every block a reused pattern passes parameters to: its model,
// and each code check, so a pattern detected by code can be added to as well.
func addable(base *Pattern) []slot {
	m, _ := base.Raw["pattern"].(map[string]any)
	det, _ := m["detection"].(map[string]any)
	var out []slot
	if model, ok := det["model"].(map[string]any); ok {
		out = append(out, slot{"detection.model", "model", maps.Clone(model)})
	}
	for i, c := range list(det["code"]) {
		if one, ok := c.(map[string]any); ok {
			out = append(out, slot{fmt.Sprintf("detection.code[%d]", i), "check", maps.Clone(one)})
		}
	}
	return out
}

// hasText reports whether a path names a pattern text file in this pack.
func (p *Pack) hasText(rel string) bool {
	parts := strings.Split(rel, "/")
	// Only a pattern's text may replace a pattern's text. The other files are
	// its definition, which a reuser may not restate.
	if len(parts) != 3 || parts[0] != "patterns" || parts[2] != "text.yaml" {
		return false
	}
	for _, pat := range p.Patterns {
		if pat.Name == parts[1] {
			return pat.Raw["text"] != nil
		}
	}
	return false
}

// weakens refuses a reusing pattern that restates anything but the fields a
// reuser may add to.
func weakens(source string, pat *Pattern) error {
	m, _ := pat.Raw["pattern"].(map[string]any)
	for field := range m {
		switch field {
		case "id", "version", "status", "group", "rung", "enabled", "featured", "reuses":
			continue
		}
		if extendable[field] {
			continue
		}
		return fmt.Errorf("%s/patterns/%s/pattern.yaml: reuses %s, so it cannot also set %s", source, pat.Name, pat.Manifest.Reuses, field)
	}
	return nil
}

// LoadAll reads the packs built into the binary together with any on disk, as
// one set, so reuse resolves across all of them. A source the policy refuses
// is left out and named in Skipped.
func LoadAll(fsys fs.FS, roots map[string]string, sources []Source, pol Policy) (*Set, error) {
	s := &Set{patterns: map[string]*Pattern{}}
	for _, name := range sortedStrings(roots) {
		p, err := Load(fsys, name, roots[name])
		if err != nil {
			return nil, err
		}
		p.Origin = Origin{Kind: KindBuiltin}
		p.Trust = TrustBuiltin
		s.packs = append(s.packs, p)
	}
	for _, src := range sortedSources(sources) {
		// Before the files are read: a refused pack's text must not be
		// parsed, let alone reach a model.
		if err := pol.Admit(src); err != nil {
			s.skipped = append(s.skipped, Skipped{Source: src.name(), Reason: err.Error()})
			continue
		}
		p, err := LoadDir(src.Dir)
		if err == nil && src.Kind != KindLocal && p.Manifest.ID != src.ID {
			// A tree is loaded under the id it was fetched for, so one that
			// calls itself something else cannot take another pack's place.
			err = fmt.Errorf("it was fetched as %s, but calls itself %s", src.ID, p.Manifest.ID)
		}
		if err == nil {
			p.Installed = true
			p.Origin = Origin{Repo: src.Repo, Kind: src.Kind}
			p.Trust = pol.TrustOf(src)
		}
		if err != nil {
			s.skipped = append(s.skipped, Skipped{Source: src.name(), Reason: err.Error()})
			continue
		}
		s.packs = replace(s.packs, p)
	}
	return s.finish()
}

// replace swaps out a pack of the same id, so the later source wins instead
// of the set refusing both for defining the same patterns. An unverified
// pack may not take a built-in one's place.
func replace(packs []*Pack, p *Pack) []*Pack {
	for i, was := range packs {
		if was.Manifest.ID != p.Manifest.ID {
			continue
		}
		if was.Trust == TrustBuiltin && p.Trust == TrustUnverified {
			return packs
		}
		packs[i] = p
		return packs
	}
	return append(packs, p)
}

// sortedSources orders sources by id, so a set loads the same way twice. A
// working directory goes last, so it replaces a pack of the same id however
// its path sorts against that id.
func sortedSources(in []Source) []Source {
	out := slices.Clone(in)
	sort.Slice(out, func(i, j int) bool {
		li := Origin{Repo: out[i].Repo, Kind: out[i].Kind}.Working()
		lj := Origin{Repo: out[j].Repo, Kind: out[j].Kind}.Working()
		if li != lj {
			return lj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func sortedStrings(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
