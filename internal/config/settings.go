package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/shopspring/decimal"
)

// Sources are the products whose session histories can be read.
var Sources = []string{"claude", "codex", "copilot"}

// Agents are the agent CLIs that run reviews, which settings can name.
var Agents = []string{"claude", "codex", "copilot"}

// Settings are the saved settings. A field's key tag is its part of the
// dotted setting name, and a leaf also has help. main shows it in config list
// without --all, and kind changes how config set reads it: csv splits a list
// at commas; path, paths and executable are made absolute; on|off is a switch.
// strict marks a setting that limits what is read or counted as work: a bad
// saved value stops every command instead of falling back to the default.
// Defaults and check hold the defaults and the bounds.
type Settings struct {
	Name            string   `key:"name" help:"Name shown on reports; not an identity" main:"true"`
	Sources         []string `key:"sources" kind:"csv" strict:"true" help:"History sources to read: claude, codex, copilot (empty: all)" main:"true"`
	ExcludeSessions []string `key:"exclude_sessions" kind:"csv" strict:"true" help:"Session IDs to leave out"`
	Days            int      `key:"days" help:"Days of history a run reads, ending at the newest activity" main:"true"`
	Work            struct {
		Orgs         []string `key:"orgs" kind:"csv" strict:"true" help:"Git hosts and orgs counted as work, such as github.com/infracost (empty: all work)" main:"true"`
		NoRepo       string   `key:"no_repo" strict:"true" help:"Whether sessions outside a git repository are work or personal"`
		ExcludePaths []string `key:"exclude_paths" kind:"paths" strict:"true" help:"Folders whose sessions are personal: counted in cost, never reviewed"`
	} `key:"work"`
	Agents AgentSettings `key:"agents"`
	Budget struct {
		USD30d          decimal.Decimal `key:"usd_30d" help:"USD at API prices the reviews of the last 30 days may cost (0: reuse earlier reviews only)" main:"true"`
		HeadroomPercent int             `key:"agent_headroom_percent" help:"Skip an agent whose plan usage is at or above this percent"`
		AddedPercent    int             `key:"added_percent" help:"Percent of the budget packs that are not built in may spend together (100: uncapped)"`
	} `key:"budget"`
	Packs struct {
		AllowUnverified []string `key:"allow_unverified" kind:"csv" strict:"true" help:"Sources to load packs from without a signature: repo, or repo@pack-id"`
	} `key:"packs"`
	Limits struct {
		ParallelCalls int           `key:"parallel_calls" help:"Model calls run at once" main:"true"`
		Duration      time.Duration `key:"duration" help:"Time limit per run"`
	} `key:"limits"`
	Git struct {
		Fetch bool `key:"fetch" help:"Fetch local repositories before checking kept commits"`
	} `key:"git"`
	Schedule struct {
		// Automatic is "on", "off" or "" before setup has recorded a choice.
		// It says what setup should make so; the scheduler says what is so.
		Automatic string        `key:"automatic" kind:"on|off" help:"Whether setup turns on background runs"`
		Every     time.Duration `key:"every" help:"Time between background runs" main:"true"`
	} `key:"schedule"`
	// Plugin is "on", "off" or "" before setup has recorded a choice. It says
	// whether setup adds the plugin to Claude Code; Claude Code says whether
	// it is there.
	Plugin string `key:"plugin" kind:"on|off" help:"Whether setup adds the Dram plugin to Claude Code"`
	// Telemetry is "on", "off" or "" before the question is answered.
	Telemetry string `key:"telemetry" kind:"on|off" help:"Send telemetry to Infracost" main:"true"`

	// Offered are the history locations setup has already shown.
	Offered []string

	// broken are strict settings whose saved values are bad, kept as saved
	// so a repair can save the file without losing them.
	broken map[string]any
}

// AgentSettings are each agent's executable, account, history and models.
type AgentSettings struct {
	Claude  Agent `key:"claude"`
	Codex   Agent `key:"codex"`
	Copilot Agent `key:"copilot"`
}

