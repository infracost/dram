package cmds

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/detection"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/tui"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
)

func recommendationsCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:     "recommendations",
		Aliases: []string{"recs"},
		Short:   "Show what the installed packs recommend you change",
		Long: "List what the last run found across every installed pack, from its code checks and from what a model proposed: the problem each one names, the change it asks for, and what the change might save.\n" +
			"A saving is shown only where there is a basis for it; otherwise it reads -. Reads saved files and runs no agent.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := cmd.Flags()
			if summary, _ := f.GetBool("summary"); summary {
				for _, name := range []string{"all", "full", "plain"} {
					if f.Changed(name) {
						return fmt.Errorf("--summary does not take --%s", name)
					}
				}
				return summaryCommand(g, cmd)
			}
			opened, _ := f.GetString("opened")
			by, ok := pluginOpeners[opened]
			if !ok {
				return fmt.Errorf("--opened must be command, agent or hint")
			}
			l, run, err := recsLatest(g)
			if err != nil {
				return err
			}
			all, _ := cmd.Flags().GetBool("all")
			if !all {
				l = l.Active()
			}
			// The plugin's background reads are no one looking; it passes
			// --opened when someone opens the list.
			switch {
			case by != "":
				g.trackRecsViewed(l, analytics.DramRecommendationActionedView_Plugin, by)
			case asJSON(cmd):
			case browsing(cmd, l):
				g.trackRecsViewed(l, analytics.DramRecommendationActionedView_Browser, analytics.DramRecommendationsViewedOpenedBy_Person)
			default:
				g.trackRecsViewed(l, analytics.DramRecommendationActionedView_Command, analytics.DramRecommendationsViewedOpenedBy_Person)
			}
			if full, _ := cmd.Flags().GetBool("full"); full {
				return emitResult(cmd, l, render.RecommendationsFullWith(casesOf(run)))
			}
			if browsing(cmd, l) {
				return tui.Browse(cmd.OutOrStdout(), cmd.InOrStdin(), l, recsRead(l), recsActions(g, all))
			}
			return emitResult(cmd, l, render.Recommendations)
		},
	}
	c.Flags().Bool("all", false, "Also list fixed and dismissed recommendations")
	c.Flags().Bool("full", false, "Show each recommendation in full, as show does")
	c.Flags().Bool("plain", false, "Print the list instead of browsing it")
	summaryFlags(c)
	c.AddCommand(
		recsShowCommand(g),
		recsFixCommand(g),
		recsStatusCommand(g, "dismiss", "Hide a recommendation until you restore it", status.Dismissed, "Dismissed"),
		recsStatusCommand(g, "done", "Mark a recommendation as fixed", status.Fixed, "Marked fixed"),
		recsStatusCommand(g, "snooze", "Hide a recommendation for 7 days", status.Snoozed, "Snoozed for 7 days"),
		recsStatusCommand(g, "restore", "Reopen a recommendation in progress, snoozed, fixed or dismissed", status.Open, "Restored"),
		recsRefreshCommand(g),
		recsMatchCommand(g),
		recsHintedCommand(g),
	)
	return c
}

// pluginOpeners are --opened's values.
var pluginOpeners = map[string]analytics.DramRecommendationsViewedOpenedBy{
	"": "", "command": analytics.DramRecommendationsViewedOpenedBy_Person, "agent": analytics.DramRecommendationsViewedOpenedBy_Agent, "hint": analytics.DramRecommendationsViewedOpenedBy_Hint,
}

func browsing(cmd *cobra.Command, l propose.List) bool {
	full, _ := cmd.Flags().GetBool("full")
	plain, _ := cmd.Flags().GetBool("plain")
	return !full && !plain && len(l.Items) > 0 && canBrowse(cmd)
}

// recsConfigs reads every installed model pattern's propose configuration,
// so each record is listed under the pattern that made it.
func recsConfigs(state string) (propose.Configs, error) {
	set, err := loadPacks(state, "")
	if err != nil {
		return nil, err
	}
	out := propose.Configs{}
	for _, pat := range set.Patterns() {
		if pat.ModelBlock() != nil {
			out[pat.Manifest.ID] = propose.ConfigFrom(pat)
		}
	}
	return out, nil
}

