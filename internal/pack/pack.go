// Package pack reads, validates and resolves packs. A pack is data: it names
// library blocks that live in the CLI and supplies their parameters and text.
package pack

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Pack is one validated pack, with its files assembled under the names the
// schema uses.
type Pack struct {
	Source string
	// Installed is false for a pack built into this CLI, whose faults are
	// bugs; an installed pack's faults only drop that pack.
	Installed bool
	// Origin is where the files came from, and Trust what that makes the
	// pack. Both are zero for a set loaded without sources.
	Origin   Origin
	Trust    Trust
	Manifest Manifest
	Groups   []Group
	Patterns []*Pattern
	Prose    map[string]string
	Raw      map[string]any
}

// Manifest is pack.yaml.
type Manifest struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	MinCLI       string   `json:"min_cli"`
	Channel      string   `json:"channel"`
	Description  string   `json:"description"`
	Maintainers  []string `json:"maintainers"`
	Reuses       []Reuse  `json:"reuses"`
	Accent       string   `json:"accent"`
	Announcement string   `json:"announcement"`
	Section      string   `json:"section"`
}

// Reuse is one entry of a manifest's reuses list.
type Reuse struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Group is one entry of groups.yaml.
type Group struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Patterns    []string `json:"patterns"`
}

// Pattern is one directory under patterns/.
type Pattern struct {
	Name     string
	Manifest PatternFile
	Text     TextFile
	Raw      map[string]any
	// Pack is the pack that defines the pattern, so a reusing pattern can
	// read the Markdown the pattern it reuses ships.
	Pack *Pack
	// Base is the pattern this one reuses, once a set has resolved it.
	Base *Pattern
}

// PatternFile is the subset of pattern.yaml the loader exposes; Pattern.Raw
// keeps every field.
type PatternFile struct {
	ID         string              `json:"id"`
	Version    int                 `json:"version"`
	Status     string              `json:"status"`
	Group      string              `json:"group"`
	Rung       int                 `json:"rung"`
	Enabled    *bool               `json:"enabled"`
	Reuses     string              `json:"reuses"`
	Parameters map[string]ParamAdd `json:"parameters"`
	Detection  map[string]any      `json:"detection"`
	Outcomes   []string            `json:"outcomes"`
}

// ParamAdd is an extension to a reused pattern's parameter.
type ParamAdd struct {
	Add []any `json:"add"`
}

// TextFile is patterns/<name>/text.yaml.
type TextFile struct {
	Name        string            `json:"name"`
	Summary     string            `json:"summary"`
	PreviewNote string            `json:"preview_note"`
	Report      map[string]string `json:"report"`
	NextStep    string            `json:"next_step"`
	Advice      string            `json:"advice"`
	Interrupt   string            `json:"interrupt"`
	FixPrompt   string            `json:"fix_prompt"`
}

// dataFiles are the pack files the schema validates, by the key it uses.
var dataFiles = map[string]string{
	"pack.yaml":     "pack",
	"groups.yaml":   "groups",
	"outcomes.yaml": "outcomes",
	"progress.yaml": "progress",
}

// patternFiles are the per-pattern files the schema validates.
var patternFiles = map[string]string{
	"pattern.yaml": "pattern",
	"text.yaml":    "text",
	"kinds.yaml":   "kinds",
	"effects.yaml": "effects",
	"writes.yaml":  "writes",
}

// Enabled reports whether the pattern runs; absent means it does.
func (p *Pattern) Enabled() bool {
	return p.Manifest.Enabled == nil || *p.Manifest.Enabled
}

// Preview reports whether the pattern is labeled preview and kept local.
func (p *Pattern) Preview() bool {
	return p.Manifest.Status == "preview" || (p.Base != nil && p.Base.Preview())
}

// LoadDir reads and validates the pack in dir.
func LoadDir(dir string) (*Pack, error) {
	return Load(os.DirFS(dir), ".", dir)
}

// Load reads and validates one pack rooted at root within fsys. Nothing is
// returned unless every file read, validated and resolved.
func Load(fsys fs.FS, root, source string) (*Pack, error) {
	assembled, prose, err := read(fsys, root, source)
	if err != nil {
		return nil, err
	}
	if err := checkCLIVersion(minCLI(assembled)); err != nil {
		return nil, fmt.Errorf("%s/pack.yaml: %w", source, err)
	}
	if err := Validate(assembled); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	p, err := decode(assembled)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	p.Source, p.Prose, p.Raw = source, prose, assembled
	if err := checkBlocks(p); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	if err := checkRefs(p); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return p, nil
}

