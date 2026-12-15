package propose

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/store"
)

// casesBlock names the check a model item's cases are filed under, the
// pattern's detection.model block.
const casesBlock = "propose"

// cases are the occurrences an item cites, newest first and capped as a code
// finding's are: a turn quotes its prompt, a job run or command session names
// what ran.
func cases(c cited, d *history.Digest) []store.Check {
	var out []store.Occurrence
	cleared := 0
	for _, t := range c.turns {
		o := store.Occurrence{SessionID: t.Session.SessionID, At: t.Parsed.At, EvidenceID: t.Parsed.Prompt.ID}
		if o.Asked = checks.Asked(t.Parsed.Prompt.Text); o.Asked != "" && !quotes(d, t, o.Asked) {
			o.Asked = ""
			cleared++
		}
		out = append(out, o)
	}
	for _, j := range c.jobs {
		for _, r := range j.Runs {
			out = append(out, store.Occurrence{SessionID: r.SessionID, At: r.At, Detail: jobDetail(j)})
		}
	}
	for _, g := range c.commands {
		for _, o := range g.Occurrences(d.Since) {
			out = append(out, store.Occurrence{SessionID: o.SessionID, At: o.At, Detail: "/" + g.Command})
		}
	}
	if cleared > 0 {
		slog.Warn("quoted prompts dropped", "account", d.Account.Key, "count", cleared)
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortStableFunc(out, func(a, b store.Occurrence) int { return b.At.Compare(a.At) })
	return []store.Check{{Block: casesBlock, Occurrences: out[:min(len(out), store.KeptOccurrences)]}}
}

// quotes reports whether asked quotes the turn's prompt word for word: a
// record the person sent, inside the digest's window.
func quotes(d *history.Digest, t *history.Turn, asked string) bool {
	p := t.Parsed.Prompt
	if !p.Prompt || p.Timestamp.Before(d.Since) || !d.Until.IsZero() && p.Timestamp.After(d.Until) {
		return false
	}
	return checks.Asked(p.Text) == asked
}

// jobDetail names what a job ran: the command it opened with, or that it ran
// unattended in its project. Its request is the person's text, and stays out.
func jobDetail(j *history.Job) string {
	if first, _, _ := strings.Cut(j.Request, " "); strings.HasPrefix(first, "/") {
		return first
	}
	return "unattended run in " + j.Project
}