// recsList joins the newest run's recommendations, from every pack and both
// detection blocks, with the saved statuses.
func recsList(g *globals) (propose.List, error) {
	l, _, err := recsLatest(g)
	return l, err
}

// recsLatest is recsList and the run it read, which keeps the cases the list
// drops. With no saved run, the run is empty.
func recsLatest(g *globals) (propose.List, *store.Run, error) {
	state := g.stateDir().Path
	cfgs, err := recsConfigs(state)
	if err != nil {
		return propose.List{}, nil, err
	}
	return latestWith(state, cfgs)
}

// listWith is recsList with the patterns' configurations already read.
func listWith(state string, cfgs propose.Configs) (propose.List, error) {
	l, _, err := latestWith(state, cfgs)
	return l, err
}

// latestWith is recsLatest with the patterns' configurations already read.
func latestWith(state string, cfgs propose.Configs) (propose.List, *store.Run, error) {
	c, err := propose.LoadCandidates(state)
	if err != nil {
		return propose.List{}, nil, err
	}
	s, err := status.Load(state)
	if err != nil {
		return propose.List{}, nil, err
	}
	run, err := store.LoadLatest(state)
	if errors.Is(err, fs.ErrNotExist) {
		run = &store.Run{}
	} else if err != nil {
		return propose.List{}, nil, err
	}
	now := time.Now()
	l := propose.Listed(run.Opportunities(), s, c.RefreshedAt, now, cfgs)
	l.Calls = c.Calls
	l.Problems, l.Notes = propose.Problems(c.Calls)
	l.Reviewing = reviewRunning(state, now)
	// A list refreshed before reviews left a record has had its first too.
	l.FirstReview = l.Reviewing && c.RefreshedAt == nil && !hasReviewFinished(state)
	return l, run, nil
}

// casesOf is the cases of each recommendation in run, keyed by status.Key.
// They quote the person's prompts, so they go to the terminal only, never
// into --json.
func casesOf(run *store.Run) map[string][]store.Occurrence {
	out := map[string][]store.Occurrence{}
	for _, f := range run.Opportunities() {
		out[status.Key(f)] = render.Occurrences(f)
	}
	return out
}

// errNoRec is the error for a recommendation the list doesn't have.
var errNoRec = errors.New("no recommendation")

// resolveRec finds the recommendation a person named in run, by the number a
// run shows or by its id, with its status from l. A number is looked up in
// the run alone: an item only the status file has keeps a number from an
// older run. A number no record has is tried as an id, which can be digits.
// It returns the saved record too, for its cases.
func resolveRec(run *store.Run, l propose.List, ref string) (propose.Rec, store.Recommendation, error) {
	found := run.Opportunities()
	n, numErr := strconv.Atoi(ref)
	if numErr == nil && n > 0 {
		if i := slices.IndexFunc(found, func(f store.Recommendation) bool { return f.Number == n }); i >= 0 {
			return recIn(l, found[i]), found[i], nil
		}
	}
	// The run's records first; an item only the status file has after.
	var named []propose.Rec
	var records []store.Recommendation
	for _, f := range found {
		if f.Ref() == ref || qualified(f) == ref {
			named, records = append(named, recIn(l, f)), append(records, f)
		}
	}
	if len(named) == 0 {
		for _, v := range l.Items {
			if v.Ref() == ref || qualified(v.Recommendation) == ref {
				// Its number is from an older run, which show does not read.
				r := v.Recommendation
				r.Number = 0
				named, records = append(named, v), append(records, r)
			}
		}
	}
	switch {
	case len(named) == 1:
		return named[0], records[0], nil
	case len(named) == 0 && numErr == nil:
		// A record from a pack the run did not load has no number by design;
		// only one from a loaded pack means the run predates numbers.
		if slices.ContainsFunc(found, func(f store.Recommendation) bool {
			return f.Number == 0 && slices.ContainsFunc(run.Packs, func(p store.Pack) bool { return p.ID == f.PackID })
		}) {
			return propose.Rec{}, store.Recommendation{}, fmt.Errorf("this run was saved before recommendations had numbers; run %s run for a new one", config.CommandName)
		}
		return propose.Rec{}, store.Recommendation{}, fmt.Errorf("%w %d in this run; %s recs lists them by id", errNoRec, n, config.CommandName)
	case len(named) == 0:
		return propose.Rec{}, store.Recommendation{}, fmt.Errorf("%w %s; %s recs --all lists them", errNoRec, ref, config.CommandName)
	}
	lines := make([]string, 0, len(named))
	for i, v := range named {
		number := "[-]"
		if n := records[i].Number; n > 0 {
			number = "[" + strconv.Itoa(n) + "]"
		}
		lines = append(lines, fmt.Sprintf("  %s %s  %s", number, oneLine(render.Text(qualified(records[i]))), oneLine(render.Text(v.Name))))
	}
	return propose.Rec{}, store.Recommendation{}, fmt.Errorf("%s names more than one recommendation; use its number or the id with its pack:\n%s", ref, strings.Join(lines, "\n"))
}