// Agent is one agent's settings.
type Agent struct {
	Binary     string   `key:"binary" kind:"executable" help:"Executable to run reviews (empty: the agent's name on PATH)"`
	Args       []string `key:"args" help:"Arguments placed before the review options"`
	Locations  []string `key:"locations" kind:"paths" strict:"true" help:"History locations to read; once any agent has some, only these are read"`
	AccountDir string   `key:"account_dir" kind:"path" help:"Account directory that reviews every history location (empty: each location's own)"`
	Model      string   `key:"model" help:"Model for reviews (empty: built-in choice)"`
	// RecommendModel is the model that proposes recommendations; empty takes
	// the built-in choice.
	RecommendModel string `key:"recommend_model" help:"Model for recommendations (empty: built-in choice)"`
}

// Of is the named agent's settings, or nil for an unknown agent.
func (a *AgentSettings) Of(name string) *Agent {
	return map[string]*Agent{"claude": &a.Claude, "codex": &a.Codex, "copilot": &a.Copilot}[name]
}

// Defaults are the settings with nothing saved.
func Defaults() *Settings {
	s := &Settings{Name: "Local engineer", Days: 7}
	s.Work.NoRepo, s.Budget.USD30d, s.Budget.HeadroomPercent = "work", decimal.NewFromInt(20), 80
	s.Budget.AddedPercent = 25
	s.Limits.ParallelCalls, s.Limits.Duration = 4, 15*time.Minute
	s.Schedule.Every = 6 * time.Hour
	for _, k := range keys {
		if p, ok := k.field(s).(*[]string); ok {
			*p = []string{}
		}
	}
	return s
}

// check refuses values outside their bounds or choices. It runs when a
// setting is set and when the settings file loads.
func (s *Settings) check() error {
	for _, r := range []struct {
		name      string
		n, lo, hi int
	}{{"days", s.Days, 1, 3650}, {"budget.agent_headroom_percent", s.Budget.HeadroomPercent, 1, 100}, {"budget.added_percent", s.Budget.AddedPercent, 0, 100}, {"limits.parallel_calls", s.Limits.ParallelCalls, 1, 16}} {
		if r.n < r.lo || r.n > r.hi {
			return fmt.Errorf("%s must be between %d and %d", r.name, r.lo, r.hi)
		}
	}
	switch {
	case s.Limits.Duration <= 0:
		return fmt.Errorf("limits.duration must be a positive duration such as 30m or 6h")
	case s.Schedule.Every < 15*time.Minute || s.Schedule.Every > 168*time.Hour:
		return fmt.Errorf("schedule.every must be between 15m and 168h")
	case s.Budget.USD30d.IsNegative():
		return fmt.Errorf("budget.usd_30d must be a nonnegative number")
	case slices.ContainsFunc(s.Sources, func(a string) bool { return !slices.Contains(Sources, a) }):
		return fmt.Errorf("sources takes %s", strings.Join(Sources, ", "))
	case s.Work.NoRepo != "work" && s.Work.NoRepo != "personal":
		return fmt.Errorf("work.no_repo takes work, personal")
	case s.Telemetry != "" && s.Telemetry != "on" && s.Telemetry != "off":
		return fmt.Errorf("telemetry takes on, off")
	case s.Plugin != "" && s.Plugin != "on" && s.Plugin != "off":
		return fmt.Errorf("plugin takes on, off")
	case s.Schedule.Automatic != "" && s.Schedule.Automatic != "on" && s.Schedule.Automatic != "off":
		return fmt.Errorf("schedule.automatic takes on, off")
	}
	return nil
}

// RunConfig is the run configuration the settings describe, before a run's
// flags are applied.
func (s *Settings) RunConfig() RunConfig {
	c := RunConfig{
		Name: s.Name, Days: s.Days, Sources: slices.Clone(s.Sources), ExcludeSessions: slices.Clone(s.ExcludeSessions),
		GitFetch: s.Git.Fetch,
		Budget:   s.Budget.USD30d, Duration: s.Limits.Duration,
		Work: Work{Orgs: slices.Clone(s.Work.Orgs), NoRepoPersonal: s.Work.NoRepo == "personal", ExcludePaths: slices.Clone(s.Work.ExcludePaths)},
	}
	for _, name := range Agents {
		if paths := s.Agents.Of(name).Locations; len(paths) > 0 {
			if c.Locations == nil {
				c.Locations = map[string][]string{}
			}
			c.Locations[name] = slices.Clone(paths)
		}
	}
	return c
}

