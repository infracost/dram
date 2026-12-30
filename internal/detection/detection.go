// Package detection walks a pack set, dispatches each pattern's
// detection.code entries to library blocks, and resolves words. It is the one
// path a run and the eval runner both take, so a passing case means the same
// thing as a real session.
package detection

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/setuplog"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/tasks"
	"github.com/infracost/dram/internal/text"
)

// Model runs detection.model blocks. detection never decides whether to
// call one: a run with no Model skips every model block.
type Model interface {
	// ProposeAll runs the included patterns' blocks in one call per account,
	// and returns what each proposed by pattern id: the built-in patterns
	// together, or up to maxAddedPerCall of one added pack's patterns.
	ProposeAll(ctx context.Context, in []Included) (map[string][]store.Recommendation, error)
	// Usage is what the calls made so far used.
	Usage() collected.RunUsage
}

// maxAddedPerCall caps an added pack's patterns in one call. Each pattern
// adds to the answer the call is budgeted for, and the call's timeout does
// not grow with it, so a large pack is read in a few calls.
const maxAddedPerCall = 8

// Included is one pattern a shared model call judges.
type Included struct {
	Pack    *pack.Pack
	Pattern *pack.Pattern
}

// ModelPatterns groups the set's enabled model patterns by call: the
// built-in ones share the first, and each added pack's share calls of their
// own, at most maxAddedPerCall patterns each. An added pack's prompt text
// could steer what another pack's patterns propose in a shared call, so it
// stays out until every slice is checked.
func ModelPatterns(set *pack.Set) [][]Included {
	if set == nil {
		return nil
	}
	var shared []Included
	var own [][]Included
	for _, p := range set.Packs() {
		var mine []Included
		for _, pat := range p.Patterns {
			if pat.ModelBlock() == nil || !pat.Enabled() {
				continue
			}
			if p.Trust == pack.TrustBuiltin {
				shared = append(shared, Included{Pack: p, Pattern: pat})
			} else {
				mine = append(mine, Included{Pack: p, Pattern: pat})
			}
		}
		// A call reads the widest window at the highest effort any of its
		// patterns asks for, so only patterns that ask alike share one.
		alike, kinds := map[string][]Included{}, []string{}
		for _, in := range mine {
			m := in.Pattern.ModelBlock()
			kind := fmt.Sprint(m["window_days"], "\x00", m["effort"])
			if _, ok := alike[kind]; !ok {
				kinds = append(kinds, kind)
			}
			alike[kind] = append(alike[kind], in)
		}
		for _, kind := range kinds {
			own = slices.AppendSeq(own, slices.Chunk(alike[kind], maxAddedPerCall))
		}
	}
	if len(shared) == 0 {
		return own
	}
	return append([][]Included{shared}, own...)
}

// Checked runs every enabled pattern's code checks over r, judging mechanisms
// against past, the setup history. A model block is proposed separately,
// through Proposed.
func Checked(set *pack.Set, r *collected.Report, past *setuplog.History, started time.Time) *store.Run {
	return checked(set, r, past, started, store.KeptOccurrences)
}

// CheckedAll is Checked keeping every case each check found, for a caller
// that compares runs and never saves one, such as pack replay.
func CheckedAll(set *pack.Set, r *collected.Report, past *setuplog.History, started time.Time) *store.Run {
	return checked(set, r, past, started, 0)
}

