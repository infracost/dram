package cmds

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/infracost/dram/internal/eval"
	"github.com/infracost/dram/internal/ui"
	"github.com/infracost/dram/packs"

	"github.com/spf13/cobra"
)

// evalView is what --json emits: the verdict and counts whatever called the
// command annotates with, then every case.
type evalView struct {
	Verdict     int           `json:"verdict"`
	Passed      int           `json:"passed"`
	Failed      int           `json:"failed"`
	Unevaluable int           `json:"unevaluable"`
	Errors      int           `json:"errors"`
	Unheld      []string      `json:"unheld"`
	Results     []eval.Result `json:"results"`
}

func packEvalCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "eval [DIR]",
		Short: "Run a pack's evaluation cases against its checked-in fixtures",
		Long: "Run every pattern's eval/cases.jsonl through the same detection path a run takes, and fail if any case gives the wrong answer.\n" +
			"With no DIR this is the packs built into the binary. Nothing is written, no model is called and no account is needed.\n" +
			"A case whose detection needs a check block this build does not run is reported as unevaluable. It is not a pass, and a pattern with no case that ran fails.\n" +
			"Exit 0 when every declared case gave its answer, 1 when one was wrong or a pattern was held to nothing, 2 when a case could not be run at all.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := evalReport(args)
			if err != nil {
				// A pack that does not load, or a case file that does not
				// read, judged nothing, which is not the same as a failure.
				return &ExitError{Code: int(eval.Unrun), Err: err}
			}
			if err := emitResult(cmd, view(report), spaced(writeEvalView)); err != nil {
				return err
			}
			if v := report.Verdict(); v != eval.Green {
				return &ExitError{Code: int(v)}
			}
			return nil
		},
	}
	return c
}

// evalReport evaluates the directory asked for, or the packs built in.
func evalReport(args []string) (*eval.Report, error) {
	if len(args) == 1 {
		return eval.Dir(args[0])
	}
	return eval.Run(packs.FS(), packs.Roots)
}

func view(r *eval.Report) evalView {
	return evalView{
		Verdict: int(r.Verdict()), Passed: r.Passed(), Failed: len(r.Failed()),
		Unevaluable: len(r.Unjudged()), Errors: len(r.Errors()),
		Unheld: r.Unheld(), Results: r.Results,
	}
}

func writeEvalView(w io.Writer, v evalView) error { return writeEval(w, v.report()) }

// report is the view read back as a report, so one renderer serves both.
func (v evalView) report() *eval.Report { return &eval.Report{Results: v.Results} }

// writeEval prints a line per pattern, then names every case that did not
// pass with what it expected, what it got and the case's own why line.
func writeEval(w io.Writer, r *eval.Report) error {
	var err error
	line := func(format string, a ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format, a...)
		}
	}
	for _, id := range r.Patterns() {
		line("%-34s %s\n", id, tally(r, id))
		judged(line, r, id)
	}
	section(line, "Wrong answer", r.Failed(), func(one eval.Result) string {
		return fmt.Sprintf("expected %s, got %s", one.Expected, one.Got)
	})
	section(line, "Could not run", r.Errors(), func(one eval.Result) string { return one.Reason })
	byReason(line, r.Unjudged())
	if held := r.Unheld(); len(held) > 0 {
		line("\nHeld to nothing, so a pass would say nothing about them:\n")
		for _, id := range held {
			line("  %s\n", id)
		}
	}
	return err
}

// judged lists the pattern's cases that ran, under its tally. One that could
// not run is left to the sections below, which say what is missing.
func judged(line func(string, ...any), r *eval.Report, id string) {
	for _, one := range r.Results {
		if one.Pattern != id || (one.Outcome != eval.Pass && one.Outcome != eval.Fail) {
			continue
		}
		mark := " "
		if one.Outcome == eval.Fail {
			mark = ui.GlyphFail
		}
		line("  %s %-10s %-28s %s\n", mark, one.CaseID, one.Got, one.Why)
		if len(one.HeldBy) > 0 {
			line("      held by %s, settings read %s\n", strings.Join(one.HeldBy, ", "), one.SetupReadAt.UTC().Format(time.DateOnly))
		}
	}
}

// section names one kind of result, with each case's own why line under it.
func section(line func(string, ...any), title string, results []eval.Result, detail func(eval.Result) string) {
	if len(results) == 0 {
		return
	}
	line("\n%s:\n", title)
	for _, one := range results {
		line("  %s %s  %s\n", one.Pattern, one.CaseID, detail(one))
		if one.Why != "" {
			line("      %s\n", one.Why)
		}
	}
}

// byReason names the cases this build cannot judge, grouped by what is
// missing. They are listed rather than explained one by one: the reason is
// the same for every case under it, and the list is long.
func byReason(line func(string, ...any), results []eval.Result) {
	if len(results) == 0 {
		return
	}
	order := []string{}
	cases := map[string][]string{}
	for _, one := range results {
		if _, seen := cases[one.Reason]; !seen {
			order = append(order, one.Reason)
		}
		cases[one.Reason] = append(cases[one.Reason], one.Pattern+" "+one.CaseID)
	}
	line("\nNot judged, so not passed:\n")
	for _, reason := range order {
		line("  %s\n", reason)
		for _, one := range cases[reason] {
			line("    %s\n", one)
		}
	}
}

// tally is one pattern's counts, leaving out the kinds it has none of.
func tally(r *eval.Report, id string) string {
	counts := map[eval.Outcome]int{}
	for _, one := range r.Results {
		if one.Pattern == id {
			counts[one.Outcome]++
		}
	}
	total := 0
	var parts []string
	for _, k := range []struct {
		outcome eval.Outcome
		word    string
	}{
		{eval.Pass, "passed"}, {eval.Fail, "failed"},
		{eval.Unevaluable, "unevaluable"}, {eval.Errored, "could not run"},
	} {
		total += counts[k.outcome]
		// Passed is the fraction; the rest say why the other cases are not in
		// it, since an unevaluable case is not a pass.
		if counts[k.outcome] > 0 && k.outcome != eval.Pass {
			parts = append(parts, fmt.Sprintf("%d %s", counts[k.outcome], k.word))
		}
	}
	if total == 0 {
		return "no cases"
	}
	return strings.TrimSpace(fmt.Sprintf("[%d/%d] %s", counts[eval.Pass], total, strings.Join(parts, ", ")))
}
