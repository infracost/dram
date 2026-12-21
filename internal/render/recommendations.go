package render

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
)

// Recommendations prints the list as the plugin's Recommendations tab draws
// it, each item as a card.
func Recommendations(w io.Writer, l propose.List) error {
	return recommendations(w, l, func(v *View, i propose.Rec, now time.Time) { v.recCard(i, changeLines, now) })
}

// RecommendationsFullWith prints the list with each item in full, as show
// prints it, its prompt indented under it. Cases are keyed by status.Key.
func RecommendationsFullWith(cases map[string][]store.Occurrence) func(io.Writer, propose.List) error {
	return func(w io.Writer, l propose.List) error {
		return recommendations(w, l, func(v *View, i propose.Rec, now time.Time) {
			v.recDetails(i, cases[status.Key(i.Recommendation)], now)
			for _, line := range strings.Split(strings.TrimRight(Text(i.Text[store.SlotFixPrompt]), "\n"), "\n") {
				v.b.WriteString(strings.TrimRight("    "+line, " ") + "\n")
			}
		})
	}
}

func recommendations(w io.Writer, l propose.List, card func(*View, propose.Rec, time.Time)) error {
	now := time.Now()
	return renderView(w, func(v *View) {
		cmd := config.CommandName + " recommendations"
		called := false
		for _, p := range l.Problems {
			v.Paragraph(v.paint(ui.GlyphWarn+" "+p, ui.Caution))
		}
		for _, n := range l.Notes {
			v.Paragraph(v.paint(n, ui.Muted))
		}
		for _, key := range slices.Sorted(maps.Keys(l.Calls)) {
			r := l.Calls[key]
			if r.Problem == "" && r.Read != nil && !r.Read.Complete() {
				v.Paragraph(v.paint(readText(r), ui.Muted))
			}
			called = called || r.Status == propose.CallDone || r.Status == propose.CallUnchanged
		}
		switch {
		case len(l.Items) > 0 && l.RefreshedAt != nil:
			updated := "updated " + text.Ago(*l.RefreshedAt, now)
			v.line(strings.Repeat(" ", max(0, v.width-2-ansi.StringWidth(updated))) + v.paint(updated, ui.Muted))
		case l.RefreshedAt == nil && l.Reviewing:
			v.Paragraph("Dram is reviewing your sessions in the background. This takes a few minutes; run " + cmd + " again when it's done.")
		case l.RefreshedAt == nil:
			v.Paragraph("No recommendations yet. " + cmd + " refresh reads your last two weeks and finds some.")
		case l.Stale:
			v.Paragraph(fmt.Sprintf("The last refresh was on %s. %s refresh finds what applies now.", text.Date(*l.RefreshedAt), cmd))
		case called:
			v.Paragraph(fmt.Sprintf("Nothing to change from your history to %s.", text.Time(*l.RefreshedAt)))
		}
		for n, i := range l.Items {
			if n > 0 {
				v.line(v.paint(strings.Repeat("─", v.width-2), ui.Muted))
			}
			card(v, i, now)
		}
		hidden := l.Counts[status.Snoozed] + l.Counts[status.Fixed] + l.Counts[status.Dismissed]
		for _, i := range l.Items {
			if i.Status == status.Snoozed || i.Status == status.Fixed || i.Status == status.Dismissed {
				hidden--
			}
		}
		if hidden > 0 {
			v.Hint(fmt.Sprintf("%d more snoozed, fixed or dismissed; %s --all lists them.", hidden, cmd))
		}
	})
}

// RecommendationWith prints one item in full: its card with the whole
// change, what its saving rests on, the evidence, the sessions in cases, and
// the prompt that applies it, unwrapped so it can be copied as it is. The
// cases come from the saved run: a listed item has none.
func RecommendationWith(cases []store.Occurrence) func(io.Writer, propose.Rec) error {
	return func(w io.Writer, i propose.Rec) error {
		if err := renderView(w, func(v *View) { v.recDetails(i, cases, time.Now()) }); err != nil {
			return err
		}
		_, err := fmt.Fprintf(w, "%s\n", Text(i.Text[store.SlotFixPrompt]))
		return err
	}
}