// checked keeps up to keep cases per check, or all of them when keep is 0.
func checked(set *pack.Set, r *collected.Report, past *setuplog.History, started time.Time, keep int) *store.Run {
	out := &store.Run{
		SchemaVersion:   store.SchemaVersion,
		ID:              store.NewID(started),
		StartedAt:       started.UTC(),
		Recommendations: []store.Recommendation{},
		Packs:           []store.Pack{},
	}
	defer func() { out.FinishedAt = time.Now().UTC() }()
	if r != nil && r.Activity != nil {
		out.Window = store.Window{Start: r.Activity.Window.Start, End: r.Activity.Window.End}
		out.Sessions = len(r.Activity.Sessions)
		out.SessionFacts = sessionFacts(r.Activity.Sessions)
	}
	if set == nil {
		return out
	}
	in := checks.NewInput(r)
	q := quotes{window: out.Window}
	var m mechanisms
	if r != nil {
		q.byID = tasks.EvidenceByID(r)
		m = mechanismsOf(r, past)
	}
	if m.setup != nil {
		out.SetupReadAt = m.setup.ReadAt
	}
	for _, p := range set.Packs() {
		stamp := store.Pack{
			ID: p.Manifest.ID, Name: p.Manifest.Name, Version: p.Manifest.Version,
			Section: p.Manifest.Section, Accent: p.Manifest.Accent,
			Trust: string(p.Trust), Repo: p.Origin.Repo, Kind: string(p.Origin.Kind),
		}
		if p.Origin.Working() {
			stamp.Source = p.Source
		}
		out.Packs = append(out.Packs, stamp)
		for _, pat := range p.Patterns {
			f, err := finding(p, pat, in, q, m, keep)
			// One pattern with a parameter this build cannot read is left out;
			// an installed pack must not cost the person every other finding.
			if err != nil {
				slog.Warn("pattern skipped", "pack", p.Manifest.ID, "pattern", pat.Name, "err", err)
				continue
			}
			if f != nil {
				out.Recommendations = append(out.Recommendations, *f)
			}
		}
	}
	return out
}

// Proposed runs every enabled pattern's detection.model block through m and
// returns what it proposed, stamped with the pattern that produced it. A
// pattern whose call failed is left out and named in the error.
func Proposed(ctx context.Context, set *pack.Set, m Model) ([]store.Recommendation, error) {
	out := []store.Recommendation{}
	if set == nil || m == nil {
		return out, nil
	}
	var errs []error
	// The built-in patterns' call reserves first, so an added pack cannot
	// take the budget a core call needed out from under it within a run.
	for _, call := range ModelPatterns(set) {
		got, err := m.ProposeAll(ctx, call)
		if err != nil {
			ids := make([]string, 0, len(call))
			for _, in := range call {
				ids = append(ids, in.Pattern.Manifest.ID)
			}
			errs = append(errs, fmt.Errorf("%s: %w", strings.Join(ids, ", "), err))
			continue
		}
		for _, in := range call {
			out = append(out, stamped(in.Pack, in.Pattern, got[in.Pattern.Manifest.ID])...)
		}
	}
	return out, errors.Join(errs...)
}

// stamped marks what a pattern's model block returned with the pattern that
// produced it.
func stamped(p *pack.Pack, pat *pack.Pattern, items []store.Recommendation) []store.Recommendation {
	words := pat.Copy()
	for i := range items {
		items[i].PackID, items[i].PackVersion = p.Manifest.ID, p.Manifest.Version
		items[i].PackTrust, items[i].PackRepo, items[i].PackKind = string(p.Trust), p.Origin.Repo, string(p.Origin.Kind)
		items[i].PatternID, items[i].PatternVersion = pat.Manifest.ID, pat.Manifest.Version
		items[i].Preview = pat.Preview()
		if items[i].Preview {
			items[i].PreviewNote = oneLine(words.PreviewNote)
		}
		if items[i].Status == "" {
			items[i].Status = store.Opportunity
		}
	}
	return items
}

