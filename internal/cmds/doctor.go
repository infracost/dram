package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/auth"
	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/tasks"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
)

// doctorInput is everything doctor checks, gathered once so checks stay pure.
type doctorInput struct {
	stateDir  *pipeline.StateDir
	agents    []agent.Presence
	locations []sessions.LocationActivity
	saved     bool
	telemetry telemetry.Status
	// latest is the newest saved run, nil when none.
	latest *store.Run
	// personal counts recent sessions the work rules leave out, -1 when no
	// rules are set.
	personal int
	// login is who the shared Infracost token belongs to, read from the
	// token file without a network call; loginErr says why there is none.
	login    *auth.Identity
	loginErr error
	// prices is the cached price catalog, nil when none.
	prices *catalog.Catalog
}

func doctorCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "doctor",
		Short: "Check agents, logs, git, the schedule and the last run",
		Long:  "Check what Dram needs: agent CLIs, history locations, git, the background run, the last report and the cached prices.\nDoctor only reports; run setup to fix what it finds.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := g.stateDir()
			s, err := config.LoadSettings(w.Path)
			if err != nil {
				return err
			}
			var result doctorReport
			if err := runAIProgress(cmd.Context(), cmd, "Checking agents and history…", func(ctx context.Context) error {
				result = doctorReport{Categories: doctorCategories(ctx, gatherDoctorInput(ctx, w, s))}
				return nil
			}); err != nil {
				return err
			}
			if asJSON(cmd) {
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
					return err
				}
			} else {
				renderDoctor(cmd.OutOrStdout(), result)
			}
			return result.exitErr()
		},
	}
	return c
}

func gatherDoctorInput(ctx context.Context, w *pipeline.StateDir, s *config.Settings) doctorInput {
	_, saveErr := os.Stat(filepath.Join(w.Path, config.SettingsFile))
	in := doctorInput{stateDir: w, saved: saveErr == nil, telemetry: telemetryConsent(s), prices: catalog.Cached(w.Path)}
	if latest, err := store.LoadLatest(w.Path); err == nil {
		in.latest = latest
	}
	binaries := map[string]string{}
	for name, a := range reviewOptions(s).Agents {
		binaries[name] = a.Binary
	}
	in.login, in.loginErr = auth.Files().Who()
	in.agents = agent.Detect(ctx, binaries)
	in.locations = sessions.ScanLocations(s.RunConfig().Locations)
	in.personal = personalSessions(ctx, tasks.WorkRules(s.RunConfig().Work), selectedLocations(in))
	return in
}

// selectedLocations are the locations a review would use: active ones with
// sessions, for an installed agent.
func selectedLocations(in doctorInput) []sessions.LocationActivity {
	out := []sessions.LocationActivity{}
	for _, l := range in.locations {
		if l.Active() {
			out = append(out, l)
		}
	}
	return out
}

func doctorCategories(ctx context.Context, in doctorInput) []doctorCategory {
	agents := doctorCategory{Name: "Your AI coding agents"}
	presence := map[string]agent.Presence{}
	for _, a := range in.agents {
		presence[a.Agent] = a
	}
	bySource := map[string][]sessions.LocationActivity{}
	for _, l := range in.locations {
		bySource[l.Source] = append(bySource[l.Source], l)
	}
	for _, name := range config.Agents {
		p, locations := presence[name], bySource[name]
		found := slices.ContainsFunc(locations, func(l sessions.LocationActivity) bool { return l.Status != collected.InventoryMissing })
		if p.Installed || found {
			agents.Results = append(agents.Results, agentResult(p, locations))
		}
	}
	if len(agents.Results) == 0 {
		agents.Results = append(agents.Results, doctorResult{Status: statusFail, Label: "No Claude Code, Codex or Copilot found", Hint: "Install an agent, or run " + config.CommandName + " setup to choose where your agent history lives"})
	}
	if in.personal >= 0 {
		agents.Results = append(agents.Results, doctorResult{Status: statusPass, Label: "Personal work", Detail: ui.Dim(recentSessions(in.personal) + " left out of the review, still counted in cost")})
	}
	vcs := doctorResult{Status: statusWarning, Label: "Not found", Hint: "Install git so the review can check which AI-assisted commits were kept"}
	if path, err := exec.LookPath("git"); err == nil {
		vcs = doctorResult{Status: statusPass, Label: "Found at " + fsutil.Tilde(path)}
	}
	background := doctorResult{Status: statusFail, Label: "Not set up", Hint: "Run " + config.CommandName + " setup"}
	if in.saved {
		background = scheduleResult(scheduleStatus(ctx, in.stateDir.Path))
	}
	categories := []doctorCategory{
		agents,
		{Name: "Git", Results: []doctorResult{vcs}},
		{Name: "Background run", Results: []doctorResult{background}},
		{Name: "Last report", Results: []doctorResult{latestResult(in.latest)}},
		{Name: "Prices", Results: []doctorResult{pricesResult(in.prices, time.Now(), catalog.NetworkOff())}},
		{Name: "Infracost Cloud", Results: []doctorResult{loginCheck(in.login, in.loginErr)}},
		{Name: "Telemetry", Results: []doctorResult{telemetryResult(in.telemetry)}},
	}
	return categories
}

