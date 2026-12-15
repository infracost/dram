package render

// This file is the terminal renderer: the one implementation of Renderer in
// this binary. The Claude Code plugin is the second, in its own ticket.

import (
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
)

// Renderer draws a saved run. Slots are the text slots it can draw; it drops
// every other slot and never draws one slot in another's place.
type Renderer interface {
	Slots() []store.Slot
	Draw(w io.Writer, run *store.Run) error
}

// TerminalRenderer draws a run as stdout of a command.
type TerminalRenderer struct{}

// terminalSlots are what a terminal can draw. It has no surface to interrupt
// at, so it drops that slot rather than printing it somewhere else.
var terminalSlots = []store.Slot{store.SlotSummary, store.SlotReport, store.SlotNextStep, store.SlotAdvice, store.SlotFixPrompt}

// Slots are the slots the terminal draws.
func (TerminalRenderer) Slots() []store.Slot { return slices.Clone(terminalSlots) }

// Draw prints a run's recommendations, from both detection blocks and every
// installed pack, or says that nothing matched, so a blank
// screen never stands for a run that worked.
func (t TerminalRenderer) Draw(w io.Writer, run *store.Run) error {
	if run == nil {
		return nil
	}
	v := NewView(w)
	t.draw(v, run)
	return v.Flush(w)
}

func (t TerminalRenderer) draw(v *View, run *store.Run) {
	packs, matched := PacksNamed(run)
	lines := []string{text.Range(run.Window.Start, run.Window.End), text.Plural(run.Sessions, "session") + " read"}
	if len(packs) > 0 {
		count := strconv.Itoa(len(packs)) + " of " + text.Plural(len(run.Packs), "pack") + " matched"
		if !matched {
			count = text.Plural(len(packs), "pack") + " ran, none matched"
		}
		lines = append(lines, count)
		for _, p := range packs {
			// Wrapped here, inside the card's width, so a long line keeps its
			// indent and its continuation hangs under it.
			for i, l := range strings.Split(ansi.Wrap(PackLine(p), v.width-12, ""), "\n") {
				indent := "    "
				if i == 0 {
					indent = "  "
				}
				lines = append(lines, indent+l)
			}
		}
	}
	v.Card("Recommendations", lines...)
	v.localPacks(run.Packs)
	// Keyed on what renders, not on the records: a record from a pack no
	// longer loaded draws nothing, so it must not hide this line.
	carried := Carried(run)
	if !matched {
		// Records can outlive the pack that made them, carried over from the
		// last run; say so rather than claim nothing matched.
		if carried > 0 {
			v.Paragraph(carriedLine(carried))
			v.Hint(ReportHint())
		} else {
			v.Paragraph("No pattern matched these sessions.")
		}
		return
	}
	for _, section := range sections(run) {
		if section.name != "" {
			v.section(Text(section.name))
		}
		for _, f := range section.records {
			t.record(v, f)
		}
	}
	v.b.WriteByte('\n')
	// Some records drew and some did not, so the count on any other surface
	// does not match what is above this line.
	if carried > 0 {
		v.Paragraph(carriedLine(carried))
	}
	v.Hint(ReportHint())
}

// record draws one pattern's result. A met record is its name and badge; an
// opportunity adds its summary, report line, next step and where to see the
// sessions behind it. Advice, cases and the fix prompt are on that screen.
func (t TerminalRenderer) record(v *View, f store.Recommendation) {
	v.b.WriteByte('\n')
	v.line("  " + numbered(v, f) + badgeOf(f))
	if f.Status != store.Opportunity {
		return
	}
	if f.PreviewNote != "" {
		v.Paragraph(v.paint(Text(f.PreviewNote), ui.Muted))
	}
	for _, slot := range []store.Slot{store.SlotSummary, store.SlotReport} {
		if body := Text(f.Text[slot]); body != "" {
			v.Paragraph(body)
		}
	}
	if body := Text(f.Text[store.SlotNextStep]); body != "" {
		v.Hint(body)
	}
	if f.Number > 0 {
		v.Paragraph(v.paint(EvidenceHint(f.Number), ui.Muted))
	}
}

// numbered is a record's name, after its number where it has one. A run
// saved before numbers were kept shows none.
func numbered(v *View, f store.Recommendation) string {
	name := v.paint(Text(f.Name), ui.BoldBrand)
	if f.Number == 0 {
		return name
	}
	return v.paint("["+strconv.Itoa(f.Number)+"]", ui.Muted) + " " + name
}