// recIn is f as l lists it, or as an open item where l leaves it out, as it
// does a model item from a stale refresh.
func recIn(l propose.List, f store.Recommendation) propose.Rec {
	if i := slices.IndexFunc(l.Items, func(v propose.Rec) bool { return status.Key(v.Recommendation) == status.Key(f) }); i >= 0 {
		return l.Items[i]
	}
	return propose.Rec{Recommendation: f.WithoutCases(), Status: status.Open, Caution: f.PackNote()}
}

// runList is an older saved run's recommendations with today's statuses. It
// does not use Listed, which judges freshness by today's refresh and adds
// today's status-only items.
func runList(run *store.Run, s status.Statuses) propose.List {
	l := propose.List{Items: []propose.Rec{}}
	for _, f := range run.Opportunities() {
		v := recIn(propose.List{}, f)
		if e, ok := s[status.Key(f)]; ok {
			v.Status, v.At, v.Note = e.Status, &e.At, e.Note
			if e.Status == status.Snoozed {
				until := e.At.Add(status.SnoozeFor)
				v.SnoozedUntil = &until
			}
		}
		l.Items = append(l.Items, v)
	}
	return l
}

// showRec prints the recommendation a person named, from the latest run or
// from the one --run names.
func showRec(g *globals, cmd *cobra.Command, ref string) error {
	run, l, err := showSource(g, cmd)
	if err != nil {
		return err
	}
	v, f, err := resolveRec(run, l, ref)
	if err != nil && run.ID == "" && len(l.Items) == 0 {
		// recsLatest reads a missing run as empty.
		return errNoReport
	}
	g.track(telemetry.Of(analytics.TrackDramEvidenceViewed, analytics.DramEvidenceViewedProperties{Resolved: err == nil}))
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(l.Items, func(i propose.Rec) bool { return status.Key(i.Recommendation) == status.Key(v.Recommendation) }) {
		// Listed leaves out a model item from a stale refresh; status commands
		// cannot find it until a refresh lists it again.
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), ui.Caution("Not in the current list: the last refresh is stale. Run "+config.CommandName+" recs refresh before you act on it."))
	}
	return emitResult(cmd, v, render.RecommendationWith(render.Occurrences(f)))
}

// showSource is the run show reads and its list. --run reads an older run;
// only show takes it, so a status change always acts on the latest run.
func showSource(g *globals, cmd *cobra.Command) (*store.Run, propose.List, error) {
	id, _ := cmd.Flags().GetString("run")
	if id == "" {
		l, run, err := recsLatest(g)
		return run, l, err
	}
	state := g.stateDir().Path
	run, err := store.Load(state, id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, propose.List{}, fmt.Errorf("no saved run %s", id)
	}
	if err != nil {
		return nil, propose.List{}, err
	}
	s, err := status.Load(state)
	if err != nil {
		return nil, propose.List{}, err
	}
	return run, runList(run, s), nil
}