// loginCheck shows who the shared token belongs to. Not being logged in is
// not a problem: reports stay on this machine without it.
func loginCheck(who *auth.Identity, err error) doctorResult {
	switch {
	case errors.Is(err, auth.ErrNotLoggedIn), err == nil && who == nil:
		return doctorResult{Status: statusSkipped, Label: "Not logged in", Hint: "Run " + config.CommandName + " login to connect Infracost Cloud; local reports don't need it"}
	case err != nil:
		return doctorResult{Status: statusWarning, Label: "Token can't be read", Hint: firstLineOf(err.Error())}
	}
	label := "Logged in as " + who.Name()
	if who.Org != nil && who.Org.Name != "" {
		label += ", " + who.Org.Name
	}
	return doctorResult{Status: statusPass, Label: label}
}

// agentResult is one line per agent: whether it can run, its version, and
// the sessions in its history folders over the last 30 days.
func agentResult(p agent.Presence, locations []sessions.LocationActivity) doctorResult {
	label := render.AgentName(p.Agent)
	if p.Version != "" {
		label += " " + p.Version
	}
	recent, active := 0, 0
	var latest time.Time
	var unreadable, envOnly *sessions.LocationActivity
	for i, l := range locations {
		switch {
		case l.Status == collected.InventoryMissing:
			continue
		case l.Status == collected.InventoryPermissionError:
			unreadable = &locations[i]
		case l.Active():
			active++
			recent += l.Recent
			if l.EnvOnly {
				envOnly = &locations[i]
			}
		}
		if l.Latest.After(latest) {
			latest = l.Latest
		}
	}
	switch {
	case !p.Installed:
		return doctorResult{Status: statusFail, Label: label, Detail: "not installed, but it has history here", Hint: "Install " + render.AgentName(p.Agent) + " or run " + config.CommandName + " config set agents." + p.Agent + ".binary PATH"}
	case p.Missing != "":
		return doctorResult{Status: statusFail, Label: label, Detail: "too old (missing " + p.Missing + ")", Hint: upgradeHint(p.Agent)}
	case !p.Compatible:
		return doctorResult{Status: statusFail, Label: label, Detail: "couldn't be checked", Hint: firstLineOf(p.Error)}
	case unreadable != nil:
		return doctorResult{Status: statusFail, Label: label, Detail: "history in " + fsutil.Tilde(unreadable.Root) + " can't be read", Hint: "Check the folder's permissions"}
	case active == 0:
		detail := "no sessions in the last 30 days"
		if !latest.IsZero() {
			detail += ", last used " + text.Ago(latest, time.Now())
		}
		return doctorResult{Status: statusSkipped, Label: label, Detail: detail}
	}
	detail := recentSessions(recent) + ", last used " + text.Ago(latest, time.Now())
	if envOnly != nil {
		return doctorResult{Status: statusWarning, Label: label, Detail: detail, Hint: fsutil.Tilde(envOnly.Root) + " is only set via " + agent.ConfigEnv[p.Agent] + ", so background runs won't see it. Run " + config.CommandName + " setup to save it"}
	}
	return doctorResult{Status: statusPass, Label: label, Detail: ui.Dim(detail)}
}

func scheduleResult(s *collected.ScheduleStatus) doctorResult {
	switch {
	case !s.Installed:
		return doctorResult{Status: statusWarning, Label: "Off", Hint: "Run " + config.CommandName + " schedule on to run in the background"}
	case !s.SchedulerLoaded:
		return doctorResult{Status: statusFail, Label: "Installed but not running", Hint: "Run " + config.CommandName + " schedule on again"}
	case s.LastRun != nil && s.LastRun.Status == collected.ScheduledRunFailed:
		return doctorResult{Status: statusWarning, Label: "On, last run failed", Hint: firstLineOf(render.Text(s.LastRun.Error))}
	case len(s.AgentPauses) > 0:
		l := s.AgentPauses[len(s.AgentPauses)-1]
		return doctorResult{Status: statusWarning, Label: "On", Hint: render.AgentName(render.Text(l.Agent)) + " paused until " + text.Time(l.ResetsAt)}
	}
	return doctorResult{Status: statusPass, Label: "On", Hint: "Run " + config.CommandName + " schedule for the next and last run"}
}