// EvidenceHint says how to open the sessions behind a recommendation.
func EvidenceHint(n int) string {
	return "See the sessions: " + config.CommandName + " recs show " + strconv.Itoa(n)
}

// Occurrences is a saved record's cases, once each. Two checks can match the
// same call, which is one case to show, not two. A listed item has none.
func Occurrences(f store.Recommendation) []store.Occurrence {
	out := []store.Occurrence{}
	seen := map[string]bool{}
	for _, c := range f.Checks {
		for _, o := range c.Occurrences {
			key := o.SessionID + "\x00" + o.EvidenceID + "\x00" + strconv.Itoa(o.Index) + "\x00" + o.At.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, o)
		}
	}
	return out
}

// badgeOf says what is not the ordinary case: a preview pattern, or one the
// person already meets.
func badgeOf(f store.Recommendation) string {
	switch {
	case f.Preview:
		return "  [preview]"
	case f.Status == store.Met:
		return "  [met]"
	}
	return ""
}

// section is one heading and the records under it, as the pack groups them.
type section struct {
	name    string
	records []store.Recommendation
}

// sections group a run's records by the section each pack asked for, in the
// order store.Ordered gives them, which is the order they are numbered in.
func sections(run *store.Run) []section {
	ordered := store.Ordered(run)
	out := []section{}
	for _, p := range run.Packs {
		var found []store.Recommendation
		for _, f := range ordered {
			if f.PackID == p.ID {
				found = append(found, f)
			}
		}
		if len(found) == 0 {
			continue
		}
		out = append(out, section{name: p.Section + TrustLabel(p), records: found})
	}
	return out
}

// Carried is how many of a run's open records come from a pack that is no
// longer loaded. Nothing draws under them, so a count that includes them
// describes a different run from the one on the screen. Met ones are left
// out, as recs leaves them out.
func Carried(run *store.Run) int {
	n := 0
	for _, f := range run.Opportunities() {
		if !slices.ContainsFunc(run.Packs, func(p store.Pack) bool { return p.ID == f.PackID }) {
			n++
		}
	}
	return n
}

func carriedLine(n int) string {
	return text.Plural(n, "recommendation") + " came from packs that did not load this run."
}

// PacksNamed is the packs a run names: those that produced a record, or every
// pack that ran when none did. matched says which of the two it is.
func PacksNamed(run *store.Run) (packs []store.Pack, matched bool) {
	for _, p := range run.Packs {
		if slices.ContainsFunc(run.Recommendations, func(f store.Recommendation) bool { return f.PackID == p.ID }) {
			packs = append(packs, p)
		}
	}
	if len(packs) > 0 {
		return packs, true
	}
	return run.Packs, false
}

// PackLine names one pack: its id, version, where it came from and, when its
// text came from a source that is neither built in nor allowed, that too.
func PackLine(p store.Pack) string {
	line := Text(p.ID) + " " + Text(p.Version)
	if k := kindLabel(p.Kind); k != "" {
		line += " " + k
	}
	return oneLine(line + TrustLabel(p))
}

// oneLine is s as a single printable line. Text keeps newlines and tabs, which
// a saved repo can carry; here they would forge a line inside the card and on
// doctor's status line.
func oneLine(s string) string { return strings.Join(strings.Fields(Text(s)), " ") }

// kindLabel is a pack's kind as prose. A run saved before kinds were
// recorded has none, and gets no label rather than a guess.
func kindLabel(kind string) string {
	if kind == "builtin" {
		return "built in"
	}
	return Text(kind)
}

// TrustLabel marks a section whose prompt text came from a source that is
// neither built in nor allowed, and says where it came from.
func TrustLabel(p store.Pack) string {
	if !p.Unverified() {
		return ""
	}
	if p.Repo == "" {
		return " · unverified"
	}
	return " · unverified, from " + p.Repo
}

// ReportHint says what to do once a run has drawn.
func ReportHint() string {
	return "Run " + config.CommandName + " recs to act on these, or " + config.CommandName + " recs --json for the list."
}

// localPacks names the directory of each working pack the run read, so a run
// from a copy mid-edit is not mistaken for one from the installed packs.
func (v *View) localPacks(packs []store.Pack) {
	for _, p := range packs {
		if p.Kind == "local" && p.Source != "" {
			v.Paragraph(v.paint(ui.GlyphWarn+" Local pack: "+Text(p.ID)+" ("+Text(fsutil.Tilde(p.Source))+")", ui.Caution))
		}
	}
}
