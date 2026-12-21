package render

import (
	"slices"
	"strings"

	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
)

// shownSessions is how many sessions show cites, one case each.
const shownSessions = 5

// endedLines say how a call ended.
var endedLines = map[string]string{
	"ran":       "It ran.",
	"failed":    "It failed.",
	"refused":   "You declined it.",
	"no_result": "No result was recorded.",
}

// sessions writes the newest case from each of the newest sessions behind an
// item, then how many more there are. Cases saved before they were kept give
// nothing to show, and "more" would follow nothing.
func (v *View) sessions(i propose.Rec, cases []store.Occurrence) {
	shown := newestPerSession(cases, shownSessions)
	if len(shown) == 0 {
		return
	}
	v.b.WriteString("\n")
	v.hang("    ", v.paint("sessions", ui.Muted))
	for _, o := range shown {
		v.occurrence(o)
	}
	if total, ok := i.Sessions(); ok && total > len(shown) {
		v.b.WriteString("\n")
		v.hang("    ", v.paint("and "+text.Plural(total-len(shown), "more session"), ui.Muted))
	}
}

// advice writes what to do at the moment the behavior happens, or nothing
// when the pack left it empty.
func (v *View) advice(body string) {
	body = Text(body)
	if body == "" {
		return
	}
	v.b.WriteString("\n")
	v.hang("    ", v.paint("for that moment", ui.Muted))
	for n, part := range strings.Split(body, "\n\n") {
		if n > 0 {
			v.b.WriteString("\n")
		}
		v.hang("    ", strings.Join(strings.Fields(part), " "))
	}
}

// newestPerSession keeps the newest case from each session, newest first,
// up to n sessions.
func newestPerSession(found []store.Occurrence, n int) []store.Occurrence {
	slices.SortStableFunc(found, func(a, b store.Occurrence) int { return b.At.Compare(a.At) })
	out := []store.Occurrence{}
	seen := map[string]bool{}
	for _, o := range found {
		if seen[o.SessionID] || len(out) == n {
			continue
		}
		seen[o.SessionID] = true
		out = append(out, o)
	}
	return out
}

// occurrence draws one case with whichever fields it has: a model item's
// turn has only what was asked, a job run only what ran.
func (v *View) occurrence(o store.Occurrence) {
	v.b.WriteByte('\n')
	head := text.Time(o.At)
	if o.SessionID != "" {
		head = strings.TrimPrefix(head+" · session "+Short(Text(o.SessionID), 40), " · ")
	}
	v.line("    " + v.paint(ui.GlyphSeparator+" "+head, ui.Muted))
	switch {
	case o.Asked != "":
		v.hang("      "+v.paint("Asked   ", ui.Muted), "“"+Text(o.Asked)+"”")
	case o.Ended != "":
		// Empty also when the quote failed its check, so this says only that
		// none is shown.
		v.hang("      "+v.paint("Asked   ", ui.Muted), "No prompt quoted.")
	}
	// A session or project case is not a call the session ran.
	if label := "Ran     "; o.Detail != "" {
		if o.Unit != "" {
			label = "Found   "
		}
		v.hang("      "+v.paint(label, ui.Muted), Text(o.Detail))
	}
	if line := endedLines[o.Ended]; line != "" {
		v.hang("      "+v.paint("Ended   ", ui.Muted), line)
	}
}