// minCLI reads pack.yaml's min_cli before the schema runs, so a pack built
// for a newer CLI says so instead of failing on a field this build lacks.
func minCLI(assembled map[string]any) string {
	m, _ := assembled["pack"].(map[string]any)
	v, _ := m["min_cli"].(string)
	return v
}

// read assembles a pack directory into the single value the schema describes,
// and returns the Markdown files beside it.
func read(fsys fs.FS, root, source string) (map[string]any, map[string]string, error) {
	assembled, prose := map[string]any{}, map[string]string{}
	for name, key := range dataFiles {
		v, found, err := readYAML(fsys, path.Join(root, name), source+"/"+name)
		if err != nil {
			return nil, nil, err
		}
		if found {
			assembled[key] = v
		}
	}
	if _, ok := assembled["pack"]; !ok {
		return nil, nil, fmt.Errorf("%s: no pack.yaml", source)
	}
	if err := readProse(fsys, root, "", prose); err != nil {
		return nil, nil, err
	}
	entries, err := fs.ReadDir(fsys, path.Join(root, "patterns"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	patterns := map[string]any{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := path.Join(root, "patterns", e.Name())
		one := map[string]any{}
		for name, key := range patternFiles {
			v, found, err := readYAML(fsys, path.Join(dir, name), source+"/patterns/"+e.Name()+"/"+name)
			if err != nil {
				return nil, nil, err
			}
			if found {
				one[key] = v
			}
		}
		cases, found, err := readCases(fsys, path.Join(dir, "eval", "cases.jsonl"), source+"/patterns/"+e.Name()+"/eval/cases.jsonl")
		if err != nil {
			return nil, nil, err
		}
		if found {
			one["cases"] = cases
		}
		if err := readProse(fsys, dir, e.Name()+"/", prose); err != nil {
			return nil, nil, err
		}
		patterns[e.Name()] = one
	}
	if len(patterns) > 0 {
		assembled["patterns"] = patterns
	}
	return assembled, prose, nil
}

// readProse reads the Markdown beside a pack or pattern, keyed by prefix+name.
func readProse(fsys fs.FS, dir, prefix string, into map[string]string) error {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		b, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		into[prefix+e.Name()] = string(b)
	}
	return nil
}

// readYAML decodes one YAML file, reporting whether it was there at all.
// where is the path an error names.
func readYAML(fsys fs.FS, name, where string) (any, bool, error) {
	b, err := fs.ReadFile(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var v any
	if err := yaml.Unmarshal(b, &v); err != nil {
		return nil, false, fmt.Errorf("%s: %w", where, err)
	}
	return v, true, nil
}

// readCases decodes eval/cases.jsonl, one object per line.
func readCases(fsys fs.FS, name, where string) ([]any, bool, error) {
	b, err := fs.ReadFile(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var out []any
	for i, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			return nil, false, fmt.Errorf("%s line %d: %w", where, i+1, err)
		}
		out = append(out, v)
	}
	return out, true, nil
}

// decode turns the assembled value into the typed pack.
func decode(assembled map[string]any) (*Pack, error) {
	b, err := json.Marshal(assembled)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Pack   Manifest `json:"pack"`
		Groups struct {
			Groups []Group `json:"groups"`
		} `json:"groups"`
		Patterns map[string]struct {
			Pattern PatternFile `json:"pattern"`
			Text    TextFile    `json:"text"`
		} `json:"patterns"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	p := &Pack{Manifest: doc.Pack, Groups: doc.Groups.Groups}
	raw, _ := assembled["patterns"].(map[string]any)
	for name, d := range doc.Patterns {
		one, _ := raw[name].(map[string]any)
		p.Patterns = append(p.Patterns, &Pattern{Name: name, Manifest: d.Pattern, Text: d.Text, Raw: one, Pack: p})
	}
	sort.Slice(p.Patterns, func(i, j int) bool { return p.Patterns[i].Name < p.Patterns[j].Name })
	return p, nil
}

// checkRefs refuses a pack naming a file, a group or a list that is not
// there.
func checkRefs(p *Pack) error {
	if p.Manifest.Announcement != "" {
		if _, ok := p.Prose[p.Manifest.Announcement]; !ok {
			return fmt.Errorf("pack.yaml: announcement names %s, which is not in the pack", p.Manifest.Announcement)
		}
	}
	groups := map[string]bool{}
	for _, g := range p.Groups {
		groups[g.ID] = true
	}
	for _, pat := range p.Patterns {
		where := fmt.Sprintf("patterns/%s/pattern.yaml", pat.Name)
		if g := pat.Manifest.Group; g != "" && !groups[g] {
			return fmt.Errorf("%s: group %s is not one groups.yaml defines", where, g)
		}
		model, _ := pat.Manifest.Detection["model"].(map[string]any)
		for _, key := range []string{"prompt", "agents"} {
			name, _ := model[key].(string)
			if name == "" {
				continue
			}
			if _, ok := p.Prose[pat.Name+"/"+name]; !ok {
				return fmt.Errorf("%s: detection.model.%s names %s, which is not in the pattern", where, key, name)
			}
		}
		if err := checkPlaceholders(where, p, pat, model); err != nil {
			return err
		}
		for _, key := range []string{"kinds", "effects"} {
			name, _ := model[key].(string)
			if name == "" {
				continue
			}
			if name != key+".yaml" || pat.Raw[key] == nil {
				return fmt.Errorf("%s: detection.model.%s names %s, which is not a file in the pattern", where, key, name)
			}
		}
		if err := checkWrites(pat, model); err != nil {
			return err
		}
	}
	return nil
}

// checkWrites refuses a written field drawn from a list the pattern does not
// have.
func checkWrites(pat *Pattern, model map[string]any) error {
	writes, _ := pat.Raw["writes"].(map[string]any)
	items, _ := writes["items"].(map[string]any)
	fields, _ := items["fields"].(map[string]any)
	for name, f := range fields {
		one, _ := f.(map[string]any)
		from, _ := one["one_of"].(string)
		switch {
		case from == "":
			continue
		case from == "may_cite" && model["may_cite"] != nil:
			continue
		case from != "may_cite" && pat.Raw[from] != nil:
			continue
		}
		return fmt.Errorf("patterns/%s/writes.yaml: %s draws from %s, which this pattern does not have", pat.Name, name, from)
	}
	return nil
}

// checkCLIVersion refuses a pack built for a newer CLI. A build with no
// release version, such as a dev build, refuses nothing.
func checkCLIVersion(lowest string) error {
	if lowest == "" {
		return nil
	}
	want, ok := semver(lowest)
	if !ok {
		return nil
	}
	have, ok := semver(buildVersion())
	if !ok {
		return nil
	}
	for i := range want {
		if have[i] != want[i] {
			if have[i] < want[i] {
				return fmt.Errorf("min_cli: this pack needs CLI %s, this is %s", lowest, buildVersion())
			}
			return nil
		}
	}
	return nil
}

// semver splits major.minor.patch, reporting whether it was one.
func semver(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	v = strings.SplitN(strings.SplitN(v, "+", 2)[0], "-", 2)[0]
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// placeholders are what the CLI fills into a judge prompt: the vocabularies
// it owns, what its effects mean, and the limits it enforces. A prompt that
// drops one is refused. {{max_wait}} is filled in where a prompt writes it,
// but the CLI's inputs list already carries it, as it does {{inputs}}.
var placeholders = []string{"{{effects}}", "{{kinds}}", "{{signals}}", "{{max}}", "{{min_occurrences}}", "{{min_sessions}}"}

// checkPlaceholders refuses a judge prompt that leaves out anything the CLI
// fills in, and one that ignores the agents file the block names.
func checkPlaceholders(where string, p *Pack, pat *Pattern, model map[string]any) error {
	name, _ := model["prompt"].(string)
	if name == "" {
		return nil
	}
	body := p.Prose[pat.Name+"/"+name]
	for _, ph := range placeholders {
		if !strings.Contains(body, ph) {
			return fmt.Errorf("%s: detection.model.prompt %s leaves out %s, which the CLI fills in", where, name, ph)
		}
	}
	agents, _ := model["agents"].(string)
	if agents != "" && !strings.Contains(body, "{{agents}}") {
		return fmt.Errorf("%s: detection.model names agents %s, but the prompt %s has no {{agents}} to put it in", where, agents, name)
	}
	return nil
}