func findRec(g *globals, id string) (propose.Rec, error) {
	l, err := recsList(g)
	if err != nil {
		return propose.Rec{}, err
	}
	var found []propose.Rec
	for _, v := range l.Items {
		if v.Ref() == id || qualified(v.Recommendation) == id {
			found = append(found, v)
		}
	}
	if _, err := strconv.Atoi(id); len(found) == 0 && err == nil {
		return propose.Rec{}, fmt.Errorf("%w %s: status commands take the id, not the number; %s recs show %s prints it", errNoRec, id, config.CommandName, id)
	}
	if len(found) == 0 {
		return propose.Rec{}, fmt.Errorf("%w %s; %s recs --all lists them", errNoRec, id, config.CommandName)
	}
	if len(found) > 1 {
		// Acting on the first of 2 packs' items would change one the person may not have read.
		lines := make([]string, 0, len(found))
		for _, v := range found {
			lines = append(lines, fmt.Sprintf("  %s  %s, %s", oneLine(render.Text(qualified(v.Recommendation))), oneLine(render.Text(v.Name)), v.Status))
		}
		return propose.Rec{}, fmt.Errorf("%s names more than one recommendation; use the id with its pack:\n%s", id, strings.Join(lines, "\n"))
	}
	return found[0], nil
}

// qualified is f's id with its pack, which show and the status commands take
// where 2 packs share an id.
func qualified(f store.Recommendation) string { return f.PackID + ":" + f.Ref() }

func recsShowCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "show NUMBER|ID",
		Short: "Show one recommendation in full: the sessions behind it and the prompt that fixes it",
		Long: "Show one recommendation in full: the problem, the change, the sessions behind it, and the prompt that fixes it.\n" +
			"Name it by its id, which each recommendation shows, or by the number " + config.CommandName + " run --plain shows. The sessions quote your prompts, so --json leaves them out.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return showRec(g, cmd, args[0])
		},
	}
	c.Flags().String("run", "", "Read this saved run instead of the latest")
	return c
}

// setRec saves a status for the recommendation with id and returns it as
// now saved. A note given as nil keeps the one saved. Restoring an item puts
// it back on the list, so only a fixed, snoozed or dismissed one the latest
// refresh still has can be restored; a fix in progress can always be
// cancelled, and drops off the list where the refresh no longer has it.
func setRec(g *globals, id, want string, note *string, via recVia) (propose.Rec, error) {
	v, err := findRec(g, id)
	if err != nil {
		return v, err
	}
	if want == status.Open {
		if v.Status == status.Open {
			return v, fmt.Errorf("%s is already open", id)
		}
		if !v.Restorable {
			return v, fmt.Errorf("%s is no longer in your history's recommendations, so it can't come back; it stays %s", id, v.Status)
		}
	}
	kept := v.Note
	if note != nil {
		kept = strings.TrimSpace(*note)
	}
	at := time.Now()
	if err := status.Set(g.stateDir().Path, v.Recommendation, want, kept, at); err != nil {
		return v, err
	}
	// Repeating a status is no new action; a send is.
	if v.Status != want || via.send {
		e := recActioned(v, want, typedNote(want, note), via)
		since, first := improvementMarks(g.state, e.Action, at)
		e.SinceFirstSetup, e.FirstImprovement = analytics.DramRecommendationActionedSinceFirstSetup(since), first
		e.Age = telemetry.AgeOf[analytics.DramRecommendationActionedAge](telemetry.SeenAt(g.state, status.Key(v.Recommendation)), at)
		e.RecId = telemetry.Opt(recIDOf(g.state, status.Key(v.Recommendation)))
		g.track(telemetry.Of(analytics.TrackDramRecommendationActioned, e))
	}
	now, err := findRec(g, id)
	if errors.Is(err, errNoRec) && v.Status == status.InProgress && want == status.Open {
		// A cancelled fix the refresh no longer has is unlisted, as if never started.
		v.Status, v.At, v.Note, v.Restorable = status.Open, nil, "", false
		return v, nil
	}
	return now, err
}

// sessionHow is the --how the plugin gives a fix it put in the prompt box.
const sessionHow = "session"

// typedNote is whether a person wrote note, not the plugin.
func typedNote(want string, note *string) bool {
	if note == nil {
		return false
	}
	n := strings.TrimSpace(*note)
	return n != "" && (want != status.InProgress || n != sessionHow)
}

// noteFlag is a note flag's value, or nil when it was not given.
func noteFlag(cmd *cobra.Command, name string) *string {
	if f := cmd.Flags().Lookup(name); f == nil || !f.Changed {
		return nil
	}
	v, _ := cmd.Flags().GetString(name)
	return &v
}

var recVias = map[string]analytics.DramRecommendationActionedVia{"": analytics.DramRecommendationActionedVia_List, "list": analytics.DramRecommendationActionedVia_List, "hint": analytics.DramRecommendationActionedVia_Hint}

