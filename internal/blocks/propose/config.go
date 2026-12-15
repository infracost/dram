package propose

import (
	"slices"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/store"
)

// Config is what a pattern says about proposing: its evidence bar, when a fix
// is judged, its kinds and the signals it lets the model name.
type Config struct {
	// The pattern the call runs for. Every record it produces is stamped
	// with these, so a status outlives the run that found it.
	PackID      string
	PackVersion string
	// PackTrust is the producing pack's standing, so the budget share can
	// tell a built-in pack from an added one without reading its id.
	PackTrust      string
	PatternID      string
	PatternVersion int
	MinOccurrences int
	MinSessions    int
	// AfterSessions is how many sessions must run after a fix starts before
	// its signal judges it, and FallsByPercent how far the rate must fall.
	AfterSessions  int
	FallsByPercent int
	Kinds          []Kind
	// Prompt is the pattern's judge.md, with the CLI's placeholders still
	// in it, and Agents the Markdown its {{agents}} holds.
	Prompt string
	Agents string
	// MayCite are the signal types the model may name, in the order the
	// prompt lists them. None named is the whole catalogue.
	MayCite []string
	// Effects are the effect ids the pattern declares, less any the CLI has
	// no savings block for.
	Effects []string
	// MaxItems is how many items one call may propose and WindowDays how
	// many days of history it reads.
	MaxItems   int
	WindowDays int
	// Inputs are the data sections the call reads, in the order the prompt
	// writes them, and Effort the reasoning effort it runs at.
	Inputs []string
	Effort string
	// Limits are the longest each written field may be, never longer than
	// the CLI's own limits.
	Limits     Limits
	Thresholds Thresholds
}

// Kind is one sort of change a pattern may propose: what the model writes,
// what a list shows it under, and how the prompt describes it.
type Kind struct{ ID, Tag, Help string }

// Limits are the longest, in runes, each free-text field of an item may be.
type Limits struct{ Title, Unit, Problem, Change int }

// maxWindowDays is the most history a pattern may ask for, the bound
// settings puts on days.
const maxWindowDays = 3650

// efforts are the reasoning efforts a pattern may name, lowest first.
var efforts = []string{"low", "medium", "high"}

// Defaults are the values a pattern that says nothing gets.
func Defaults() Config {
	return Config{
		MinOccurrences: 3, MinSessions: 2, AfterSessions: 3, FallsByPercent: 50,
		Effects: effects, MaxItems: maxProposals,
		WindowDays: int(history.Window / (24 * time.Hour)),
		Inputs:     allInputs, Effort: proposeEffort,
		Limits:     Limits{Title: maxProposalTitle, Unit: maxUnit, Problem: maxProblem, Change: maxChange},
		Thresholds: defaultThresholds(),
	}
}

// ConfigFrom reads a pattern's verify, confirm, kinds and may_cite, filling
// in Defaults for what it leaves out. The pack was validated at install.
func ConfigFrom(pat *pack.Pattern) Config {
	c := Defaults()
	c.PatternID, c.PatternVersion = pat.Manifest.ID, pat.Manifest.Version
	if pat.Pack != nil {
		c.PackID, c.PackVersion = pat.Pack.Manifest.ID, pat.Pack.Manifest.Version
		c.PackTrust = string(pat.Pack.Trust)
	}
	c.Prompt, c.Agents = pat.ModelText("prompt"), pat.ModelText("agents")
	if v := pat.Section("verify"); v != nil {
		c.MinOccurrences = positive(v["min_occurrences"], c.MinOccurrences)
		c.MinSessions = positive(v["min_sessions"], c.MinSessions)
	}
	if v := pat.Section("confirm"); v != nil {
		c.AfterSessions = positive(v["after_sessions"], c.AfterSessions)
		c.FallsByPercent = positive(v["fixed_when_rate_falls_by_percent"], c.FallsByPercent)
	}
	for _, e := range listOf(pat.File("kinds")["kinds"]) {
		one, _ := e.(map[string]any)
		id, _ := one["id"].(string)
		tag, _ := one["tag"].(string)
		help, _ := one["help"].(string)
		if id == "" {
			continue
		}
		if tag == "" {
			tag = id
		}
		c.Kinds = append(c.Kinds, Kind{ID: id, Tag: tag, Help: help})
	}
	m := pat.ModelBlock()
	c.MaxItems = min(positive(m["max_items"], c.MaxItems), maxProposals)
	c.WindowDays = min(positive(m["window_days"], c.WindowDays), maxWindowDays)
	if declared := effectIDs(pat); len(declared) > 0 {
		c.Effects = declared
	}
	listed := listOf(m["input"])
	if in := slices.DeleteFunc(slices.Clone(allInputs), func(in string) bool { return !slices.Contains(listed, any(in)) }); len(in) > 0 {
		c.Inputs = in
	}
	// A pack may lower the effort, never raise it: the budget is sized for
	// the CLI's own.
	if e, _ := m["effort"].(string); slices.Contains(efforts, e) && slices.Index(efforts, e) < slices.Index(efforts, c.Effort) {
		c.Effort = e
	}
	fields, _ := pat.File("writes")["items"].(map[string]any)
	fields, _ = fields["fields"].(map[string]any)
	for name, limit := range map[string]*int{"title": &c.Limits.Title, "unit": &c.Limits.Unit, "problem": &c.Limits.Problem, "change": &c.Limits.Change} {
		f, _ := fields[name].(map[string]any)
		*limit = min(positive(f["max_length"], *limit), *limit)
	}
	for _, e := range listOf(m["may_cite"]) {
		// An entry is either the signal's name or a single-key map of it to
		// the parameters the pack tunes it with.
		if name, ok := e.(string); ok {
			c.MayCite = append(c.MayCite, name)
			continue
		}
		one, _ := e.(map[string]any)
		for name, params := range one {
			c.MayCite = append(c.MayCite, name)
			c.Thresholds.tune(name, params)
		}
	}
	c.Effects = slices.DeleteFunc(slices.Clone(c.Effects), func(e string) bool {
		s, ok := effectSignal[e]
		return ok && !slices.Contains(c.signalNames(), s)
	})
	return c
}

