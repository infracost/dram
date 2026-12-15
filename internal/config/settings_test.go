package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/shopspring/decimal"
)

func TestRunConfigComesFromTheSettings(t *testing.T) {
	base := t.TempDir()
	s := Defaults()
	for name, values := range map[string][]string{
		"name": {"Pat Example"}, "days": {"21"}, "sources": {"claude,codex"}, "exclude_sessions": {"s-1"},
		"agents.claude.locations": {base + "/claude-work"}, "git.fetch": {"true"},
		"budget.usd_30d": {"2.5"}, "limits.duration": {"20m"},
	} {
		if err := s.Set(name, values...); err != nil {
			t.Fatal(name, err)
		}
	}
	got := s.RunConfig()
	want := RunConfig{
		Name: "Pat Example", Days: 21, Sources: []string{"claude", "codex"}, ExcludeSessions: []string{"s-1"},
		Locations: map[string][]string{"claude": {fsutil.Absolute(base + "/claude-work")}},
		GitFetch:  true, Budget: decimal.RequireFromString("2.5"), Duration: 20 * time.Minute, Work: Work{Orgs: []string{}, ExcludePaths: []string{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func captureWarnings(t *testing.T) *[]string {
	t.Helper()
	got := &[]string{}
	previous := warn
	t.Cleanup(func() { warn = previous })
	warn = func(msg string) { *got = append(*got, msg) }
	warned.Clear()
	t.Cleanup(warned.Clear)
	return got
}

// An unknown setting or a bad value of a setting that does not limit what is
// read is warned about and left at its default, and the rest of the file
// still loads.
func TestLoadSettingsSkipsUnknownAndBadValues(t *testing.T) {
	for saved, want := range map[string]string{
		`{"settings":{"limits":{"calls":3}}}`:                 "unknown setting limits.calls",
		`{"settings":{"color":"red"}}`:                        "unknown setting color is ignored",
		`{"settings":{"workspace":1}}`:                        "unknown setting workspace is ignored",
		`{"settings":{"workers":1}}`:                          "unknown setting workers is ignored",
		`{"settings":{"workflow":1}}`:                         "unknown setting workflow is ignored",
		`{"settings":{"events":1}}`:                           "unknown setting events is ignored",
		`{"settings":{"agenda":1}}`:                           "unknown setting agenda is ignored",
		`{"settings":{"port":1}}`:                             "unknown setting port is ignored",
		`{"settings":{"mock":1}}`:                             "unknown setting mock is ignored",
		`{"settings":{"sort":1}}`:                             "unknown setting sort is ignored",
		`{"settings":{"e":1}}`:                                "unknown setting e is ignored",
		`{"settings":{"limits":{"parallel_calls":0}}}`:        "between 1 and 16",
		`{"settings":{"days":"7"}}`:                           "days is not a valid integer value",
		`{"settings":{"git":{"fetch":null}}}`:                 "git.fetch is not a valid true|false value",
		`{"settings":{"telemetry":"maybe"}}`:                  "telemetry takes on, off",
		`{"settings":{"agents":{"claude":{"accounts":[]}}}}`:  "unknown setting agents.claude.accounts",
		`{"settings":{"agents":{"gemini":{"locations":[]}}}}`: "unknown setting agents.gemini.locations",
		`{"settings":{"agents":{"claude":{"model":5}}}}`:      "agents.claude.model is not a valid text value",
		`{"settings":{"agents":{"copilot":{"binary":[]}}}}`:   "agents.copilot.binary is not a valid",
	} {
		warnings := captureWarnings(t)
		state := t.TempDir()
		if err := os.WriteFile(filepath.Join(state, SettingsFile), []byte(strings.Replace(saved, `{"settings":{`, `{"settings":{"name":"Pat",`, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := LoadSettings(state)
		if err != nil || s.Name != "Pat" || !reflect.DeepEqual(s.encode(), map[string]any{"name": "Pat"}) {
			t.Errorf("%s: %v %v", saved, err, s.encode())
		}
		if len(*warnings) != 1 || !strings.Contains((*warnings)[0], want) {
			t.Errorf("%s: warned %q, want %q", saved, *warnings, want)
		}
		if _, err := LoadSettings(state); err != nil || len(*warnings) != 1 {
			t.Errorf("%s: warned again: %q", saved, *warnings)
		}
	}
}

// A bad value of a setting that limits what is read or analyzed fails
// closed: every load refuses, naming the setting and how to fix it, since its
// default would read more than was chosen.
func TestLoadSettingsRefusesBadPrivacyValues(t *testing.T) {
	for saved, want := range map[string]string{
		`{"settings":{"work":{"exclude_paths":"/home/pat/personal"}}}`:       "work.exclude_paths is not a valid paths value",
		`{"settings":{"work":{"orgs":[5]}}}`:                                 "work.orgs is not a valid list value",
		`{"settings":{"work":{"no_repo":"maybe"}}}`:                          "work.no_repo takes work, personal",
		`{"settings":{"work":{"no_repo":null}}}`:                             "work.no_repo is not a valid text value",
		`{"settings":{"exclude_sessions":{"s-1":true}}}`:                     "exclude_sessions is not a valid list value",
		`{"settings":{"sources":["claude","gemini"]}}`:                       "sources takes claude, codex, copilot",
		`{"settings":{"agents":{"codex":{"locations":"/home/pat/.codex"}}}}`: "agents.codex.locations is not a valid paths value",
		`{"settings":{"agents":{"copilot":{"locations":null}}}}`:             "agents.copilot.locations is not a valid paths value",
		`{"settings":{"work":["github.com/infracost"]}}`:                     "work is not a valid section",
		`{"settings":{"agents":{"claude":"x"}}}`:                             "agents.claude is not a valid section",
		// An unknown name where a privacy setting belongs could be a typo
		// that would otherwise mean nothing.
		`{"settings":{"work":{"exclude_path":["/a"]}}}`:            "unknown setting work.exclude_path",
		`{"settings":{"work":{"personal":{"paths":["/a"]}}}}`:      "unknown setting work.personal.paths",
		`{"settings":{"agents":{"claude":{"location":["/a"]}}}}`:   "unknown setting agents.claude.location",
		`{"settings":{"agents":{"codex":{"extra_locations":[]}}}}`: "unknown setting agents.codex.extra_locations",
		`{"settings":{"agents":{"copilot":{"home":["/h"]}}}}`:      "unknown setting agents.copilot.home",
		`{"settings":{"agents":{"claude":{"roots":["/r"]}}}}`:      "unknown setting agents.claude.roots",
		`{"settings":{"agents":{"codex":{"config_dir":["/c"]}}}}`:  "unknown setting agents.codex.config_dir",
		// So could a top-level name that looks like one holding privacy
		// settings.
		`{"settings":{"exclude_session":["s-1"]}}`:               "unknown setting exclude_session",
		`{"settings":{"exclude":["s-1"]}}`:                       "unknown setting exclude",
		`{"settings":{"source":["claude"]}}`:                     "unknown setting source",
		`{"settings":{"Sources":["claude"]}}`:                    "unknown setting Sources",
		`{"settings":{"wrok":{"exclude_paths":["/a"]}}}`:         "unknown setting wrok.exclude_paths",
		`{"settings":{"agent":{"claude":{"locations":["/a"]}}}}`: "unknown setting agent.claude.locations",
		`{"settings":{"exclude_sessions_old":["s-1"]}}`:          "unknown setting exclude_sessions_old",
	} {
		captureWarnings(t)
		state := t.TempDir()
		if err := os.WriteFile(filepath.Join(state, SettingsFile), []byte(saved), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := LoadSettings(state)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "fix it with dram config set or dram config unset") {
			t.Errorf("%s: %v %v", saved, s, err)
		}
	}
}

// config set and unset load a file with a bad privacy value, keep it while
// another setting changes, and drop it once it is set or unset.
func TestUpdateSettingsKeepsABadPrivacyValueUntilItIsRepaired(t *testing.T) {
	warnings := captureWarnings(t)
	state := t.TempDir()
	path := filepath.Join(state, SettingsFile)
	saved := `{"settings":{"work":{"exclude_paths":"/home/pat/personal","orgs":5},"days":3}}`
	if err := os.WriteFile(path, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateSettings(state, func(s *Settings) error { return s.Set("name", "Pat") }); err != nil {
		t.Fatal(err)
	}
	if len(*warnings) != 2 || !strings.Contains((*warnings)[0], "kept as saved") {
		t.Fatalf("warned %q", *warnings)
	}
	b, _ := os.ReadFile(path)
	want := "{\n  \"settings\": {\n    \"days\": 3,\n    \"name\": \"Pat\",\n    \"work\": {\n      \"exclude_paths\": \"/home/pat/personal\",\n      \"orgs\": 5\n    }\n  }\n}\n"
	if string(b) != want {
		t.Fatalf("saved %s", b)
	}
	if _, err := LoadSettings(state); err == nil {
		t.Fatal("loaded with the bad values still saved")
	}
	if err := UpdateSettings(state, func(s *Settings) error { return s.Unset("work.orgs") }); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(state); err == nil || strings.Contains(err.Error(), "work.orgs") || !strings.Contains(err.Error(), "work.exclude_paths") {
		t.Fatalf("after unset: %v", err)
	}
	personal := filepath.Join(state, "personal")
	if err := UpdateSettings(state, func(s *Settings) error { return s.Set("work.exclude_paths", personal) }); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(state)
	if err != nil || !reflect.DeepEqual(s.Work.ExcludePaths, []string{personal}) || s.Name != "Pat" || s.Days != 3 {
		t.Fatalf("after set: %v %v", s, err)
	}

	// A bad section is replaced by the first setting saved in it.
	if err := os.WriteFile(path, []byte(`{"settings":{"work":"personal"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateSettings(state, func(s *Settings) error { return s.Set("name", "Sam") }); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(state); err == nil {
		t.Fatal("a bad section was dropped by an unrelated set")
	}
	if err := UpdateSettings(state, func(s *Settings) error { return s.Set("work.no_repo", "personal") }); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadSettings(state); err != nil || s.Work.NoRepo != "personal" || s.Name != "Sam" {
		t.Fatalf("after setting a key in the bad section: %v %v", s, err)
	}
}

// config set still works on a file with a bad entry, and the save drops it.
func TestUpdateSettingsRepairsABadFile(t *testing.T) {
	captureWarnings(t)
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, SettingsFile), []byte(`{"settings":{"days":0,"limits":{"calls":3}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateSettings(state, func(s *Settings) error { return s.Set("name", "Pat") }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(state, SettingsFile))
	if string(b) != "{\n  \"settings\": {\n    \"name\": \"Pat\"\n  }\n}\n" {
		t.Fatalf("saved %s", b)
	}
}

func TestSettingsSetValidatesAndRoundTrips(t *testing.T) {
	state := t.TempDir()
	s, err := LoadSettings(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"limits.parallel_calls", "0"}, {"limits.parallel_calls", "17"}, {"sources", "gemini"}, {"git.fetch", "maybe"}, {"schedule.every", "1m"}, {"budget.usd_30d", "-1"}, {"limits.duration", "soon"}, {"limits.duration", "-1m"}, {"no.such.key", "1"}, {"name", "a", "b"}, {"agents.claude.args", "[1]"}} {
		if err := s.Set(bad[0], bad[1:]...); err == nil {
			t.Errorf("Set(%v) accepted", bad)
		}
	}
	for _, good := range [][]string{{"limits.parallel_calls", "12"}, {"sources", "claude,codex"}, {"git.fetch", "true"}, {"schedule.every", "2h"}, {"agents.claude.args", "--as=dev,team", "--quiet"}, {"agents.codex.args", `["/a,b=/c,d"]`}, {"budget.usd_30d", "2.50"}} {
		if err := s.Set(good[0], good[1:]...); err != nil {
			t.Errorf("Set(%v): %v", good, err)
		}
	}
	if got := s.Agents.Claude.Args; len(got) != 2 || got[0] != "--as=dev,team" {
		t.Fatalf("args split on a comma: %q", got)
	}
	if got := s.Agents.Codex.Args; len(got) != 1 || got[0] != "/a,b=/c,d" {
		t.Fatalf("JSON array not kept whole: %q", got)
	}
	if err := s.Set("name", "Pat"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("name", ""); err != nil || s.IsSet("name") || s.Name != "Local engineer" {
		t.Fatal("an empty value did not return name to its default", err)
	}
	if err := s.Set("agents.claude.binary", filepath.Join(state, "missing")); err == nil {
		t.Fatal("a missing agent binary was accepted")
	}
	if err := s.Set("agents.claude.binary", state); err == nil {
		t.Fatal("a directory was accepted as an agent binary")
	}
	if err := SaveSettings(state, s); err != nil {
		t.Fatal(err)
	}
	back, err := LoadSettings(state)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.encode(), s.encode()) {
		t.Fatalf("round trip:\n%v\n%v", back.encode(), s.encode())
	}
	if back.Limits.ParallelCalls != 12 || back.Schedule.Every != 2*time.Hour || !back.Git.Fetch || back.Budget.USD30d.String() != "2.5" {
		t.Fatal("typed reads")
	}
	if err := back.Unset("limits.parallel_calls"); err != nil || back.Limits.ParallelCalls != 4 || back.IsSet("limits.parallel_calls") {
		t.Fatal("unset did not restore the default")
	}
}

// Integers and switches read the way strconv reads them, so null is not a
// value.
func TestSetReadsIntegersAndSwitchesWithStrconv(t *testing.T) {
	s := Defaults()
	for _, bad := range [][]string{{"days", "null"}, {"git.fetch", "null"}, {"days", "1.5"}, {"days", `"5"`}, {"git.fetch", "yes"}} {
		if err := s.Set(bad[0], bad[1:]...); err == nil {
			t.Errorf("Set(%v) accepted", bad)
		}
	}
	if s.Days != 7 || s.Git.Fetch {
		t.Fatalf("a refused value changed the settings: %+v", s)
	}
	for _, c := range []struct {
		name, value string
		want        func() bool
	}{
		{"days", "+5", func() bool { return s.Days == 5 }},
		{"days", "007", func() bool { return s.Days == 7 }},
		{"git.fetch", "1", func() bool { return s.Git.Fetch }},
		{"git.fetch", "f", func() bool { return !s.Git.Fetch }},
		{"git.fetch", "T", func() bool { return s.Git.Fetch }},
		{"git.fetch", "F", func() bool { return !s.Git.Fetch }},
	} {
		if err := s.Set(c.name, c.value); err != nil || !c.want() {
			t.Errorf("Set(%s, %s): %v", c.name, c.value, err)
		}
	}
}

// A refused list leaves none of its items in the list it would replace.
func TestRefusedListKeepsTheOldItems(t *testing.T) {
	s := Defaults()
	if err := s.Set("sources", "claude,codex"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("sources", "gemini,claude"); err == nil {
		t.Fatal("accepted gemini")
	}
	if !reflect.DeepEqual(s.Sources, []string{"claude", "codex"}) {
		t.Fatalf("refused items left behind: %q", s.Sources)
	}
}

func TestEveryKeyHasHelpAndAValidDefault(t *testing.T) {
	seen := map[string]bool{}
	defaults := Defaults()
	if err := defaults.check(); err != nil {
		t.Fatal(err)
	}
	for _, k := range Keys() {
		if seen[k.Name] {
			t.Fatalf("duplicate key %s", k.Name)
		}
		seen[k.Name] = true
		if k.Help == "" || strings.Contains(k.Help, "—") {
			t.Errorf("%s help %q", k.Name, k.Help)
		}
		if defaults.IsSet(k.Name) {
			t.Errorf("%s is set by default", k.Name)
		}
	}
	if len(defaults.encode()) != 0 {
		t.Fatalf("defaults saved %v", defaults.encode())
	}
}

func TestTelemetrySettingsRoundTrip(t *testing.T) {
	state := t.TempDir()
	s, err := LoadSettings(state)
	if err != nil {
		t.Fatal(err)
	}
	if s.Telemetry != "" {
		t.Fatalf("telemetry should start unanswered: %q", s.Telemetry)
	}
	for _, bad := range []string{"maybe", "1"} {
		if err := s.Set("telemetry", bad); err == nil {
			t.Fatalf("telemetry accepted %q", bad)
		}
	}
	if err := s.Set("telemetry", "OFF"); err != nil {
		t.Fatal(err)
	}
	if err := SaveSettings(state, s); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(state, SettingsFile))
	if string(b) != "{\n  \"settings\": {\n    \"telemetry\": \"off\"\n  }\n}\n" {
		t.Fatalf("saved %s", b)
	}
	if s, err = LoadSettings(state); err != nil || s.Telemetry != "off" {
		t.Fatalf("off did not round-trip: %v %s", err, b)
	}
}

func TestWorkSettingsDefaultToEverythingIsWork(t *testing.T) {
	s, err := LoadSettings(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if w := s.RunConfig().Work; len(w.Orgs) > 0 || w.NoRepoPersonal || len(w.ExcludePaths) > 0 {
		t.Fatalf("work rules with nothing set: %+v", w)
	}
	if err := s.Set("work.no_repo", "sometimes"); err == nil {
		t.Fatal("work.no_repo took a value that is neither work nor personal")
	}
	dir := t.TempDir()
	for k, v := range map[string][]string{"work.orgs": {"github.com/infracost,acme"}, "work.no_repo": {"personal"}, "work.exclude_paths": {dir}} {
		if err := s.Set(k, v...); err != nil {
			t.Fatal(err)
		}
	}
	if w := s.RunConfig().Work; len(w.Orgs) != 2 || !w.NoRepoPersonal || len(w.ExcludePaths) != 1 {
		t.Fatalf("%+v", w)
	}
}

// A setting this build removed was written by an earlier build of the same
// version, so it is dropped in silence rather than blamed on the person.
func TestRetiredSettingIsNotReportedAsUnknown(t *testing.T) {
	s := Defaults()
	problems, refused := s.decode(map[string]any{
		"notify": map[string]any{"enabled": false},
		"days":   14,
	})
	if len(problems) != 0 || len(refused) != 0 {
		t.Errorf("want no problems, got %v %v", problems, refused)
	}
	if s.Days != 14 {
		t.Errorf("the settings beside it should still load, got days %d", s.Days)
	}
}

// A name nobody ever had is still reported.
func TestUnknownSettingIsStillReported(t *testing.T) {
	s := Defaults()
	problems, _ := s.decode(map[string]any{"notify": map[string]any{"volume": 3}})
	if len(problems) != 1 || !strings.Contains(problems[0], "unknown setting notify.volume") {
		t.Errorf("want notify.volume reported, got %v", problems)
	}
}