// finding runs one pattern's checks, or returns nothing when the pattern is
// off, runs no implemented check, or was counted against nothing.
func finding(p *pack.Pack, pat *pack.Pattern, in *checks.Input, q quotes, m mechanisms, keep int) (*store.Recommendation, error) {
	if !pat.Enabled() {
		return nil, nil
	}
	// A check this build cannot run could have fired on what the others
	// passed, so the pattern says nothing rather than half of it.
	for _, entry := range pat.CodeChecks() {
		if block, _ := entry["block"].(string); !checks.Implemented(block) {
			slog.Debug("pattern skipped", "pack", p.Manifest.ID, "pattern", pat.Name, "needs", block)
			return nil, nil
		}
	}
	gate, ok, err := gateOf(pat, in)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	var ran []store.Check
	var counted, fired, support []checks.Occurrence
	cleared := 0
	for i, entry := range pat.CodeChecks() {
		block, _ := entry["block"].(string)
		res, _, err := checks.Run(block, entry, in, gate)
		if err != nil {
			return nil, fmt.Errorf("detection.code[%d]: %w", i, err)
		}
		cleared += q.check(res.Occurrences)
		id, _ := entry["id"].(string)
		ran = append(ran, store.Check{
			ID: id, Block: block, Applicable: res.Applicable(), Met: res.Met(),
			Occurrences: occurrences(res.Occurrences, keep),
		})
		if block == "ci_runs" {
			support = append(support, res.Counted...)
		} else {
			counted = append(counted, res.Counted...)
		}
		fired = append(fired, res.Occurrences...)
	}
	// ci_runs never fires, so it adds a case only for a session no other check
	// counted. Otherwise a scanner in CI would dilute a miss with a met case.
	checked := map[string]bool{}
	for _, o := range counted {
		checked[o.SessionID] = true
	}
	for _, o := range support {
		if !checked[o.SessionID] {
			counted = append(counted, o)
		}
	}
	if cleared > 0 {
		slog.Warn("quoted prompts dropped", "pack", p.Manifest.ID, "pattern", pat.Name, "count", cleared)
	}
	if len(ran) == 0 {
		return nil, nil
	}
	// Two checks can count the same call, so a pattern's figures are the
	// union of its checks, not their sum.
	applicable, count := distinct(counted), distinct(fired)
	met := applicable - count
	if applicable == 0 {
		return nil, nil
	}
	held := m.heldBy(pat, counted)
	words := pat.Copy()
	f := &store.Recommendation{
		PackID: p.Manifest.ID, PackVersion: p.Manifest.Version,
		PackTrust: string(p.Trust), PackRepo: p.Origin.Repo, PackKind: string(p.Origin.Kind),
		PatternID: pat.Manifest.ID, PatternVersion: pat.Manifest.Version,
		Name: patternName(pat, words), Preview: pat.Preview(), Checks: ran, HeldBy: held,
		Status: store.Met,
	}
	if count > 0 {
		f.Status = store.Opportunity
	}
	if f.Preview {
		f.PreviewNote = oneLine(words.PreviewNote)
	}
	f.Figures = figures(applicable, met, count, ran)
	f.Figures[store.FigureSessions] = strconv.Itoa(sessionsOf(fired))
	f.Text = resolved(words, f.Status, f.Figures)
	return f, nil
}

// quotes is what a case's quoted prompt is checked against: the history's
// records and the run's window.
type quotes struct {
	byID   map[string]*collected.Evidence
	window store.Window
}

// check clears each Asked that does not quote a prompt in the window word for
// word, and says how many it cleared. The case stays, so the figures and the
// cited cases agree.
func (q quotes) check(found []checks.Occurrence) int {
	n := 0
	for i := range found {
		o := &found[i]
		if o.Asked == "" || q.quotes(o.AskedID, o.Asked) {
			continue
		}
		o.Asked = ""
		n++
	}
	return n
}

func (q quotes) quotes(id, asked string) bool {
	e := q.byID[id]
	if e == nil || !e.Prompt || e.Timestamp.Before(q.window.Start) || !q.window.End.IsZero() && e.Timestamp.After(q.window.End) {
		return false
	}
	return checks.Asked(e.Text) == asked
}

// gateOf is the applies_to gate a pattern is counted against. It reports
// false when the pattern names a gate this build does not run.
func gateOf(pat *pack.Pattern, in *checks.Input) (checks.Gate, bool, error) {
	one := pat.AppliesTo()
	if one == nil {
		return nil, true, nil
	}
	block, _ := one["block"].(string)
	gate, ok, err := checks.GateOf(block, one, in)
	if err != nil {
		return nil, false, fmt.Errorf("applies_to: %w", err)
	}
	return gate, ok, nil
}