// settingsFile is settings.json: the settings that differ from their
// defaults, nested by their dotted names.
type settingsFile struct {
	Settings map[string]any `json:"settings"`
	Offered  []string       `json:"offered_locations,omitempty"`
}

// SettingsFile is the name of the settings file in the state directory.
const SettingsFile = "settings.json"

func settingsPath(state string) string { return filepath.Join(state, SettingsFile) }

// LoadSettings reads and checks settings.json, first moving a legacy
// build's config.json into it. A missing file is all defaults. An unknown
// setting or a bad value is warned about and left out, and the next save
// drops it, except that a bad value of a strict setting is an error: its
// default could read more than the user chose.
func LoadSettings(state string) (*Settings, error) { return loadSettings(state, false) }

// loadSettings is LoadSettings. With writer, the caller holds the writer
// lock, and a bad strict value is warned about and kept as saved, so config
// set and unset can fix it.
func loadSettings(state string, writer bool) (*Settings, error) {
	if err := migrateLegacy(state, writer); err != nil {
		var stopped *LegacyError
		if errors.As(err, &stopped) {
			return nil, err
		}
		return nil, fmt.Errorf("move the settings from an earlier version: %w", err)
	}
	s := Defaults()
	b, err := os.ReadFile(settingsPath(state))
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f settingsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", settingsPath(state), err)
	}
	problems, refused := s.decode(f.Settings)
	for _, problem := range problems {
		warnOnce(settingsPath(state) + ": " + problem + "; using the default")
	}
	if len(refused) > 0 && !writer {
		return nil, fmt.Errorf("%s: %s; fix it with %s config set or %s config unset", settingsPath(state), strings.Join(refused, "; "), CommandName, CommandName)
	}
	for _, problem := range refused {
		warnOnce(settingsPath(state) + ": " + problem + "; kept as saved until config set or unset replaces it")
	}
	s.Offered = f.Offered
	return s, nil
}

var (
	warn   = func(msg string) { _, _ = fmt.Fprintln(os.Stderr, "Warning: "+msg) }
	warned sync.Map
)

// messagesMu guards warn and say, which CaptureMessages swaps while another
// goroutine may be printing through them.
var messagesMu sync.Mutex

// CaptureMessages sends what this package would print about the settings file
// to fn until the returned function is called, for a program that draws the
// screen itself.
func CaptureMessages(fn func(msg string)) func() {
	messagesMu.Lock()
	prevWarn, prevSay := warn, say
	warn, say = fn, fn
	messagesMu.Unlock()
	return func() {
		messagesMu.Lock()
		warn, say = prevWarn, prevSay
		messagesMu.Unlock()
	}
}

// tell prints msg through warn or say as it stands now.
func tell(printer *func(string), msg string) {
	messagesMu.Lock()
	fn := *printer
	messagesMu.Unlock()
	fn(msg)
}

// warnOnce warns about a settings problem once per process, since a command
// can load the settings more than once.
func warnOnce(msg string) {
	if _, seen := warned.LoadOrStore(msg, true); !seen {
		tell(&warn, msg)
	}
}

// SaveSettings writes settings.json atomically.
func SaveSettings(state string, s *Settings) error {
	return fsutil.AtomicJSON(settingsPath(state), settingsFile{Settings: s.encode(), Offered: s.Offered})
}

// UpdateSettings loads, changes and saves the settings under the state
// writer lock, which also covers moving a legacy build's config.json. It
// loads a file with a bad strict value too, keeping that
// value unless change sets or unsets it, so config set and unset can repair
// the file.
func UpdateSettings(state string, change func(*Settings) error) error {
	release, err := fsutil.LockState(state, "writer")
	if err != nil {
		return err
	}
	defer release()
	s, err := loadSettings(state, true)
	if err != nil {
		return err
	}
	if err := change(s); err != nil {
		return err
	}
	return SaveSettings(state, s)
}
