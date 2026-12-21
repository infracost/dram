package cmds

// This file is pack replay: it runs the installed packs and the working pack
// over the same history on this machine and names the patterns that now say
// something different, so a rule change is judged against real sessions.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/detection"
	"github.com/infracost/dram/internal/eval"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/setuplog"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/packs"
	"github.com/spf13/cobra"
)

// replayView is what a replay found, and what --json emits.
type replayView struct {
	Pack      string         `json:"pack"`
	Since     time.Time      `json:"since"`
	Sessions  int            `json:"sessions"`
	Changes   []replayChange `json:"changes"`
	Unchanged int            `json:"unchanged"`
	Silent    int            `json:"silent"`
	// Findings are the newest cases, up to 20 per check, the working pack's
	// code checks fired on, to label by hand. Only --json emits them.
	Findings []replayFinding `json:"findings"`
}

// replayFinding is one case a pattern's check fired on: its unit and the
// record it cites.
type replayFinding struct {
	Pattern    string    `json:"pattern"`
	Check      string    `json:"check"`
	Unit       string    `json:"unit"`
	SessionID  string    `json:"session_id"`
	EvidenceID string    `json:"evidence_id"`
	Index      int       `json:"index"`
	At         time.Time `json:"at,omitzero"`
	Detail     string    `json:"detail,omitempty"`
}

// replayChange is one pattern the working pack makes say something else.
type replayChange struct {
	Pattern string `json:"pattern"`
	Was     string `json:"was"`
	Now     string `json:"now"`
}

// patternState is what one pattern's code checks said: the shown summary,
// and the cases and copy behind it, compared but not printed.
type patternState struct{ shown, cases, copy string }

func packReplayCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "replay [DIR] --since 30d",
		Short: "Show what a working pack changes across your own history",
		Long: "Read the sessions on this machine since --since once, run the installed packs and then the same packs with DIR in place over them, and name every pattern that now says something different.\n" +
			"Settings, CLI and pack upgrades are the same on both sides, so only the edit in DIR shows. DIR defaults to the current directory when it holds pack.yaml.\n" +
			"It re-detects; it does not re-judge, so model blocks are left out. It reads only history the agents have not yet deleted, writes nothing and needs no account.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, _ := cmd.Flags().GetString("since")
			if v == "" {
				return errors.New("replay needs --since, such as --since 30d")
			}
			since, err := sinceOf(v)
			if err != nil {
				return err
			}
			dir, err := replayDir(args)
			if err != nil {
				return err
			}
			out, err := replayCmd(cmd, g, dir, since)
			if err != nil {
				return &ExitError{Code: int(eval.Unrun), Err: err}
			}
			return emitResult(cmd, *out, spaced(writeReplay))
		},
	}
	c.Flags().String("since", "", "How far back to read: a span such as 30d, or YYYY-MM-DD")
	return c
}

func replayCmd(cmd *cobra.Command, g *globals, dir string, since time.Time) (*replayView, error) {
	sources, pol, err := addedSources(g.state)
	if err != nil {
		return nil, err
	}
	// The working load below warns about skipped packs; this one would
	// repeat every warning.
	installed, err := pack.LoadAll(packs.FS(), packs.Roots, sources, pol)
	if err != nil {
		return nil, err
	}
	working, err := loadWithLocal(g.state, dir)
	if err != nil {
		return nil, err
	}
	w := g.stateDir()
	s, err := config.LoadSettings(w.Path)
	if err != nil {
		return nil, err
	}
	cfg := s.RunConfig()
	cfg.Start = since
	if err := cfg.Validate(w.Path); err != nil {
		return nil, err
	}
	var report *collected.Report
	// Read under the run's time limit, as a run is, with the same progress line.
	err = runAIProgress(cmd.Context(), cmd, "Reading local AI histories…", func(ctx context.Context) error {
		ctx, cancel := pipeline.RunOptions{Config: cfg}.Bounded(ctx)
		defer cancel()
		var err error
		report, err = w.Preview(ctx, cfg)
		return err
	})
	if err != nil {
		return nil, err
	}
	pipeline.ReadSetup(report, installed, working)
	now := time.Now()
	past := setuplog.Load(w.Path, now)
	return diffRuns(installed, working, detection.CheckedAll(installed, report, past, now), detection.CheckedAll(working, report, past, now), dir, since), nil
}

// replayDir is the working pack: the directory given, or the current one
// when it holds a pack.
func replayDir(args []string) (string, error) {
	if len(args) == 1 {
		return fsutil.Absolute(args[0]), nil
	}
	if _, err := os.Stat("pack.yaml"); err != nil {
		return "", errors.New("give a pack directory, or run this in one: no pack.yaml here")
	}
	return fsutil.Absolute("."), nil
}

