package pack

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
)

//go:embed blocks.json
var blocksJSON []byte

// Block is one library block: what it may be named for, and the schema for
// the parameters a pack supplies it.
type Block struct {
	Kind   string             `json:"kind"`
	Params *jsonschema.Schema `json:"params"`

	resolved *jsonschema.Resolved
}

// registry is the block library this binary has.
type registry struct {
	Blocks map[string]*Block `json:"blocks"`
}

var blocks = sync.OnceValues(func() (*registry, error) {
	var r registry
	if err := json.Unmarshal(blocksJSON, &r); err != nil {
		return nil, err
	}
	for name, b := range r.Blocks {
		s := *b.Params
		props := map[string]*jsonschema.Schema{
			"id": {Type: "string"}, "block": {Type: "string"}, "signal": {Type: "string"},
		}
		for k, v := range s.Properties {
			props[k] = v
		}
		s.Properties = props
		res, err := s.Resolve(nil)
		if err != nil {
			return nil, fmt.Errorf("block %s: %w", name, err)
		}
		b.resolved = res
	}
	return &r, nil
})

// BlockNames lists every block this binary has, sorted.
func BlockNames() ([]string, error) {
	r, err := blocks()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(r.Blocks))
	for n := range r.Blocks {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// BlockRef is one place a pattern names a block.
type BlockRef struct {
	Field string `json:"field"`
	Name  string `json:"name"`
}

// Blocks lists every block the pattern names, with the field that names it.
func (p *Pattern) Blocks() []BlockRef {
	var out []BlockRef
	m, _ := p.Raw["pattern"].(map[string]any)
	add := func(field string, v any) {
		switch t := v.(type) {
		case string:
			out = append(out, BlockRef{field, t})
		case map[string]any:
			if name, ok := t["block"].(string); ok {
				out = append(out, BlockRef{field, name})
			}
		}
	}
	add("applies_to", m["applies_to"])
	det, _ := m["detection"].(map[string]any)
	for i, c := range list(det["code"]) {
		add(fmt.Sprintf("detection.code[%d]", i), c)
	}
	add("detection.model", det["model"])
	model, _ := det["model"].(map[string]any)
	for i, e := range list(model["may_cite"]) {
		field := fmt.Sprintf("detection.model.may_cite[%d]", i)
		if name, ok := e.(string); ok {
			out = append(out, BlockRef{field, name})
			continue
		}
		one, _ := e.(map[string]any)
		for name := range one {
			out = append(out, BlockRef{field, name})
		}
	}
	cont, _ := m["continuous"].(map[string]any)
	for i, c := range list(cont["mechanisms"]) {
		add(fmt.Sprintf("continuous.mechanisms[%d]", i), c)
	}
	for i, mo := range list(m["moments"]) {
		one, _ := mo.(map[string]any)
		add(fmt.Sprintf("moments[%d].signal", i), one["signal"])
	}
	f, _ := p.Raw["effects"].(map[string]any)
	for i, e := range list(f["effects"]) {
		one, _ := e.(map[string]any)
		add(fmt.Sprintf("effects[%d].block", i), one["block"])
	}
	return out
}

// checkBlocks refuses a pack naming a block this binary does not have, or
// passing a block a parameter it does not take.
func checkBlocks(p *Pack) error {
	r, err := blocks()
	if err != nil {
		return err
	}
	for _, pat := range p.Patterns {
		where := "patterns/" + pat.Name + "/pattern.yaml"
		m, _ := pat.Raw["pattern"].(map[string]any)
		if err := r.check(where, "applies_to", "check", "block", m["applies_to"]); err != nil {
			return err
		}
		det, _ := m["detection"].(map[string]any)
		for i, c := range list(det["code"]) {
			if err := r.check(where, fmt.Sprintf("detection.code[%d]", i), "check", "block", c); err != nil {
				return err
			}
		}
		if err := r.check(where, "detection.model", "model", "block", det["model"]); err != nil {
			return err
		}
		if err := r.checkMayCite(where, det["model"]); err != nil {
			return err
		}
		cont, _ := m["continuous"].(map[string]any)
		for i, c := range list(cont["mechanisms"]) {
			if err := r.check(where, fmt.Sprintf("continuous.mechanisms[%d]", i), "check", "block", c); err != nil {
				return err
			}
		}
		for i, mo := range list(m["moments"]) {
			if err := r.check(where, fmt.Sprintf("moments[%d]", i), "moment", "signal", mo); err != nil {
				return err
			}
		}
		if err := r.checkEffects(pat); err != nil {
			return err
		}
	}
	return r.checkOutcomes(p)
}

// check validates one object naming a block in key: the block exists, is of
// the kind this slot takes, and the parameters beside it are ones it takes.
func (r *registry) check(where, field, kind, key string, v any) error {
	one, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	name, _ := one[key].(string)
	b, err := r.block(where, field, kind, name)
	if err != nil {
		return err
	}
	if err := b.resolved.Validate(one); err != nil {
		return fmt.Errorf("%s: %s: %s", where, field, readable(err))
	}
	return nil
}

// named validates a bare block name with no parameters beside it.
func (r *registry) named(where, field, kind string, v any) error {
	name, ok := v.(string)
	if !ok {
		return nil
	}
	_, err := r.block(where, field, kind, name)
	return err
}

// block finds a block by name, refusing one of the wrong kind for the slot.
func (r *registry) block(where, field, kind, name string) (*Block, error) {
	b, ok := r.Blocks[name]
	if !ok {
		return nil, fmt.Errorf("%s: %s names block %q, which this CLI does not have", where, field, name)
	}
	if b.Kind != kind {
		return nil, fmt.Errorf("%s: %s names block %q, which is a %s block, not a %s block", where, field, name, b.Kind, kind)
	}
	return b, nil
}

// checkMayCite validates the signal checks a generated pattern lets the model
// name, each a bare name or a single-key map of name to parameters.
func (r *registry) checkMayCite(where string, model any) error {
	m, _ := model.(map[string]any)
	for i, entry := range list(m["may_cite"]) {
		field := fmt.Sprintf("detection.model.may_cite[%d]", i)
		if name, ok := entry.(string); ok {
			if err := r.named(where, field, "signal", name); err != nil {
				return err
			}
			continue
		}
		one, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		for name, params := range one {
			b, err := r.block(where, field, "signal", name)
			if err != nil {
				return err
			}
			p, _ := params.(map[string]any)
			if p == nil {
				p = map[string]any{}
			}
			if err := b.resolved.Validate(p); err != nil {
				return fmt.Errorf("%s: %s: %s", where, field, readable(err))
			}
		}
	}
	return nil
}

// checkEffects validates the savings blocks and signals an effects file names.
func (r *registry) checkEffects(pat *Pattern) error {
	where := "patterns/" + pat.Name + "/effects.yaml"
	f, _ := pat.Raw["effects"].(map[string]any)
	for i, e := range list(f["effects"]) {
		one, _ := e.(map[string]any)
		if err := r.named(where, fmt.Sprintf("effects[%d].block", i), "savings", one["block"]); err != nil {
			return err
		}
		if err := r.named(where, fmt.Sprintf("effects[%d].signal", i), "signal", one["signal"]); err != nil {
			return err
		}
	}
	return nil
}

// checkOutcomes validates the measurement blocks outcomes.yaml names.
func (r *registry) checkOutcomes(p *Pack) error {
	f, _ := p.Raw["outcomes"].(map[string]any)
	for i, o := range list(f["outcomes"]) {
		one, _ := o.(map[string]any)
		field := fmt.Sprintf("outcomes[%d].measure", i)
		name, _ := one["measure"].(string)
		b, err := r.block("outcomes.yaml", field, "measure", name)
		if err != nil {
			return err
		}
		params, _ := one["params"].(map[string]any)
		if params == nil {
			continue
		}
		if err := b.resolved.Validate(params); err != nil {
			return fmt.Errorf("outcomes.yaml: %s: %s", field, readable(err))
		}
	}
	return nil
}

// list reads a YAML sequence, or nothing.
func list(v any) []any {
	s, _ := v.([]any)
	return s
}
