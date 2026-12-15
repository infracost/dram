package pack

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/infracost/dram/version"
)

//go:embed schema.json
var schemaJSON []byte

// fileDefs maps a pack-level file's key to the schema definition for it.
var fileDefs = map[string]string{
	"pack":     "packFile",
	"groups":   "groupsFile",
	"outcomes": "outcomesFile",
	"progress": "progressFile",
}

// patternDefs maps a per-pattern file's key to its schema definition.
var patternDefs = map[string]string{
	"pattern": "patternFile",
	"text":    "textFile",
	"kinds":   "kindsFile",
	"effects": "effectsFile",
	"writes":  "writesFile",
}

// chain matches the library's nested "validating <path>: " prefixes, whose
// paths name the field at fault.
var chain = regexp.MustCompile(`validating ([^:]*): `)

// property pulls a field name out of one of those schema paths.
var property = regexp.MustCompile(`/properties/([A-Za-z0-9_]+)`)

// notMatching is the library's wording for a failed pattern.
var notMatching = regexp.MustCompile(`^pattern: (.*) does not match regular expression (.*)$`)

// extraProps pulls the property names out of the library's unknown-field error.
var extraProps = regexp.MustCompile(`unexpected additional properties \[?"?([^\]"]+)`)

var resolvers sync.Map

// SchemaJSON is the published schema a pack validates against.
func SchemaJSON() []byte { return schemaJSON }

// Validate checks an assembled pack file by file, so an error names the file
// it came from. Unknown fields are refused.
func Validate(assembled map[string]any) error {
	for _, key := range sorted(fileDefs) {
		v, ok := assembled[key]
		if !ok {
			continue
		}
		if err := validateAs(fileDefs[key], v); err != nil {
			return fmt.Errorf("%s.yaml: %w", key, err)
		}
	}
	patterns, _ := assembled["patterns"].(map[string]any)
	for _, name := range sortedAny(patterns) {
		one, _ := patterns[name].(map[string]any)
		for _, key := range sorted(patternDefs) {
			v, ok := one[key]
			if !ok {
				continue
			}
			if err := validateAs(patternDefs[key], v); err != nil {
				return fmt.Errorf("patterns/%s/%s.yaml: %w", name, key, err)
			}
		}
		if err := noGrades(one["text"]); err != nil {
			return fmt.Errorf("patterns/%s/text.yaml: %w", name, err)
		}
		for i, c := range list(one["cases"]) {
			if err := validateAs("caseLine", c); err != nil {
				return fmt.Errorf("patterns/%s/eval/cases.jsonl line %d: %w", name, i+1, err)
			}
		}
		// Last, so a file's own error is reported before the directory's.
		if err := validateAs("patternDir", one); err != nil {
			return fmt.Errorf("patterns/%s: %w", name, err)
		}
	}
	return nil
}

// gradeWords are what a person-facing slot may not say: a report names
// patterns and counts cases, and never grades, scores or ranks anyone.
var gradeWords = regexp.MustCompile(`(?i)\b(grade|score|rank)\b|%`)

// proposalGrades is gradeWords for text a model writes. Its change can hold
// shell such as date +%F, so only a % after a number grades.
var proposalGrades = regexp.MustCompile(`(?i)\b(grade|score|rank)\b|\d+\s*%`)

// GradeWord is the first grade word in text a model wrote for a
// person-facing slot, or "" when it has none.
func GradeWord(s string) string { return proposalGrades.FindString(s) }

// noGrades refuses grade words in the slots a person reads. fix_prompt is
// written for an agent and is exempt.
func noGrades(text any) error {
	t, _ := text.(map[string]any)
	fields := map[string]any{"summary": t["summary"], "next_step": t["next_step"], "advice": t["advice"], "interrupt": t["interrupt"]}
	report, _ := t["report"].(map[string]any)
	for k, v := range report {
		fields["report."+k] = v
	}
	for _, field := range sortedAny(fields) {
		s, _ := fields[field].(string)
		if m := gradeWords.FindString(s); m != "" {
			return withField(field, fmt.Sprintf("%q grades the person; say what happened and how often instead", m))
		}
	}
	return nil
}

// CLIVersion is what min_cli is compared against. A build with no release
// version, such as a dev build, refuses no pack.
var CLIVersion = version.Version

func buildVersion() string { return CLIVersion }

// validateAs checks one value against a definition in the published schema.
func validateAs(def string, v any) error {
	rs, err := resolverFor(def)
	if err != nil {
		return err
	}
	if err := rs.Validate(v); err != nil {
		return readable(err)
	}
	return nil
}

// resolverFor builds a document whose root is one definition, so the rest of
// the schema's refs still resolve.
func resolverFor(def string) (*jsonschema.Resolved, error) {
	if got, ok := resolvers.Load(def); ok {
		r, _ := got.(*jsonschema.Resolved)
		return r, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(schemaJSON, &doc); err != nil {
		return nil, fmt.Errorf("read the pack schema: %w", err)
	}
	defs, _ := doc["$defs"].(map[string]any)
	if _, ok := defs[def]; !ok {
		return nil, fmt.Errorf("the pack schema has no definition %q", def)
	}
	root := map[string]any{"$ref": "#/$defs/" + def, "$defs": defs}
	b, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	r, err := s.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("read the pack schema: %w", err)
	}
	resolvers.Store(def, r)
	return r, nil
}

// readable turns a validation error into the field at fault and the one
// thing that is wrong with it.
func readable(err error) error {
	raw := err.Error()
	msg := strings.TrimSpace(chain.ReplaceAllString(raw, ""))
	if m := extraProps.FindStringSubmatch(msg); m != nil {
		return withField(fieldOf(raw), fmt.Sprintf("unknown field %q", strings.TrimSpace(m[1])))
	}
	if m := notMatching.FindStringSubmatch(msg); m != nil {
		msg = m[1] + " does not match " + strings.Trim(m[2], `"`)
	}
	return withField(fieldOf(raw), msg)
}

// fieldOf reads the dotted field path out of the library's schema paths. Each
// one is absolute, so the deepest that names fields is the whole path.
func fieldOf(raw string) string {
	var parts []string
	for _, m := range chain.FindAllStringSubmatch(raw, -1) {
		var here []string
		for _, p := range property.FindAllStringSubmatch(m[1], -1) {
			here = append(here, p[1])
		}
		if len(here) > len(parts) {
			parts = here
		}
	}
	return strings.Join(parts, ".")
}

func withField(field, msg string) error {
	if field == "" {
		return fmt.Errorf("%s", msg)
	}
	return fmt.Errorf("%s: %s", field, msg)
}

func sorted(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedAny(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