func recsStatusCommand(g *globals, use, short, want, confirmation string) *cobra.Command {
	c := &cobra.Command{
		Use:   use + " ID",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			how := noteFlag(cmd, "reason")
			if want != status.Dismissed {
				how = new(string)
			}
			via, _ := cmd.Flags().GetString("via")
			from, ok := recVias[via]
			if !ok {
				return fmt.Errorf("--via must be list or hint")
			}
			v, err := setRec(g, args[0], want, how, recVia{view: analytics.DramRecommendationActionedView_Command, from: from})
			if err != nil {
				return err
			}
			return emitResult(cmd, v, render.RecommendationStatusChanged(confirmation))
		},
	}
	c.Flags().String("via", "", "What led to it: list, or the Claude Code plugin's hint")
	_ = c.Flags().MarkHidden("via")
	if want == status.Dismissed {
		c.Flags().String("reason", "", "Why it doesn't apply, which the next refresh reads")
	}
	return c
}

func recsFixCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "fix ID",
		Short: "Print the prompt that fixes a recommendation, and mark it in progress",
		Long: "Print the prompt that applies a recommendation, for your agent to run, and mark it in progress.\n" +
			"Later refreshes confirm the fix when the problem's signal falls, or reopen it when it doesn't.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := setRec(g, args[0], status.InProgress, noteFlag(cmd, "how"), recVia{view: analytics.DramRecommendationActionedView_Command})
			if err != nil {
				return err
			}
			return emitResult(cmd, v, render.FixPrompt)
		},
	}
	c.Flags().String("how", "", "How you are applying it, kept with the recommendation")
	return c
}

func recsRefreshCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "refresh",
		Short: "Ask the packs that use a model to propose again, now, with your agent",
		Long: "Run every installed pattern that detects with a model over the last two weeks of your history, asking each agent account once, and check each proposal against that history.\n" +
			"A run does this for you once a day, spending at most 7 days' share of your AI budget in any 7 days; this ignores that interval and that pace, and may spend what is left of the 30-day budget. " +
			"A call is skipped when nothing it would read has changed, and reads a sample of the sessions when the budget can't cover them all. Calls are charged to your AI budget, as reviews are.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := g.stateDir()
			estimate, _ := cmd.Flags().GetBool("estimate")
			s, err := config.LoadSettings(w.Path)
			if err != nil {
				if !estimate {
					g.trackRun(nil, analytics.DramRunCompletedTrigger_Refresh, time.Now(), classed(analytics.DramRunCompletedErrorClass_Settings, err), runOutcome{})
				}
				return err
			}
			if estimate {
				var es []propose.AccountEstimate
				err = runAIProgress(cmd.Context(), cmd, "Reading your last two weeks", func(ctx context.Context) (err error) {
					es, err = estimateRecs(ctx, w, s)
					return err
				})
				if err != nil {
					return err
				}
				return emitResult(cmd, es, render.RefreshEstimate)
			}
			started := time.Now()
			defer markReviewRunning(w.Path, started, s.RunConfig().Duration)()
			var out refreshOutcome
			err = runAIProgress(cmd.Context(), cmd, "Finding recommendations in your last two weeks", func(ctx context.Context) error {
				var err error
				out, err = refreshRecs(ctx, w, s, spinnerProgress(func(line string) { _, _ = fmt.Fprintln(cmd.ErrOrStderr(), line) }), false)
				return err
			})
			g.track(out.life.events...)
			g.trackRun(nil, analytics.DramRunCompletedTrigger_Refresh, started, err, runOutcome{read: out.read, usage: out.usage, byAgent: out.byAgent, refresh: &out})
			if err != nil {
				return err
			}
			l, err := recsList(g)
			if err != nil {
				return err
			}
			return emitResult(cmd, l.Active(), render.Recommendations)
		},
	}
	c.Flags().Bool("estimate", false, "Print what an automatic refresh would read and spend for each account, without calling a model")
	return c
}