// recDetails writes an item's whole card and the details show adds.
func (v *View) recDetails(i propose.Rec, cases []store.Occurrence, now time.Time) {
	v.recCard(i, 0, now)
	if i.PreviewNote != "" {
		v.hang("    ", v.paint("preview "+Text(i.PreviewNote), ui.Muted))
	}
	if i.Existing != "" {
		v.hang("    ", v.paint("edits ", ui.Muted)+Text(i.Existing))
	}
	if i.Savings != nil && i.Savings.Basis != "" {
		v.b.WriteString("\n")
		v.hang("    ", v.paint("how the saving is figured", ui.Muted))
		v.hang("    ", Text(i.Savings.Basis))
	}
	// A code finding counts no evidence; its sessions below are the evidence.
	if i.Evidence != nil || i.Signal != nil || len(cases) == 0 {
		v.b.WriteString("\n")
		v.hang("    ", v.paint("evidence", ui.Muted))
		v.hang("    ", oneLine(evidence(i.Recommendation)))
	}
	v.sessions(i, cases)
	v.advice(i.Text[store.SlotAdvice])
	if i.Note != "" {
		v.hang("    ", v.paint("note ", ui.Muted)+i.Note)
	}
	v.b.WriteString("\n")
	v.hang("    ", v.paint("prompt", ui.Muted))
}

// changeLines is how much of a change the list shows; show has it all.
const changeLines = 4

// recCard writes an item's card, with only the first lines of its change
// when lines is above 0. A snoozed item says when it is back, from now.
func (v *View) recCard(i propose.Rec, lines int, now time.Time) {
	tag := ""
	if i.Tag != "" {
		tag = " " + oneLine(i.Tag) + " "
	}
	title := ansi.Wrap(Text(i.Name), max(10, v.width-6-ansi.StringWidth(tag)), "")
	for n, line := range strings.Split(title, "\n") {
		if n == 0 {
			pad := max(1, v.width-2-ansi.StringWidth(line)-ansi.StringWidth(tag))
			v.b.WriteString("\n" + v.paint(line, ui.Bold) + strings.Repeat(" ", pad) + v.paint(tag, tagStyle(i.Tag)) + "\n")
		} else {
			v.b.WriteString(v.paint(line, ui.Bold) + "\n")
		}
	}
	if s := Text(i.Text[store.SlotSummary]); s != "" {
		v.hang("", v.paint(s, ui.Muted))
	}
	if note := i.PackNote(); note != "" {
		v.hang("", v.paint(oneLine(note), ui.Caution))
	}
	block := func(label, body string) {
		v.b.WriteString("\n")
		v.hang("    ", v.paint(label, ui.Muted))
		for _, line := range strings.Split(Text(body), "\n") {
			v.hang("    ", line)
		}
	}
	if i.Status == status.InProgress {
		v.hang("    ", v.paint(ui.GlyphProgress+" fixing", ui.Info))
	}
	if i.Status == status.Snoozed && i.SnoozedUntil != nil {
		v.hang("    ", v.paint("snoozed, "+text.BackIn(*i.SnoozedUntil, now), ui.Muted))
	}
	if (i.Status == status.Fixed || i.Status == status.Dismissed) && i.At != nil {
		v.hang("    ", v.paint(i.Status+" "+text.Ago(*i.At, now), ui.Muted))
	}
	block("problem", i.Text[store.SlotReport])
	change := strings.Split(strings.TrimSpace(i.Text[store.SlotNextStep]), "\n")
	if lines > 0 && len(change) > lines {
		change = append(change[:lines], "…")
	}
	block("change", strings.Join(change, "\n"))
	minutes, usd := savingsText(i)
	v.b.WriteString("\n")
	v.hang("    ", v.paint("estimated savings", ui.Muted))
	v.hang("    ", v.paint("time ", ui.Muted)+v.paint(minutes, ui.Bold))
	v.hang("    ", v.paint("cost ", ui.Muted)+v.paint(usd, ui.Bold))
	v.b.WriteString("\n")
	v.hang("    ", v.paint(Text(i.Ref()), ui.Muted))
}

// tagStyle colors a tag; the plugin has its own colors, which differ.
func tagStyle(tag string) func(string) string {
	switch tag {
	case "script", "instructions":
		return ui.Info
	case "config":
		return ui.Positive
	case "model":
		return ui.Caution
	}
	return ui.Brand
}

// savingsText is an item's time and cost a month, as the plugin writes them,
// a missing figure -.
func savingsText(i propose.Rec) (minutes, usd string) {
	minutes, usd = "-", "-"
	if i.Savings == nil {
		return minutes, usd
	}
	if m := i.Savings.MinutesPerMonth; m != nil {
		minutes = monthly(*m)
	}
	if d := i.Savings.USDPerMonth; d != nil {
		usd = text.Dollars(*d) + " per month"
	}
	return minutes, usd
}

// monthly is minutes a month, as an amount: minutes under two hours, else
// hours.
func monthly(minutes int) string {
	if minutes < 120 {
		return fmt.Sprintf("%d min per month", minutes)
	}
	return fmt.Sprintf("%sh per month", text.Grouped((minutes+30)/60))
}