func occurrences(found []checks.Occurrence, keep int) []store.Occurrence {
	if len(found) == 0 {
		return nil
	}
	// Newest first, so the cases kept are the ones a person remembers.
	found = slices.Clone(found)
	slices.SortStableFunc(found, func(a, b checks.Occurrence) int { return b.At.Compare(a.At) })
	if keep > 0 {
		found = found[:min(len(found), keep)]
	}
	out := make([]store.Occurrence, 0, len(found))
	for _, o := range found {
		out = append(out, store.Occurrence{
			SessionID: o.SessionID, At: o.At, EvidenceID: o.EvidenceID, Detail: o.Detail, Index: o.Index,
			Asked: o.Asked, Ended: o.Ended, Unit: o.Unit,
		})
	}
	return out
}

// distinct counts cases once, however many checks counted them. A record can
// hold several calls, so the case is the call, not the record. A session or
// project case is keyed by its unit too, so it never meets a call's key.
func distinct(found []checks.Occurrence) int {
	seen := map[string]bool{}
	for _, o := range found {
		seen[o.Unit+"\x00"+o.EvidenceID+"\x00"+strconv.Itoa(o.Index)] = true
	}
	return len(seen)
}

// sessionsOf counts the sessions the cases came from.
func sessionsOf(found []checks.Occurrence) int {
	seen := map[string]bool{}
	for _, o := range found {
		seen[o.SessionID] = true
	}
	return len(seen)
}

// figures are the counts a pattern's copy is filled from.
func figures(applicable, met, count int, ran []store.Check) map[string]string {
	out := map[string]string{
		"applicable": strconv.Itoa(applicable),
		"cases":      strconv.Itoa(met),
		"count":      strconv.Itoa(count),
	}
	for _, c := range ran {
		if len(c.Occurrences) > 0 {
			out["session"] = sessionFigure(c.Occurrences[0])
			break
		}
	}
	return out
}

// sessionFigure names the session a case happened in, by day where the
// history recorded one.
func sessionFigure(o store.Occurrence) string {
	if o.At.IsZero() {
		return o.SessionID
	}
	return text.Date(o.At)
}

// resolved fills a pattern's words into the slot vocabulary, wrapping the fix
// prompt where it is made. A slot the pack left empty is absent.
func resolved(words pack.TextFile, status store.Status, figures map[string]string) map[store.Slot]string {
	report := words.Report["seen"]
	if status == store.Opportunity {
		report = words.Report["not_seen"]
	}
	out := map[store.Slot]string{}
	for slot, body := range map[store.Slot]string{
		store.SlotSummary:   words.Summary,
		store.SlotReport:    report,
		store.SlotNextStep:  words.NextStep,
		store.SlotAdvice:    words.Advice,
		store.SlotInterrupt: words.Interrupt,
		store.SlotFixPrompt: words.FixPrompt,
	} {
		if filled := fill(body, figures); filled != "" {
			out[slot] = filled
		}
	}
	// A code finding names no file it edits, so the wrapper says to read any.
	if fix := out[store.SlotFixPrompt]; fix != "" {
		out[store.SlotFixPrompt] = store.WrapFix(fix, "")
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// fill puts the figures into a pack's placeholders. A placeholder with no
// figure is left as the pack wrote it.
func fill(body string, figures map[string]string) string {
	body = oneLine(body)
	if body == "" {
		return ""
	}
	for name, value := range figures {
		body = strings.ReplaceAll(body, "{"+name+"}", value)
	}
	return body
}

// patternName is what to call a pattern: its own words, or its directory
// when it has none.
func patternName(pat *pack.Pattern, words pack.TextFile) string {
	if words.Name != "" {
		return oneLine(words.Name)
	}
	return pat.Name
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
