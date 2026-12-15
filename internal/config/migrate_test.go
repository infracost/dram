package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

// legacyConfig is a config.json as v0.1.0-preview.3 saved it after config
// set, setup and an older build's renamed keys. HOME is the test's home.
const legacyConfig = `{
  "schema_version": 2,
  "settings": {
    "agents": {
      "claude": {"account_dir": "/home/pat/acct", "binary": "/usr/local/bin/claude", "home": ["HOME"], "roots": ["/home/pat/.claude-old"]},
      "codex": {"args": ["--profile", "work"], "locations": ["/home/pat/.codex"], "roots": ["/home/pat/.codex", "/home/pat/.codex-work"]},
      "copilot": {"chat_exports": ["/home/pat/export.json"], "accounts": []}
    },
    "budget": {"provider_headroom_percent": 70, "tokens_30d": 1000000, "usd_30d": "0"},
    "cache": {"enabled": true, "dir": "/home/pat/cache"},
    "days": 14,
    "exclude_sessions": ["s-1"],
    "git": {"fetch": true},
    "limits": {"calls": 60, "duration": "20m", "parallel_calls": 8, "deep_reviews": 1},
    "models": {"deep": {"codex": "none"}, "label": {"claude": "claude-sonnet-4-5"}, "quick": {"claude": "claude-haiku-4-5"}},
    "name": "Pat Example",
    "notify": {"enabled": false},
    "report": {"keep": 5},
    "rules": {"d_min_cases": 4},
    "schedule": {"every": "12h"},
    "sources": ["claude", "codex"],
    "telemetry": "on",
    "telemetry.show": true,
    "work": {"no_repo": "personal", "orgs": ["github.com/infracost"], "exclude_paths": ["/home/pat/personal"]},
    "workspace": ""
  },
  "offered_locations": ["/home/pat/.claude"],
  "review": {"assessment": "/home/pat/assessment.json"}
}`

// legacyHome is a home directory with history directories for claude and
// codex, and a file that only looks like one.
func legacyHome(t *testing.T) string {
	t.Helper()
	// Resolved, as the migration resolves a home: on macOS the temp folder
	// is under /var, a link to /private/var.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".claude", ".claude-work", ".codex-work"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".claude-notes"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	return home
}

func captureSaid(t *testing.T) *[]string {
	t.Helper()
	got := &[]string{}
	previous := say
	t.Cleanup(func() { say = previous })
	say = func(msg string) { *got = append(*got, msg) }
	return got
}