// tune sets the threshold one may_cite entry's parameter names.
func (t *Thresholds) tune(signal string, params any) {
	p, _ := params.(map[string]any)
	for _, st := range signalTypes {
		if st.name == signal && st.param != "" {
			n := st.tuned(t)
			*n = positive(p[st.param], *n)
		}
	}
}

// positive is v as a count, or fallback when it is absent or not one. A
// pattern read from YAML gives an int, one read back from JSON a float64.
func positive(v any, fallback int) int {
	switch n := v.(type) {
	case int:
		if n > 0 {
			return n
		}
	case float64:
		if n > 0 {
			return int(n)
		}
	}
	return fallback
}

// listOf is a YAML list, or nothing.
func listOf(v any) []any {
	out, _ := v.([]any)
	return out
}

// kindNames are the ids the model may write, in the order the prompt lists
// them.
func (c Config) kindNames() []string {
	out := make([]string, 0, len(c.Kinds))
	for _, k := range c.Kinds {
		out = append(out, k.ID)
	}
	return out
}

// tag is what a kind of recommendation is called where a list shows it. A
// kind the pattern does not name is shown as it is written.
func (c Config) tag(kind string) string {
	if i := slices.IndexFunc(c.Kinds, func(k Kind) bool { return k.ID == kind }); i >= 0 {
		return c.Kinds[i].Tag
	}
	return kind
}

// signals are the signal types the model may name, in the order the prompt
// lists them. A pattern that names none offers the whole catalogue.
func (c Config) signals() []signalType {
	if len(c.MayCite) == 0 {
		return signalTypes
	}
	out := make([]signalType, 0, len(c.MayCite))
	for _, name := range c.MayCite {
		if i := slices.IndexFunc(signalTypes, func(t signalType) bool { return t.name == name }); i >= 0 {
			out = append(out, signalTypes[i])
		}
	}
	return out
}

// signalNames are the signal types the model may name.
func (c Config) signalNames() []string {
	types := c.signals()
	out := make([]string, 0, len(types))
	for _, t := range types {
		out = append(out, t.name)
	}
	return out
}

// effectIDs are the effect ids the pattern's effects.yaml declares, less any
// the CLI has no savings block for.
func effectIDs(pat *pack.Pattern) []string {
	out := []string{}
	for _, e := range listOf(pat.File("effects")["effects"]) {
		one, _ := e.(map[string]any)
		if id, _ := one["id"].(string); slices.Contains(effects, id) {
			out = append(out, id)
		}
	}
	return out
}

// owns reports whether a saved record came from this pattern. One state
// directory holds every model pattern's candidates.
func (c Config) owns(i store.Recommendation) bool {
	return i.PackID == c.PackID && i.PatternID == c.PatternID
}

// callKey names one pattern's call for an account, so two model patterns do
// not overwrite each other's record of what they last read.
func (c Config) callKey(account string) string {
	return c.PackID + "\x00" + c.PatternID + "\x00" + account
}

// Configs are the model patterns' configurations by pattern id. One list
// joins every pack's records, so each is read with its own pattern's.
type Configs map[string]Config

// tag is how a record's kind reads, under the pattern that made it.
func (c Configs) tag(i store.Recommendation) string {
	return c[i.PatternID].tag(i.Kind)
}