// diffRuns names each pattern whose code checks say something different with
// the working pack than with the installed one.
func diffRuns(installed, working *pack.Set, before, after *store.Run, dir string, since time.Time) *replayView {
	out := &replayView{Since: since, Sessions: after.Sessions, Changes: []replayChange{}}
	for _, p := range working.Packs() {
		if p.Source == dir {
			out.Pack = p.Manifest.ID
		}
	}
	out.Findings = findingsOf(after, out.Pack)
	had, has := stateOf(before), stateOf(after)
	// Only patterns with code checks: replay never runs a model, so a model-only
	// pattern could never be tested. Both sets, so one the edit removed counts.
	ids := map[string]bool{}
	for _, set := range []*pack.Set{installed, working} {
		for _, pat := range set.Patterns() {
			if len(pat.CodeChecks()) > 0 {
				ids[pat.Manifest.ID] = true
			}
		}
	}
	for id := range had {
		ids[id] = true
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		was, now := had[id], has[id]
		switch {
		case was.shown != now.shown:
			out.Changes = append(out.Changes, replayChange{Pattern: id, Was: orNone(was.shown), Now: orNone(now.shown)})
		case was.cases != now.cases:
			out.Changes = append(out.Changes, replayChange{Pattern: id, Was: was.shown, Now: now.shown + " (different cases)"})
		case was.copy != now.copy:
			out.Changes = append(out.Changes, replayChange{Pattern: id, Was: was.shown, Now: now.shown + " (different copy)"})
		case was.shown == "":
			out.Silent++
		default:
			out.Unchanged++
		}
	}
	return out
}

// stateOf is what each pattern's code checks said in a run. A model's items
// are left out: a replay re-detects the rules and never calls a model.
func stateOf(r *store.Run) map[string]patternState {
	out := map[string]patternState{}
	for _, f := range r.Recommendations {
		if f.ItemID != "" {
			continue
		}
		cases, _ := json.Marshal(f.Checks)
		copied, _ := json.Marshal([]any{f.Name, f.Text, f.Figures})
		out[f.PatternID] = patternState{
			// The distinct count over every case, not the cases a run keeps.
			shown: string(f.Status) + " " + cmp.Or(f.Figures["count"], strconv.Itoa(f.Count())),
			cases: string(cases), copy: string(copied),
		}
	}
	return out
}

// findingsOf lists the cases the working pack's code checks fired on that
// the run kept, the newest store.KeptOccurrences per check, by pattern,
// check and time. A case with no unit is a call.
func findingsOf(r *store.Run, packID string) []replayFinding {
	out := []replayFinding{}
	for _, f := range r.Recommendations {
		if f.ItemID != "" || f.PackID != packID {
			continue
		}
		for _, c := range f.Checks {
			for _, o := range c.Occurrences {
				out = append(out, replayFinding{
					Pattern: f.PatternID, Check: cmp.Or(c.ID, c.Block), Unit: cmp.Or(o.Unit, "call"),
					SessionID: o.SessionID, EvidenceID: o.EvidenceID, Index: o.Index, At: o.At, Detail: o.Detail,
				})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b replayFinding) int {
		return cmp.Or(cmp.Compare(a.Pattern, b.Pattern), cmp.Compare(a.Check, b.Check), a.At.Compare(b.At))
	})
	return out
}

// orNone is a pattern's state, or none when it produced no finding.
func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// writeReplay prints the patterns the working pack changes, then what the
// replay could and could not see.
func writeReplay(w io.Writer, v replayView) error {
	var err error
	line := func(format string, a ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format, a...)
		}
	}
	line("%s over %s since %s\n", v.Pack, text.Plural(v.Sessions, "session"), v.Since.Format(time.DateOnly))
	if len(v.Changes) == 0 {
		line("  Nothing changed across %s.\n", text.Plural(v.Unchanged, "pattern"))
	} else {
		line("  Changed: %d. Unchanged: %d.\n", len(v.Changes), v.Unchanged)
		for _, c := range v.Changes {
			line("    %-34s %s -> %s\n", c.Pattern, c.Was, c.Now)
		}
	}
	if v.Silent > 0 {
		line("  Matched nothing on either side, so not tested by this window: %d.\n", v.Silent)
	}
	line("\nThe installed packs and the working pack ran over the same sessions, so\n")
	line("only the edit shows. It re-detects; it does not re-judge, and it reaches\n")
	line("only history the agents have not yet deleted.\n")
	return err
}

// sinceOf reads --since: a span such as 30d, or a date the other commands
// take.
func sinceOf(v string) (time.Time, error) {
	if days, ok := strings.CutSuffix(v, "d"); ok {
		n, err := strconv.Atoi(days)
		if err == nil && n > 0 {
			return time.Now().AddDate(0, 0, -n), nil
		}
	}
	at, err := runDate(v, false)
	if err != nil {
		return time.Time{}, fmt.Errorf("--since: use a span such as 30d, or %w", err)
	}
	return at, nil
}