// evidence says how often the citations show an item's problem and, apart
// from that, how often its signal matched in the window.
func evidence(i store.Recommendation) string {
	line := "No evidence counted"
	if e := i.Evidence; e != nil {
		line = fmt.Sprintf("Cited %s in %s", text.Plural(e.Count, "time"), text.Plural(e.Sessions, "session"))
		if e.SpendUSD != nil {
			line += ", " + text.Dollars(*e.SpendUSD) + " of spend in the cited ones"
		}
	}
	if s := i.Signal; s != nil && s.Type != propose.SignalNone {
		line += ". Signal: " + strings.TrimSpace(s.Type+" "+s.Value)
		if s.Project != "" {
			line += " in " + s.Project
		}
		if r := i.Rate; r != nil {
			line += fmt.Sprintf("; it matched %s in %s since %s", text.Plural(r.Occurrences, "time"), text.Plural(r.Sessions, "session"), text.Bound(r.Since))
		}
	} else {
		line += ". No signal: mark it done by hand once it is fixed"
	}
	return line + "."
}

// RecommendationStatusChanged confirms a status change.
func RecommendationStatusChanged(confirmation string) func(io.Writer, propose.Rec) error {
	return func(w io.Writer, i propose.Rec) error {
		_, err := fmt.Fprintf(w, "%s: %s\n", confirmation, i.Name)
		return err
	}
}

// FixPrompt prints the prompt that applies a recommendation.
func FixPrompt(w io.Writer, i propose.Rec) error {
	_, err := fmt.Fprintln(w, i.Text[store.SlotFixPrompt])
	return err
}

// readText says how much of an account's history its last call read, when
// some was cut to fit.
func readText(c propose.Call) string {
	r := c.Read
	line := fmt.Sprintf("%s: the last refresh read %s of %s and %s of %s", c.AccountLabel,
		text.Grouped(r.SessionsShown), text.Plural(r.Sessions, "session"), text.Grouped(r.PromptsShown), text.Plural(r.Prompts, "prompt"))
	if r.PromptsSummarised > 0 {
		how := "in full"
		if r.Shortened {
			how = "one by one"
		}
		line += fmt.Sprintf(" %s and summarized %s", how, text.Grouped(r.PromptsSummarised))
	}
	if r.Shortened {
		line += ", with prompts shortened and replies left out to fit"
	}
	if r.Sampled {
		line += fmt.Sprintf(", sampling sessions to fit the $%s of AI budget it could spend; a full read costs $%s", r.AllotmentUSD.StringFixed(2), r.FullReadUSD.StringFixed(2))
	}
	return line + "."
}

// RefreshEstimate prints what an automatic refresh would read and spend for
// each account, without calling a model.
func RefreshEstimate(w io.Writer, es []propose.AccountEstimate) error {
	var b strings.Builder
	if len(es) == 0 {
		b.WriteString("No account has history a model pattern reads.\n")
	}
	for _, e := range es {
		fmt.Fprintf(&b, "%s, %s, %s\n", e.Account, strings.Join(e.PatternIDs, " + "), e.Model)
		if e.Unchanged {
			fmt.Fprintf(&b, "  %s, unchanged since the last call: no call\n", text.Plural(e.Sessions, "session"))
			continue
		}
		if e.Skip != "" && e.FullReadUSD.IsZero() {
			// Nothing was priced, so there are no amounts to show.
			fmt.Fprintf(&b, "  %s, no call: %s\n", text.Plural(e.Sessions, "session"), e.Skip)
			continue
		}
		fmt.Fprintf(&b, "  sessions          %d, %d new since the last full read\n", e.Sessions, e.NewSessions)
		fmt.Fprintf(&b, "  fixed cost        $%s\n", e.FixedUSD.StringFixed(2))
		fmt.Fprintf(&b, "  full read         $%s\n", e.FullReadUSD.StringFixed(2))
		fmt.Fprintf(&b, "  this call's share $%s\n", e.AllotmentUSD.StringFixed(2))
		fmt.Fprintf(&b, "  7-day pace left   $%s\n", e.PaceLeftUSD.StringFixed(2))
		fmt.Fprintf(&b, "  30-day left       $%s\n", e.BudgetLeftUSD.StringFixed(2))
		if e.Skip != "" {
			fmt.Fprintf(&b, "  no call: %s\n", e.Skip)
		} else {
			fmt.Fprintf(&b, "  would read        %d of %d sessions\n", e.SessionsRead, e.Sessions)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