// estimateRecs collects the last two weeks under the run lock and works out
// what a paced refresh would read and spend for every model pattern. It
// calls no model and writes neither the ledger nor the candidates.
func estimateRecs(ctx context.Context, w *pipeline.StateDir, s *config.Settings) ([]propose.AccountEstimate, error) {
	ctx, cancel := context.WithTimeout(ctx, s.RunConfig().Duration)
	defer cancel()
	run, set, budget, err := beginRecs(ctx, w, s)
	if err != nil {
		return nil, err
	}
	defer run.Close()
	agents := reviewOptions(s)
	p := &propose.Proposer{Budget: budget, Headroom: agents.Headroom, AddedPercent: s.Budget.AddedPercent}
	out := []propose.AccountEstimate{}
	// One row per call: the built-in patterns' shared call, then each of the
	// added packs' calls.
	for _, call := range detection.ModelPatterns(set) {
		es, err := propose.Estimate(w.Path, run.Input, propose.RefreshOptions{
			Proposer: p, Configs: configsOf(call), Now: time.Now(),
			AgentFor: func(source, root string) (agent.Config, string) {
				return agents.AgentForLocation(source, root), s.Agents.Of(source).RecommendModel
			},
		})
		if err != nil {
			return nil, err
		}
		out = append(out, es...)
	}
	return out, nil
}

// configsOf are the included patterns' propose configurations.
func configsOf(in []detection.Included) []propose.Config {
	out := make([]propose.Config, 0, len(in))
	for _, one := range in {
		out = append(out, propose.ConfigFrom(one.Pattern))
	}
	return out
}

// beginRecs takes the run lock, collects the window the model patterns read,
// and loads the usage ledger. The caller closes the run.
func beginRecs(ctx context.Context, w *pipeline.StateDir, s *config.Settings) (*pipeline.Run, *pack.Set, *pipeline.Budget, error) {
	cfg := s.RunConfig()
	if err := cfg.Validate(w.Path); err != nil {
		return nil, nil, nil, classed(analytics.DramRunCompletedErrorClass_Settings, err)
	}
	set, err := loadPacks(w.Path, "")
	if err != nil {
		return nil, nil, nil, classed(analytics.DramRunCompletedErrorClass_Packs, err)
	}
	cfg.Days = proposeDays(set)
	run, err := w.Begin(ctx, pipeline.RunOptions{Config: cfg, Packs: set})
	if err != nil {
		return nil, nil, nil, err
	}
	budget, err := pipeline.LoadBudget(w.Path, cfg.Budget)
	if err != nil {
		run.Close()
		return nil, nil, nil, err
	}
	return run, set, budget, nil
}

// refreshOutcome is what a refresh did: a line per call, what its calls used
// and how they ended, and what it did to each recommendation.
type refreshOutcome struct {
	sampled []string
	usage   collected.RunUsage
	byAgent map[string]collected.RunUsage
	calls   propose.Outcomes
	read    historyRead
	life    recLife
}