const (
	// namedPacks is how many packs the last-report line names before counting
	// the rest.
	namedPacks = 2
	// detailWidth is the widest that line draws, leaving room for its icon and
	// the time in front of it.
	detailWidth = ui.MaxBoxWidth - 18
)

// latestResult says when the newest saved run finished and what it covered.
func latestResult(r *store.Run) doctorResult {
	if r == nil {
		return doctorResult{Status: statusWarning, Label: "None yet", Hint: "Run " + config.CommandName + " run to build one"}
	}
	parts := []string{text.Plural(r.Sessions, "session")}
	if !r.Window.Start.IsZero() {
		parts = append(parts, text.Range(r.Window.Start, r.Window.End))
	}
	// Records whose pack is no longer loaded are counted apart: nothing on any
	// surface draws under them, so one total would describe two runs. Met
	// records are left out, as recs leaves them out.
	opps := r.Opportunities()
	carried := render.Carried(r)
	// A pack with only met records matched, but recs lists nothing of it.
	_, matched := render.PacksNamed(r)
	packs := slices.DeleteFunc(slices.Clone(r.Packs), func(p store.Pack) bool {
		return !slices.ContainsFunc(opps, func(f store.Recommendation) bool { return f.PackID == p.ID })
	})
	switch {
	case len(packs) > 0:
		parts = append(parts, text.Plural(len(opps)-carried, "recommendation"))
		for _, p := range packs[:min(len(packs), namedPacks)] {
			parts = append(parts, render.PackLine(p))
		}
		if rest := len(packs) - namedPacks; rest > 0 {
			parts = append(parts, "and "+strconv.Itoa(rest)+" more")
		}
		if carried > 0 {
			parts = append(parts, text.Plural(carried, "recommendation")+" from packs that did not load")
		}
	case carried > 0:
		parts = append(parts, text.Plural(carried, "recommendation")+" from packs that did not load", text.Plural(len(r.Packs), "pack")+" ran")
	default:
		parts = append(parts, text.Plural(len(opps), "recommendation"))
		if len(r.Packs) > 0 {
			ran := text.Plural(len(r.Packs), "pack") + " ran"
			if !matched {
				ran += ", none matched"
			}
			parts = append(parts, ran)
		}
	}
	// Truncated, not just capped: a pack name carries its repo, which for a
	// local registry is a path of any length, and this line never wraps.
	return doctorResult{Status: statusPass, Label: text.Time(r.FinishedAt), Detail: ui.Dim(ansi.Truncate(strings.Join(parts, ", "), detailWidth, "…"))}
}

// pricesResult says how old the cached prices are. No prices is a warning, not
// a fail, so doctor passes on a new install.
func pricesResult(c *catalog.Catalog, now time.Time, networkOff bool) doctorResult {
	refresh := "Run " + config.CommandName + " run with network access to fetch them"
	if networkOff {
		refresh = catalog.EnvVar + "=off stops fetches; unset it, then run " + config.CommandName + " run with network access"
	}
	switch {
	case c == nil:
		return doctorResult{Status: statusWarning, Label: "None cached yet", Hint: refresh}
	case c.TakenAt.IsZero():
		return doctorResult{Status: statusWarning, Label: "Age unknown", Detail: "the cache has no fetch date", Hint: refresh}
	case c.Stale(now):
		// The year, because old prices can be from an earlier year.
		return doctorResult{Status: statusWarning, Label: "From " + text.Date(c.TakenAt) + c.TakenAt.Local().Format(" 2006"), Detail: "older than " + text.Plural(int(catalog.StaleAfter/(24*time.Hour)), "day"), Hint: refresh}
	case c.TiersUnknown():
		return doctorResult{Status: statusWarning, Label: "From " + text.Date(c.TakenAt), Detail: "some tier prices are unknown, so that usage is not counted", Hint: refresh}
	}
	return doctorResult{Status: statusPass, Label: "From " + text.Date(c.TakenAt)}
}

// updateCommands is how each agent is updated from a terminal.
var updateCommands = map[string]string{
	config.Claude:  "claude update",
	config.Codex:   "npm install -g @openai/codex@latest",
	config.Copilot: "npm install -g @github/copilot@latest",
}

