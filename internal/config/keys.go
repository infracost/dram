package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/shopspring/decimal"
)

// Key is one dotted setting: a leaf field of Settings.
type Key struct {
	Name, Help, kind string
	Main, strict     bool
	index            []int
}

var keys = keysOf(reflect.TypeFor[Settings](), "", nil)

// retired are settings an earlier build of this version wrote and this one no
// longer has. They are dropped in silence: nobody typed them by hand.
var retired = []string{"notify.enabled"}

func keysOf(t reflect.Type, prefix string, index []int) []Key {
	out := []Key{}
	for i := range t.NumField() {
		f := t.Field(i)
		part, ok := f.Tag.Lookup("key")
		k := Key{Name: strings.Trim(prefix+"."+part, "."), Help: f.Tag.Get("help"), kind: f.Tag.Get("kind"), Main: f.Tag.Get("main") != "", strict: f.Tag.Get("strict") != "", index: append(slices.Clone(index), i)}
		switch {
		case !ok:
		case f.Type.Kind() == reflect.Struct && f.Type != reflect.TypeFor[decimal.Decimal]():
			out = append(out, keysOf(f.Type, k.Name, k.index)...)
		default:
			out = append(out, k)
		}
	}
	return out
}

// Keys lists every setting in display order.
func Keys() []Key { return slices.Clone(keys) }

// Lookup finds a setting by its dotted name.
func Lookup(name string) (Key, error) {
	if i := slices.IndexFunc(keys, func(k Key) bool { return k.Name == name }); i >= 0 {
		return keys[i], nil
	}
	return Key{}, fmt.Errorf("unknown setting %s; run %s config list", name, CommandName)
}

var (
	types = map[string]string{"*string": "text", "*[]string": "list", "*int": "integer", "*bool": "true|false", "*time.Duration": "duration", "*decimal.Decimal": "number"}
	wants = map[string]string{"integer": "an integer", "true|false": "true or false", "duration": "a duration such as 30m or 6h", "number": "a number"}
)

// Type names the values the setting takes.
func (k Key) Type() string {
	if k.kind != "" && k.kind != "csv" {
		return k.kind
	}
	return types[fmt.Sprintf("%T", k.field(&Settings{}))]
}

func (k Key) value(s *Settings) reflect.Value { return reflect.ValueOf(s).Elem().FieldByIndex(k.index) }

func (k Key) field(s *Settings) any { return k.value(s).Addr().Interface() }

// Value is the setting's value in s: a string, int, bool, []string,
// time.Duration or decimal.Decimal.
func (k Key) Value(s *Settings) any { return k.value(s).Interface() }

// Default is the setting's value when nothing is saved.
func (k Key) Default() any { return k.Value(Defaults()) }

// IsSet reports whether the named setting differs from its default.
func (s *Settings) IsSet(name string) bool {
	k, err := Lookup(name)
	return err == nil && Format(k.Value(s)) != Format(k.Default())
}

// Set parses values for the named setting into a new value and checks the
// settings with it, changing s only when both succeed. A list takes every
// value, or one JSON array; other settings take exactly one. An empty value
// returns the default.
func (s *Settings) Set(name string, values ...string) error {
	k, err := Lookup(name)
	if err != nil {
		return err
	}
	if len(values) == 1 && strings.TrimSpace(values[0]) == "" {
		k.value(s).Set(k.value(Defaults()))
		s.repaired(k.Name)
		return nil
	}
	raw, err := k.parse(values)
	if err != nil {
		return err
	}
	v, err := k.decode(raw)
	if err != nil {
		return fmt.Errorf("%s must be %s", k.Name, wants[k.Type()])
	}
	next := *s
	k.value(&next).Set(v)
	if err := next.check(); err != nil {
		return err
	}
	*s = next
	s.repaired(k.Name)
	return nil
}

// repaired forgets the bad saved value of the named setting, or of the
// section holding it, once the setting is given a value.
func (s *Settings) repaired(name string) {
	for b := range s.broken {
		if b == name || strings.HasPrefix(name, b+".") {
			delete(s.broken, b)
		}
	}
}

// Unset returns the named setting to its default, or removes an unknown
// setting that stopped the settings from loading.
func (s *Settings) Unset(name string) error {
	if _, broken := s.broken[name]; broken {
		if _, err := Lookup(name); err != nil {
			delete(s.broken, name)
			return nil
		}
	}
	return s.Set(name, "")
}

