package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/shopspring/decimal"
)

// LegacyError is why a legacy build's config.json was not converted. The
// file is left in place and nothing is saved, so every command stops until
// setup is run again.
type LegacyError struct{ reason string }

func (e *LegacyError) Error() string {
	return "Settings from an earlier version " + e.reason + "; run `" + CommandName + " setup` again."
}

func notConverted(reason string) error { return &LegacyError{reason} }

// Reason is what about the settings stopped the conversion, such as "turn
// the cache off (cache.enabled), which this version can't do".
func (e *LegacyError) Reason() string { return e.reason }

// migrateWait is how long the move waits for another process's writer lock.
var migrateWait = 2 * time.Second

// say tells the user what the move did.
var say = func(msg string) { _, _ = fmt.Fprintln(os.Stderr, msg) }

// migrateLegacy converts the config.json legacy builds saved into
// settings.json, once: only when settings.json does not exist yet. It reads
// schema 2, from legacy releases, and schema 3, the same format from later
// builds where a budget of 0 already meant reusing earlier reviews only. It
// keeps the settings this build still has, under their new names, says which
// it did not keep, and renames config.json to config.json.migrated. It
// converts nothing when that would read, analyze or send more than the
// legacy build did: then it returns a LegacyError.
//
// It runs under the state writer lock, which locked says the caller holds,
// so it can't save over a config set that ran meanwhile. When another
// process holds the lock for longer than migrateWait it runs anyway, since
// the lock only narrows a race and the move still fails closed.
func migrateLegacy(state string, locked bool) error {
	old := filepath.Join(state, "config.json")
	if _, err := os.Stat(old); os.IsNotExist(err) {
		return nil
	}
	if !locked {
		if release, err := fsutil.LockStateWait(state, "writer", migrateWait); err == nil {
			defer release()
		}
	}
	b, err := os.ReadFile(old) // #nosec G304 -- config.json in the state directory
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := os.Stat(settingsPath(state)); !os.IsNotExist(err) {
		return err
	}
	f, flat, err := readLegacy(b)
	if err != nil {
		return err
	}

	// Settings that narrowed what was read, analyzed or where it was sent,
	// and that this version has no way to keep.
	if c, ok := flat["cache.enabled"]; ok && c != true {
		return notConverted("turn the cache off (cache.enabled), which this version can't do")
	}
	for _, a := range Agents {
		if v, ok := flat["agents."+a+".accounts"]; ok && !isEmptyList(v) {
			return notConverted("choose the account for some history locations (agents." + a + ".accounts), which this version can't do")
		}
	}
	locations, ok := legacyLocations(flat)
	if !ok {
		return notConverted("use history locations this version can't convert")
	}

	kept, dropped := map[string]any{}, []string{}
	for _, name := range slices.Sorted(maps.Keys(flat)) {
		v := flat[name]
		switch p := strings.Split(name, "."); {
		case len(p) == 3 && p[0] == "agents" && slices.Contains(Agents, p[1]) && slices.Contains([]string{"home", "roots", "locations", "config_dir"}, p[2]):
			continue // legacyLocations converted these.
		case len(p) == 3 && p[0] == "models" && (p[1] == "quick" || p[1] == "label"):
			// label is quick's older name, and sorts first, so quick wins.
			name = "agents." + p[2] + ".model"
		case name == "budget.provider_headroom_percent":
			name = "budget.agent_headroom_percent"
		case name == "budget.usd_30d":
			// In schema 2, 0 meant no dollar limit; now, as in schema 3, it
			// means reuse earlier reviews only.
			if d, err := decimal.NewFromString(fmt.Sprint(v)); err != nil || (d.IsZero() && f.SchemaVersion == 2) {
				dropped = append(dropped, name)
				continue
			}
		case name == "telemetry":
			// The same question as now; anything but an answer is asked again.
			if v != "on" && v != "off" {
				dropped = append(dropped, name)
				continue
			}
		}
		if _, err := Lookup(name); err != nil {
			dropped = append(dropped, name)
			continue
		}
		kept[name] = v
	}
	for _, a := range Agents {
		if paths := locations[a]; len(paths) > 0 {
			kept["agents."+a+".locations"] = paths
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Review)) {
		dropped = append(dropped, "review."+name)
	}

	s := Defaults()
	problems, refused := s.decode(kept)
	if len(refused) > 0 {
		return notConverted("have values this version can't read (" + strings.Join(refused, "; ") + ")")
	}
	for _, problem := range problems {
		warnOnce(old + ": " + problem + "; using the default")
	}
	s.Offered = f.Offered
	if err := SaveSettings(state, s); err != nil {
		return err
	}
	// Another first run may have moved the same file at the same time; the
	// settings it saved are the same.
	if err := os.Rename(old, old+".migrated"); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	tell(&say, "Moved your settings from an earlier version to "+SettingsFile+"; the old file is config.json.migrated.")
	if len(dropped) > 0 {
		tell(&say, "Not kept from the earlier version: "+strings.Join(dropped, ", ")+".")
	}
	return nil
}

// legacyFile is a legacy build's config.json.
type legacyFile struct {
	SchemaVersion int `json:"schema_version"`
	settingsFile
	Review map[string]any `json:"review"`
}