func upgradeHint(name string) string {
	if command, ok := updateCommands[name]; ok {
		return "Update " + render.AgentName(name) + ": " + command
	}
	return "Update the agent CLI"
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// telemetryResult says whether usage data is sent and how to change it.
func telemetryResult(s telemetry.Status) doctorResult {
	on, off := "Turn it on with "+config.CommandName+" config set telemetry on", "Turn it off with "+config.CommandName+" config set telemetry off or DO_NOT_TRACK=1"
	switch s.Mode {
	case telemetry.On:
		return doctorResult{Status: statusPass, Detail: "on", Hint: off}
	case telemetry.Off:
		if s.Reason != "telemetry" {
			return doctorResult{Status: statusSkipped, Detail: "off (" + s.Reason + " is set)", Hint: "Unset " + s.Reason + " to use the telemetry setting"}
		}
		return doctorResult{Status: statusSkipped, Detail: "off", Hint: on}
	}
	return doctorResult{Status: statusSkipped, Detail: "not asked yet", Hint: "Answer with " + config.CommandName + " config set telemetry on (or off)"}
}

// personalSessions counts recent sessions in locations that the rules leave
// out of the review, or -1 when no rules are set.
func personalSessions(ctx context.Context, rules tasks.WorkRules, locations []sessions.LocationActivity) int {
	if !rules.Active() {
		return -1
	}
	var resolver tasks.OrgResolver
	folders := sessions.RecentFolders(locations)
	resolver.Resolve(ctx, slices.Collect(maps.Keys(folders)))
	n := 0
	for cwd, count := range folders {
		if rules.Personal(cwd, resolver.Org(ctx, cwd)) {
			n += count
		}
	}
	return n
}

// recentSessions is n sessions in the last 30 days, as setup and doctor say it.
func recentSessions(n int) string {
	return text.Plural(n, "session") + " in the last 30 days"
}

// doctorStatus is the outcome of a check.
type doctorStatus string

const (
	statusPass    doctorStatus = "pass"
	statusWarning doctorStatus = "warning"
	statusFail    doctorStatus = "fail"
	statusSkipped doctorStatus = "skipped"
)

type doctorResult struct {
	Status doctorStatus `json:"status"`
	Label  string       `json:"label,omitempty"`
	Detail string       `json:"detail,omitempty"`
	Hint   string       `json:"hint,omitempty"`
}

type doctorCategory struct {
	Name    string         `json:"name"`
	Results []doctorResult `json:"results"`
}

type doctorReport struct {
	Categories []doctorCategory `json:"categories"`
}

func (r doctorReport) count(s doctorStatus) int {
	n := 0
	for _, c := range r.Categories {
		for _, res := range c.Results {
			if res.Status == s {
				n++
			}
		}
	}
	return n
}

// exitErr makes doctor exit non-zero when any check failed.
func (r doctorReport) exitErr() error {
	if failed := r.count(statusFail); failed > 0 {
		return fmt.Errorf("%w: %d checks failed", ErrReported, failed)
	}
	return nil
}

func doctorStatusIcon(s doctorStatus, paint func(func(string) string, string) string) string {
	switch s {
	case statusPass:
		return paint(ui.Positive, ui.GlyphPass)
	case statusWarning:
		return paint(ui.Caution, ui.GlyphWarn)
	case statusFail:
		return paint(ui.Danger, ui.GlyphFail)
	case statusSkipped:
		return paint(ui.Muted, ui.GlyphSkip)
	default:
		return "?"
	}
}

// renderDoctor writes the formatted health check report to w: each category with
// its checks, then one line saying whether anything needs attention.
func renderDoctor(w io.Writer, report doctorReport) {
	paint := painter(w)
	for _, cat := range report.Categories {
		_, _ = fmt.Fprintf(w, "\n  %s\n", paint(ui.BoldBrand, cat.Name))
		for _, r := range cat.Results {
			line := r.Label
			if r.Detail != "" {
				if line != "" {
					line += ": "
				}
				line += r.Detail
			}
			_, _ = fmt.Fprintf(w, "  %s  %s\n", doctorStatusIcon(r.Status, paint), line)
			if r.Hint != "" {
				_, _ = fmt.Fprintf(w, "     %s  %s\n", paint(ui.Info, ui.GlyphHint), r.Hint)
			}
		}
	}
	_, _ = fmt.Fprintf(w, "\n  %s\n", doctorSummary(report.count(statusFail), report.count(statusWarning)))
}

func doctorSummary(problems, warnings int) string {
	switch {
	case problems > 0 && warnings > 0:
		return text.Plural(problems, "problem") + " and " + text.Plural(warnings, "warning") + " found."
	case problems > 0:
		return text.Plural(problems, "problem") + " found."
	case warnings > 0:
		return text.Plural(warnings, "warning") + " found."
	}
	return "Everything looks good."
}