// parse turns command-line values into the JSON the settings file holds.
func (k Key) parse(values []string) ([]byte, error) {
	if _, list := k.field(&Settings{}).(*[]string); !list {
		if len(values) != 1 {
			return nil, fmt.Errorf("%s takes one %s value", k.Name, k.Type())
		}
		v, err := k.clean(values[0])
		if err != nil {
			return nil, err
		}
		var parsed any = v
		switch k.Type() {
		case "integer":
			parsed, err = strconv.Atoi(v)
		case "true|false":
			parsed, err = strconv.ParseBool(v)
		}
		if err != nil {
			return nil, fmt.Errorf("%s must be %s", k.Name, wants[k.Type()])
		}
		return json.Marshal(parsed)
	}
	items := []string{}
	switch {
	case len(values) == 1 && strings.HasPrefix(strings.TrimSpace(values[0]), "["):
		if json.Unmarshal([]byte(values[0]), &items) != nil {
			return nil, fmt.Errorf("%s: a JSON value must be an array of strings", k.Name)
		}
	case k.kind == "csv":
		items = strings.Split(strings.Join(values, ","), ",")
	default:
		items = values
	}
	out := []string{}
	for _, item := range items {
		if k.kind != "" {
			item, _ = k.clean(item)
		}
		if item != "" {
			out = append(out, item)
		}
	}
	return json.Marshal(out)
}

// clean trims a value and normalizes switches, paths and executables.
func (k Key) clean(v string) (string, error) {
	switch v = strings.TrimSpace(v); {
	case v == "":
	case k.kind == "path" || k.kind == "paths":
		return fsutil.Absolute(v), nil
	case k.kind == "executable":
		path, err := exec.LookPath(v)
		if err != nil {
			return "", fmt.Errorf("%s %s: not an executable file", k.Name, v)
		}
		return filepath.Abs(path)
	case k.kind == "on|off":
		v = strings.ToLower(v)
		if w, ok := map[string]string{"true": "on", "yes": "on", "false": "off", "no": "off"}[v]; ok {
			return w, nil
		}
	case k.Type() == "true|false":
		return strings.ToLower(v), nil
	}
	return v, nil
}

// decode reads the setting's JSON form, where a duration is text, into a new
// value, so a failure leaves no partial value behind.
func (k Key) decode(raw []byte) (reflect.Value, error) {
	v := reflect.New(k.value(&Settings{}).Type())
	var err error
	switch d, ok := v.Interface().(*time.Duration); {
	case string(raw) == "null":
		err = fmt.Errorf("null")
	case ok:
		var text string
		if err = json.Unmarshal(raw, &text); err == nil {
			*d, err = time.ParseDuration(text)
		}
	default:
		err = json.Unmarshal(raw, v.Interface())
	}
	return v.Elem(), err
}

// Format renders a setting's value for display and for the settings file.
func Format(v any) string {
	switch x := v.(type) {
	case []string:
		return strings.Join(x, ",")
	case time.Duration:
		s := x.String()
		if strings.HasSuffix(s, "m0s") {
			s = s[:len(s)-2]
		}
		if strings.HasSuffix(s, "h0m") {
			s = s[:len(s)-2]
		}
		return s
	}
	return fmt.Sprint(v)
}

// encode nests the settings that differ from their defaults by their dotted
// names, then the bad saved values of strict settings nothing has replaced.
func (s *Settings) encode() map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if !s.IsSet(k.Name) {
			continue
		}
		v := k.Value(s)
		switch v.(type) {
		case time.Duration, decimal.Decimal:
			v = Format(v)
		}
		nest(out, k.Name, v)
	}
	for _, name := range slices.Sorted(maps.Keys(s.broken)) {
		nest(out, name, s.broken[name])
	}
	return out
}

// nest puts v at the dotted name in out, unless something is already there.
func nest(out map[string]any, name string, v any) {
	m, parts := out, strings.Split(name, ".")
	for _, p := range parts[:len(parts)-1] {
		if m[p] == nil {
			m[p] = map[string]any{}
		}
		child, ok := m[p].(map[string]any)
		if !ok {
			return
		}
		m = child
	}
	if _, taken := m[parts[len(parts)-1]]; !taken {
		m[parts[len(parts)-1]] = v
	}
}