// refreshRecs collects the last two weeks under the run lock, proposes from
// them, and amends the newest saved run with what survived. It saves no
// report, so the saved report keeps the window from settings. Paced holds
// the calls to the 7-day pace. Its outcome is set even when it fails.
func refreshRecs(ctx context.Context, w *pipeline.StateDir, s *config.Settings, progress func(string), paced bool) (refreshOutcome, error) {
	var out refreshOutcome
	ctx, cancel := context.WithTimeout(ctx, s.RunConfig().Duration)
	defer cancel()
	run, set, budget, err := beginRecs(ctx, w, s)
	if err != nil {
		return out, err
	}
	defer run.Close()
	out.read = readOf(run.Input)
	// A refresh before any run has been saved has no record to amend, so it
	// runs the code checks first. So does one after a working pack's run: its
	// findings came from packs this refresh did not load.
	latest, err := store.LoadLatest(w.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	if latest == nil || slices.ContainsFunc(latest.Packs, func(p store.Pack) bool { return p.Kind == "local" && p.Repo == "" }) {
		if _, err := run.Check(ctx); err != nil {
			return out, err
		}
	}
	agents := reviewOptions(s)
	var measured []propose.Measurement
	m := proposeModel{
		dir: w.Path, report: run.Input, now: time.Now(), paced: paced,
		measured: func(x propose.Measurement) { measured = append(measured, x) },
		proposer: &propose.Proposer{Budget: budget, Headroom: agents.Headroom, AddedPercent: s.Budget.AddedPercent, Open: openAgent},
		agentFor: func(source, root string) (agent.Config, string) {
			return agents.AgentForLocation(source, root), s.Agents.Of(source).RecommendModel
		},
		progress: func(account string) { progress("Proposing for " + account) },
	}
	before, err := propose.LoadCandidates(w.Path)
	if err != nil {
		return out, err
	}
	was, err := status.Load(w.Path)
	if err != nil {
		return out, err
	}
	_, err = w.Amend(ctx, set, m)
	out.usage, out.byAgent, out.calls = m.proposer.Usage(), m.proposer.UsageByAgent(), m.proposer.Outcomes()
	if err != nil {
		// The refresh stamped the candidates before the amend failed, and the
		// once-a-day gate reads that stamp, so it is put back.
		return out, errors.Join(err, propose.Restamp(w.Path, before.RefreshedAt))
	}
	// The refresh is saved; a failed prune only leaves stale records for the
	// next refresh to prune.
	_ = pruneCalls(w.Path, set)
	// The refresh is saved; failing to re-read it only loses its events.
	after, err := propose.LoadCandidates(w.Path)
	if err != nil {
		return out, nil
	}
	out.sampled = after.SampledLines(m.now)
	out.life = recLifeOf(w.Path, before, after, was, m.now)
	out.life.events = append(out.life.events, measuredEvents(w.Path, measured, m.now)...)
	return out, nil
}

// pruneCalls deletes the records of calls that set's packs no longer make.
// A set that skipped a pack does not know that pack's calls, so it keeps
// every record.
func pruneCalls(dir string, set *pack.Set) error {
	if set == nil || len(set.Skipped()) > 0 {
		return nil
	}
	calls := [][]propose.Config{}
	for _, call := range detection.ModelPatterns(set) {
		calls = append(calls, configsOf(call))
	}
	return propose.PruneCalls(dir, calls)
}

// proposeModel runs detection.model blocks: it proposes for every account
// with history and verifies what came back against it.
type proposeModel struct {
	dir      string
	report   *collected.Report
	now      time.Time
	paced    bool
	proposer *propose.Proposer
	agentFor func(source, root string) (agent.Config, string)
	progress func(string)
	measured func(propose.Measurement)
}

func (m proposeModel) Usage() collected.RunUsage { return m.proposer.Usage() }

func (m proposeModel) ProposeAll(ctx context.Context, in []detection.Included) (map[string][]store.Recommendation, error) {
	cfgs := configsOf(in)
	c, err := propose.Refresh(ctx, m.dir, m.report, propose.RefreshOptions{
		Proposer: m.proposer,
		Configs:  cfgs,
		AgentFor: m.agentFor,
		Progress: m.progress,
		Now:      m.now,
		Paced:    m.paced,
		Measured: m.measured,
	})
	if err != nil {
		return nil, err
	}
	out := map[string][]store.Recommendation{}
	for _, cfg := range cfgs {
		out[cfg.PatternID] = c.Verified(cfg)
	}
	return out, nil
}

// openAgent starts an agent's CLI for one account; tests replace it.
var openAgent = func(ctx context.Context, name string, c agent.Config) (agent.Runner, func(), error) {
	session, err := agent.Open(ctx, name, c)
	if err != nil {
		return nil, nil, err
	}
	return session, func() { _ = session.Close() }, nil
}

// canBrowse reports whether the list can be browsed rather than printed:
// both ends are terminals and nothing asked for machine output.
func canBrowse(cmd *cobra.Command) bool {
	if asJSON(cmd) {
		return false
	}
	return render.Terminal(cmd.OutOrStdout()) && cmd.InOrStdin() == os.Stdin && render.Terminal(os.Stdin)
}

// recsRead is the browser's title line when the list is opened on its own:
// when the last propose call ran.
func recsRead(l propose.List) string {
	if l.RefreshedAt == nil {
		return ""
	}
	return "updated " + text.Ago(*l.RefreshedAt, time.Now())
}

// proposeDays is the widest history window any model pattern asks for, so
// one collection covers them all.
func proposeDays(set *pack.Set) int {
	days := propose.Defaults().WindowDays
	for _, p := range set.Packs() {
		for _, pat := range p.Patterns {
			if pat.ModelBlock() != nil {
				days = max(days, propose.ConfigFrom(pat).WindowDays)
			}
		}
	}
	return days
}