// readLegacy reads a legacy build's config.json and names each of its
// settings by its dotted name, or returns a LegacyError.
func readLegacy(b []byte) (legacyFile, map[string]any, error) {
	var f legacyFile
	if json.Unmarshal(b, &f) != nil {
		return f, nil, notConverted("are in a file this version can't read")
	}
	switch f.SchemaVersion {
	case 2, 3:
		// 3 is the same format, saved by builds where a budget of 0 already
		// meant reusing earlier reviews only.
	case 1:
		return f, nil, notConverted("are from an early build this version can't convert")
	default:
		return f, nil, notConverted(fmt.Sprintf("are in a format (version %d) this version can't read", f.SchemaVersion))
	}
	flat := map[string]any{}
	flatten("", f.Settings, flat)
	return f, flat, nil
}

// LegacyLimits are the defaults plus the settings of a legacy build's
// config.json that was not converted that keep their names and only narrow
// what is read: sources, exclude_sessions and work.*. Setup starts from them,
// so the user chooses again only what could not be converted. kept names
// the settings applied. A value that does not decode is kept as saved and
// named in refused, so once saved it stops every command until config set or
// unset replaces it.
func LegacyLimits(state string) (s *Settings, kept, refused []string) {
	s = Defaults()
	b, err := os.ReadFile(filepath.Join(state, "config.json")) // #nosec G304 -- config.json in the state directory
	if err != nil {
		return s, nil, nil
	}
	_, flat, err := readLegacy(b)
	if err != nil {
		return s, nil, nil
	}
	limits := map[string]any{}
	for name, v := range flat {
		if name == "sources" || name == "exclude_sessions" || name == "work" || strings.HasPrefix(name, "work.") {
			limits[name] = v
		}
	}
	_, refused = s.decode(limits)
	for _, name := range slices.Sorted(maps.Keys(limits)) {
		if s.IsSet(name) {
			kept = append(kept, name)
		}
	}
	return s, kept, refused
}

func isEmptyList(v any) bool {
	list, ok := v.([]any)
	return ok && len(list) == 0
}

// legacyLocations converts the history settings of a legacy build into
// agents.*.locations that read what the legacy build read, or reports false.
//
// In the legacy build an agent's locations replaced its discovery, and its
// home searched .agent and .agent-* there instead of in ~. Roots, once any
// agent had some, restricted every agent, except that an agent with
// locations or a home ignored them. This version reads only saved locations
// once any agent has some, so an agent the legacy build still discovered
// gets the directories discovery finds now, and a home becomes the
// directories it holds now. Environment variables that pointed discovery
// elsewhere are not carried over. It reports false for anything with no
// exact match: a malformed list, an agent with both a home and locations
// (the legacy build picked one at random), or settings that limited reading
// but would now read everything.
func legacyLocations(flat map[string]any) (map[string][]string, bool) {
	ok := true
	list := func(name string) []string {
		v, present := flat[name]
		if !present {
			return nil
		}
		items, isList := v.([]any)
		out := []string{}
		for _, item := range items {
			s, isText := item.(string)
			if !isText || strings.TrimSpace(s) == "" {
				ok = false
				return nil
			}
			out = append(out, fsutil.Absolute(s))
		}
		ok = ok && isList
		return out
	}
	fixed, roots := map[string][]string{}, map[string][]string{}
	explicit := false
	for _, a := range Agents {
		home, exact := list("agents."+a+".home"), list("agents."+a+".locations")
		if _, present := flat["agents."+a+".locations"]; !present {
			exact = list("agents." + a + ".config_dir")
		}
		roots[a] = list("agents." + a + ".roots")
		explicit = explicit || len(roots[a]) > 0
		switch {
		case len(home) > 0 && len(exact) > 0:
			return nil, false
		case len(exact) > 0:
			fixed[a] = exact
		case len(home) > 0:
			fixed[a] = historyDirs(home, a)
		}
	}
	if !ok {
		return nil, false
	}
	if len(fixed) == 0 && !explicit {
		return nil, true
	}
	home, err := os.UserHomeDir()
	out, total := map[string][]string{}, 0
	for _, a := range Agents {
		paths, isFixed := fixed[a]
		switch {
		case isFixed:
		case explicit:
			paths = roots[a]
		case err != nil:
			return nil, false
		default:
			paths = historyDirs([]string{home}, a)
		}
		for _, p := range paths {
			if !slices.Contains(out[a], p) {
				out[a] = append(out[a], p)
			}
		}
		total += len(out[a])
	}
	if total == 0 {
		return nil, false
	}
	return out, true
}

// historyDirs are the source's history directories in the homes as the
// legacy build found them, .source and .source-*, that exist now.
func historyDirs(homes []string, source string) []string {
	out := []string{}
	for _, home := range homes {
		matches, _ := filepath.Glob(filepath.Join(home, "."+source+"-*"))
		for _, p := range append([]string{filepath.Join(home, "."+source)}, matches...) {
			if st, err := os.Stat(p); err == nil && st.IsDir() && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// SetAsideLegacy saves the LegacyLimits of a legacy build's config.json
// that was not converted, unless settings are already saved, and renames it
// to config.json.migrated, once setup has the user's new answers.
func SetAsideLegacy(state string) error {
	old := filepath.Join(state, "config.json")
	if _, err := os.Stat(settingsPath(state)); os.IsNotExist(err) {
		s, _, _ := LegacyLimits(state)
		if err := SaveSettings(state, s); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := os.Rename(old, old+".migrated"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