// decode reads the nested settings encode wrote into s, which holds valid
// settings. It skips an unknown setting and keeps s's value for one that does
// not decode or check, so one bad entry cannot stop every command, and
// returns a problem for each. A strict setting fails closed instead: its
// problem is returned in refused, since its default could read or analyze
// more than was chosen, and its saved value is kept in s.broken. So is a
// section holding strict settings that is not an object.
func (s *Settings) decode(saved map[string]any) (problems, refused []string) {
	flat := map[string]any{}
	flatten("", saved, flat)
	for _, name := range slices.Sorted(maps.Keys(flat)) {
		problem, strict := s.decodeOne(name, flat[name])
		switch {
		case problem == "":
		case strict:
			if s.broken == nil {
				s.broken = map[string]any{}
			}
			s.broken[name] = flat[name]
			refused = append(refused, problem)
		default:
			problems = append(problems, problem)
		}
	}
	return problems, refused
}

// decodeOne sets one saved setting in s, or says what is wrong with it and
// whether it is strict.
func (s *Settings) decodeOne(name string, saved any) (problem string, strict bool) {
	k, err := Lookup(name)
	if err != nil {
		switch {
		case slices.Contains(retired, name):
			return "", false
		case slices.ContainsFunc(keys, func(k Key) bool { return k.strict && strings.HasPrefix(k.Name, name+".") }):
			return fmt.Sprintf("%s is not a valid section", name), true
		case strictUnknown(name):
			return fmt.Sprintf("unknown setting %s", name), true
		}
		return fmt.Sprintf("unknown setting %s is ignored", name), false
	}
	raw, _ := json.Marshal(saved)
	v, err := k.decode(raw)
	if err != nil {
		return fmt.Sprintf("%s is not a valid %s value", k.Name, k.Type()), k.strict
	}
	next := *s
	k.value(&next).Set(v)
	if err := next.check(); err != nil {
		return err.Error(), k.strict
	}
	*s = next
	return "", false
}

// strictUnknown reports whether an unknown setting was probably meant to
// limit what is read, so ignoring it could read more than was chosen: any
// name under work, a history location name under an agent, such as a
// misspelled locations or a legacy build's home, roots or config_dir, and
// an unknown top-level name that looks like one holding strict settings,
// such as exclude_session or source.
func strictUnknown(name string) bool {
	p := strings.Split(name, ".")
	if p[0] == "work" {
		return true
	}
	if !slices.ContainsFunc(keys, func(k Key) bool { return k.Name == p[0] || strings.HasPrefix(k.Name, p[0]+".") }) {
		for _, k := range keys {
			top, _, _ := strings.Cut(k.Name, ".")
			if k.strict && looksLike(strings.ToLower(p[0]), top) {
				return true
			}
		}
	}
	return len(p) == 3 && p[0] == "agents" && slices.Contains(Agents, p[1]) &&
		(strings.Contains(p[2], "location") || slices.Contains([]string{"home", "roots", "config_dir"}, p[2]))
}

// looksLike reports whether name reads as a mistyped or shortened top: a
// truncation of at least four letters, an extension of a long name, or one
// typo (two for names over six letters). Short names like work and agents
// need a close match, so unrelated keys such as workers or events only warn.
func looksLike(name, top string) bool {
	switch {
	case len(name) >= 4 && strings.HasPrefix(top, name):
		return true
	case len(top) > 6 && strings.HasPrefix(name, top):
		return true
	case len(top) > 6:
		return editDistance(name, top) <= 2
	}
	return editDistance(name, top) <= 1
}

// editDistance is the number of single-byte insertions, deletions,
// substitutions and adjacent swaps that turn a into b.
func editDistance(a, b string) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// flatten names each saved value by its dotted name. An object saved where a
// setting belongs stays whole, so it reads as a bad value of that setting.
func flatten(prefix string, m, out map[string]any) {
	for name, v := range m {
		if child, ok := v.(map[string]any); ok && !slices.ContainsFunc(keys, func(k Key) bool { return k.Name == prefix+name }) {
			flatten(prefix+name+".", child, out)
		} else {
			out[prefix+name] = v
		}
	}
}