func writeLegacy(t *testing.T, state, config string) string {
	t.Helper()
	old := filepath.Join(state, "config.json")
	if err := os.WriteFile(old, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return old
}

func TestLoadSettingsMovesALegacyConfig(t *testing.T) {
	warnings := captureWarnings(t)
	said := captureSaid(t)
	home := legacyHome(t)
	state := t.TempDir()
	config := strings.ReplaceAll(legacyConfig, "HOME", home)
	old := writeLegacy(t, state, config)
	s, err := LoadSettings(state)
	if err != nil {
		t.Fatal(err)
	}
	if len(*warnings) != 0 {
		t.Fatalf("warned %q", *warnings)
	}
	// claude's home becomes the history directories in it; codex keeps its
	// locations over its roots; copilot read nothing, since roots were saved.
	want := map[string]any{
		"name": "Pat Example", "days": 14, "sources": []string{"claude", "codex"}, "exclude_sessions": []string{"s-1"},
		"work": map[string]any{"orgs": []string{"github.com/infracost"}, "no_repo": "personal", "exclude_paths": []string{"/home/pat/personal"}},
		"agents": map[string]any{
			"claude": map[string]any{"binary": "/usr/local/bin/claude", "locations": []string{filepath.Join(home, ".claude"), filepath.Join(home, ".claude-work")}, "account_dir": "/home/pat/acct", "model": "claude-haiku-4-5"},
			"codex":  map[string]any{"args": []string{"--profile", "work"}, "locations": []string{"/home/pat/.codex"}},
		},
		"budget": map[string]any{"agent_headroom_percent": 70},
		"limits": map[string]any{"parallel_calls": 8, "duration": "20m"},
		"git":    map[string]any{"fetch": true}, "schedule": map[string]any{"every": "12h"},
		"telemetry": "on",
	}
	if got := s.encode(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if !s.Budget.USD30d.Equal(Defaults().Budget.USD30d) || !reflect.DeepEqual(s.Offered, []string{"/home/pat/.claude"}) {
		t.Fatalf("budget %s, offered %q", s.Budget.USD30d, s.Offered)
	}
	wantSaid := []string{
		"Moved your settings from an earlier version to settings.json; the old file is config.json.migrated.",
		"Not kept from the earlier version: agents.copilot.accounts, agents.copilot.chat_exports, budget.tokens_30d, budget.usd_30d, cache.dir, cache.enabled, limits.calls, limits.deep_reviews, models.deep.codex, notify.enabled, report.keep, rules.d_min_cases, telemetry.show, workspace, review.assessment.",
	}
	if !reflect.DeepEqual(*said, wantSaid) {
		t.Fatalf("said %q", *said)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("config.json was not moved aside")
	}
	if b, _ := os.ReadFile(old + ".migrated"); string(b) != config {
		t.Fatal("config.json.migrated is not the original")
	}

	// A config.json that turns up again is not migrated over settings.json.
	writeLegacy(t, state, `{"schema_version":2,"settings":{"name":"Other"}}`)
	if again, err := LoadSettings(state); err != nil || again.Name != "Pat Example" {
		t.Fatalf("migrated a second time: %v %q", err, again.Name)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("config.json was moved although settings.json exists")
	}
}

// The legacy build's history settings become locations that read what the
// legacy build read: a home is the history directories in it, locations replace
// an agent's discovery and its roots, roots restrict every other agent, and
// an agent the legacy build still discovered gets what discovery finds now.
func TestLegacyLocationsReadWhatTheLegacyBuildRead(t *testing.T) {
	home := legacyHome(t)
	empty := t.TempDir()
	at := func(dirs ...string) []string {
		out := []string{}
		for _, d := range dirs {
			out = append(out, filepath.Join(home, d))
		}
		return out
	}
	for _, c := range []struct {
		name  string
		saved string
		want  map[string][]string
		ok    bool
	}{
		{"nothing saved discovers everything", `{}`, nil, true},
		{"empty lists discover everything", `{"agents":{"claude":{"home":[],"roots":[],"locations":[]}}}`, nil, true},
		{"locations keep the other agents' discovery", `{"agents":{"claude":{"locations":["/x/claude"]}}}`,
			map[string][]string{"claude": {"/x/claude"}, "codex": at(".codex-work"), "copilot": nil}, true},
		{"config_dir is the older name of locations", `{"agents":{"codex":{"config_dir":["/x/codex"]}}}`,
			map[string][]string{"claude": at(".claude", ".claude-work"), "codex": {"/x/codex"}, "copilot": nil}, true},
		{"locations win over config_dir", `{"agents":{"codex":{"config_dir":["/x/old"],"locations":["/x/codex"]}}}`,
			map[string][]string{"claude": at(".claude", ".claude-work"), "codex": {"/x/codex"}, "copilot": nil}, true},
		{"empty locations win over config_dir", `{"agents":{"codex":{"config_dir":["/x/old"],"locations":[]}}}`, nil, true},
		{"a home is the history directories in it", `{"agents":{"claude":{"home":["` + home + `"]}}}`,
			map[string][]string{"claude": at(".claude", ".claude-work"), "codex": at(".codex-work"), "copilot": nil}, true},
		{"a home with no history reads nothing for that agent", `{"agents":{"codex":{"home":["` + empty + `"]}}}`,
			map[string][]string{"claude": at(".claude", ".claude-work"), "codex": nil, "copilot": nil}, true},
		{"roots restrict every agent", `{"agents":{"claude":{"roots":["/x/claude","/x/claude"]}}}`,
			map[string][]string{"claude": {"/x/claude"}, "codex": nil, "copilot": nil}, true},
		{"locations beat roots, which still restrict the rest", `{"agents":{"claude":{"roots":["/x/old"],"locations":["/x/claude"]},"codex":{"roots":["/x/codex"]}}}`,
			map[string][]string{"claude": {"/x/claude"}, "codex": {"/x/codex"}, "copilot": nil}, true},
		{"a home beats roots", `{"agents":{"claude":{"roots":["/x/old"],"home":["` + home + `"]}}}`,
			map[string][]string{"claude": at(".claude", ".claude-work"), "codex": nil, "copilot": nil}, true},
		{"a home and locations on one agent", `{"agents":{"claude":{"home":["/x"],"locations":["/x/claude"]}}}`, nil, false},
		{"a list that is not one", `{"agents":{"claude":{"locations":"/x/claude"}}}`, nil, false},
		{"a list of something else", `{"agents":{"codex":{"roots":[1]}}}`, nil, false},
	} {
		saved := map[string]any{}
		if err := json.Unmarshal([]byte(c.saved), &saved); err != nil {
			t.Fatal(c.name, err)
		}
		flat := map[string]any{}
		flatten("", saved, flat)
		got, ok := legacyLocations(flat)
		for _, m := range []map[string][]string{got, c.want} {
			for a, paths := range m {
				if len(paths) == 0 {
					delete(m, a)
				}
			}
		}
		if ok != c.ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
	t.Setenv("HOME", empty)
	if got, ok := legacyLocations(map[string]any{"agents.claude.locations": []any{"/x/claude"}}); !ok || len(got["codex"]) != 0 {
		t.Fatalf("discovery with no history: %q %v", got, ok)
	}
	// A limit that now finds nothing would leave no locations, which reads
	// everything.
	if got, ok := legacyLocations(map[string]any{"agents.copilot.home": []any{empty}}); ok {
		t.Fatalf("a home with nothing in it converted to %q", got)
	}
}

// A config.json that can't be converted exactly stops every command and is
// left as it is, with nothing saved.
func TestLegacyConfigThatCannotBeConvertedStops(t *testing.T) {
	legacyHome(t)
	captureWarnings(t)
	for saved, want := range map[string]string{
		`{"schema_version":1,"roots":[]}`:                             "Settings from an earlier version are from an early build this version can't convert; run `dram setup` again.",
		`{"schema_version":4,"settings":{}}`:                          "are in a format (version 4) this version can't read",
		`{"settings":{"name":"Pat"}}`:                                 "are in a format (version 0) this version can't read",
		`{"schema_version":2,"settings":[]}`:                          "are in a file this version can't read",
		`not json`:                                                    "are in a file this version can't read",
		`{"schema_version":2,"settings":{"cache":{"enabled":false}}}`: "turn the cache off (cache.enabled)",
		`{"schema_version":2,"settings":{"agents":{"codex":{"accounts":["/a=/b"]}}}}`:              "(agents.codex.accounts)",
		`{"schema_version":2,"settings":{"agents":{"claude":{"home":["/h"],"locations":["/l"]}}}}`: "Settings from an earlier version use history locations this version can't convert; run `dram setup` again.",
		`{"schema_version":2,"settings":{"sources":["claude","gemini"]}}`:                          "have values this version can't read (sources takes claude, codex, copilot)",
		`{"schema_version":2,"settings":{"work":{"no_repo":"maybe"}}}`:                             "work.no_repo takes work, personal",
	} {
		state := t.TempDir()
		old := writeLegacy(t, state, saved)
		_, err := LoadSettings(state)
		var stopped *LegacyError
		if !errors.As(err, &stopped) || !strings.Contains(err.Error(), want) || !strings.HasSuffix(err.Error(), "; run `dram setup` again.") {
			t.Errorf("%s: %v", saved, err)
		}
		if err := UpdateSettings(state, func(*Settings) error { return nil }); !errors.As(err, &stopped) {
			t.Errorf("%s: config set did not stop: %v", saved, err)
		}
		if b, _ := os.ReadFile(old); string(b) != saved {
			t.Errorf("%s: config.json changed", saved)
		}
		if _, err := os.Stat(filepath.Join(state, SettingsFile)); !os.IsNotExist(err) {
			t.Errorf("%s: settings.json was saved", saved)
		}
		if err := SetAsideLegacy(state); err != nil {
			t.Fatal(err)
		}
		// A bad value that narrowed what was read is kept, so it still stops
		// every command until config set replaces it.
		narrowing := strings.Contains(saved, "sources") || strings.Contains(saved, "no_repo")
		if s, err := LoadSettings(state); narrowing != (err != nil) || (err == nil && s.IsSet("name")) {
			t.Errorf("%s: after setting it aside: %v", saved, err)
		}
	}
}

// Two first runs at once both move the settings.
func TestLegacyConfigMovesOnceUnderConcurrentRuns(t *testing.T) {
	captureSaid(t)
	for range 20 {
		state := t.TempDir()
		writeLegacy(t, state, `{"schema_version":2,"settings":{"name":"Pat"}}`)
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range errs {
			wg.Go(func() {
				_, errs[i] = LoadSettings(state)
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
		if s, err := LoadSettings(state); err != nil || s.Name != "Pat" {
			t.Fatal(s, err)
		}
	}
}

// The move waits for another writer, and moves nothing over the settings it
// saved meanwhile.
func TestLegacyConfigMoveWaitsForTheWriterLock(t *testing.T) {
	captureSaid(t)
	state := t.TempDir()
	old := writeLegacy(t, state, `{"schema_version":2,"settings":{"name":"Pat"}}`)
	release, err := fsutil.LockState(state, "writer")
	if err != nil {
		t.Fatal(err)
	}
	loaded := make(chan *Settings)
	go func() {
		s, err := LoadSettings(state)
		if err != nil {
			t.Error(err)
		}
		loaded <- s
	}()
	time.Sleep(100 * time.Millisecond)
	fresh := Defaults()
	fresh.Name = "Fresh"
	if err := SaveSettings(state, fresh); err != nil {
		t.Fatal(err)
	}
	release()
	if s := <-loaded; s == nil || s.Name != "Fresh" {
		t.Fatalf("%+v", s)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("config.json was moved over newer settings")
	}
}

// A writer that holds the lock too long doesn't stop the move, and
// UpdateSettings, which holds the lock, moves without waiting on itself.
func TestLegacyConfigMoveNeverFailsOnTheWriterLock(t *testing.T) {
	captureSaid(t)
	saved := migrateWait
	t.Cleanup(func() { migrateWait = saved })
	migrateWait = 50 * time.Millisecond
	state := t.TempDir()
	writeLegacy(t, state, `{"schema_version":2,"settings":{"name":"Pat"}}`)
	release, err := fsutil.LockState(state, "writer")
	if err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(state)
	release()
	if err != nil || s.Name != "Pat" {
		t.Fatal(s, err)
	}
	migrateWait = time.Minute
	state = t.TempDir()
	writeLegacy(t, state, `{"schema_version":2,"settings":{"name":"Pat"}}`)
	start := time.Now()
	if err := UpdateSettings(state, func(s *Settings) error { return s.Set("days", "3") }); err != nil || time.Since(start) > 30*time.Second {
		t.Fatal(err, time.Since(start))
	}
	if s, err := LoadSettings(state); err != nil || s.Name != "Pat" || s.Days != 3 {
		t.Fatal(s, err)
	}
}

// A dollar budget other than the legacy build's 0 (no limit) is kept.
func TestLegacyDollarBudgetIsKept(t *testing.T) {
	captureSaid(t)
	state := t.TempDir()
	writeLegacy(t, state, `{"schema_version":2,"settings":{"budget":{"usd_30d":"2.5"}}}`)
	s, err := LoadSettings(state)
	if err != nil || s.Budget.USD30d.String() != "2.5" {
		t.Fatalf("%v %v", err, s)
	}
	b, _ := os.ReadFile(filepath.Join(state, SettingsFile))
	var f settingsFile
	if err := json.Unmarshal(b, &f); err != nil || !reflect.DeepEqual(f.Settings, map[string]any{"budget": map[string]any{"usd_30d": "2.5"}}) {
		t.Fatalf("saved %s", b)
	}
}

// Schema 3 is schema 2's format, saved by builds where a budget of 0 already
// meant reusing earlier reviews only, so it is moved the same way.
func TestLegacySchema3ConfigIsMoved(t *testing.T) {
	said := captureSaid(t)
	state := t.TempDir()
	old := writeLegacy(t, state, `{"schema_version":3,"settings":{"name":"Pat","days":14,"limits":{"parallel_calls":8}},"offered_locations":["/home/pat/.claude"]}`)
	s, err := LoadSettings(state)
	if err != nil || s.Name != "Pat" || s.Days != 14 || s.Limits.ParallelCalls != 8 || !reflect.DeepEqual(s.Offered, []string{"/home/pat/.claude"}) {
		t.Fatalf("%v %+v", err, s)
	}
	if _, err := os.Stat(old + ".migrated"); err != nil || len(*said) != 1 {
		t.Fatalf("config.json was not moved aside: %v %q", err, *said)
	}
}

// A budget of 0 in schema 2 meant no limit, so it is dropped and the default
// applies; in schema 3 it already meant reuse earlier reviews only, so it is
// kept.
func TestLegacyZeroBudgetIsDroppedOnlyFromSchema2(t *testing.T) {
	for version, want := range map[int]string{2: Defaults().Budget.USD30d.String(), 3: "0"} {
		said := captureSaid(t)
		state := t.TempDir()
		writeLegacy(t, state, fmt.Sprintf(`{"schema_version":%d,"settings":{"budget":{"usd_30d":"0"}}}`, version))
		s, err := LoadSettings(state)
		if err != nil || s.Budget.USD30d.String() != want {
			t.Fatalf("schema %d: %v %v", version, err, s)
		}
		dropped := slices.ContainsFunc(*said, func(m string) bool { return strings.Contains(m, "budget.usd_30d") })
		if dropped != (version == 2) {
			t.Fatalf("schema %d: said %q", version, *said)
		}
	}
}

// Builds since the workspace setting was removed ignored a saved one and read
// all history, so it converts, dropped, rather than stopping every command.
func TestASavedWorkspaceIsDroppedNotRefused(t *testing.T) {
	state := t.TempDir()
	said := captureSaid(t)
	writeLegacy(t, state, `{"schema_version":2,"settings":{"workspace":"/src","name":"Pat"}}`)
	s, err := LoadSettings(state)
	if err != nil || s.Name != "Pat" {
		t.Fatal(s, err)
	}
	if want := "Not kept from the earlier version: workspace."; !slices.Contains(*said, want) {
		t.Fatalf("said %q", *said)
	}
}

// Setting aside a config.json that was not converted keeps the settings that
// only narrow what is read, and nothing else.
func TestSetAsideLegacyKeepsWhatOnlyNarrowsReading(t *testing.T) {
	state := t.TempDir()
	old := writeLegacy(t, state, `{"schema_version":2,"settings":{"workspace":"/src","name":"Pat","sources":["codex"],"exclude_sessions":["s1"],"work":{"orgs":["infracost"],"exclude_paths":["/personal"]}}}`)
	s, kept, refused := LegacyLimits(state)
	if want := []string{"exclude_sessions", "sources", "work.exclude_paths", "work.orgs"}; !reflect.DeepEqual(kept, want) || len(refused) != 0 || s.IsSet("name") {
		t.Fatalf("kept %q, refused %q, %+v", kept, refused, s)
	}
	if err := SetAsideLegacy(state); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(state)
	if err != nil || s.IsSet("name") || !reflect.DeepEqual(s.Work.ExcludePaths, []string{"/personal"}) || !reflect.DeepEqual(s.Sources, []string{"codex"}) || !reflect.DeepEqual(s.ExcludeSessions, []string{"s1"}) || !reflect.DeepEqual(s.Work.Orgs, []string{"infracost"}) {
		t.Fatal(s, err)
	}
	if _, err := os.Stat(old + ".migrated"); err != nil {
		t.Fatal(err)
	}
}
