package pack

import "maps"

// AppliesTo is the check block a pattern is counted against, or nil when it
// is counted against everything. A reused pattern's gate carries over.
func (p *Pattern) AppliesTo() map[string]any {
	for _, pat := range p.chain() {
		if m, _ := pat.Raw["pattern"].(map[string]any); m != nil {
			if one, ok := m["applies_to"].(map[string]any); ok {
				return p.extended(one)
			}
		}
	}
	return nil
}

// CodeChecks are the detection.code entries a pattern runs, in order, with a
// reused pattern's parameters extended by this one's additions.
func (p *Pattern) CodeChecks() []map[string]any {
	for _, pat := range p.chain() {
		m, _ := pat.Raw["pattern"].(map[string]any)
		det, _ := m["detection"].(map[string]any)
		entries := list(det["code"])
		if len(entries) == 0 {
			continue
		}
		out := make([]map[string]any, 0, len(entries))
		for _, e := range entries {
			if one, ok := e.(map[string]any); ok {
				out = append(out, p.extended(one))
			}
		}
		return out
	}
	return nil
}

// ModelBlock is the detection.model block a pattern runs, with a reused
// pattern's parameters extended by this one's additions. It is nil where the
// pattern has no model block.
func (p *Pattern) ModelBlock() map[string]any {
	for _, pat := range p.chain() {
		m, _ := pat.Raw["pattern"].(map[string]any)
		det, _ := m["detection"].(map[string]any)
		if one, ok := det["model"].(map[string]any); ok {
			return p.extended(one)
		}
	}
	return nil
}

// Copy is the pattern's text, with a reused pattern's filling any field this
// one does not write.
func (p *Pattern) Copy() TextFile {
	out := p.Text
	if p.Base == nil {
		return out
	}
	base := p.Base.Text
	fill := func(dst *string, src string) {
		if *dst == "" {
			*dst = src
		}
	}
	fill(&out.Name, base.Name)
	fill(&out.Summary, base.Summary)
	fill(&out.PreviewNote, base.PreviewNote)
	fill(&out.NextStep, base.NextStep)
	fill(&out.Advice, base.Advice)
	fill(&out.Interrupt, base.Interrupt)
	fill(&out.FixPrompt, base.FixPrompt)
	report := map[string]string{}
	maps.Copy(report, base.Report)
	maps.Copy(report, out.Report)
	if len(report) > 0 {
		out.Report = report
	}
	return out
}

// chain is the pattern and, for a reusing one, the pattern it reuses: where
// its definition is read from, nearest first.
func (p *Pattern) chain() []*Pattern {
	if p.Base == nil {
		return []*Pattern{p}
	}
	return []*Pattern{p, p.Base}
}

// extended is one block's parameters with this pattern's additions applied,
// without changing what the pack loaded.
func (p *Pattern) extended(one map[string]any) map[string]any {
	if len(p.Manifest.Parameters) == 0 {
		return one
	}
	out := maps.Clone(one)
	for key, add := range p.Manifest.Parameters {
		if _, ok := out[key]; !ok {
			continue
		}
		out[key] = append(list(out[key]), add.Add...)
	}
	return out
}

// Section is one of the pattern's own blocks, such as verify or confirm,
// taken from the pattern it reuses when it writes none of its own.
func (p *Pattern) Section(name string) map[string]any {
	for _, pat := range p.chain() {
		m, _ := pat.Raw["pattern"].(map[string]any)
		if one, ok := m[name].(map[string]any); ok {
			return one
		}
	}
	return nil
}

// File is one of the pattern's data files, such as kinds or effects, taken
// from the pattern it reuses when it ships none of its own.
func (p *Pattern) File(name string) map[string]any {
	for _, pat := range p.chain() {
		if one, ok := pat.Raw[name].(map[string]any); ok {
			return one
		}
	}
	return nil
}

// ModelText is the Markdown the pattern's detection.model block names under
// key, such as prompt or agents, taken from the pattern it reuses when it
// names none of its own.
func (p *Pattern) ModelText(key string) string {
	for _, pat := range p.chain() {
		m, _ := pat.Manifest.Detection["model"].(map[string]any)
		name, _ := m[key].(string)
		if name == "" || pat.Pack == nil {
			continue
		}
		if body, ok := pat.Pack.Prose[pat.Name+"/"+name]; ok {
			return body
		}
	}
	return ""
}
