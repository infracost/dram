// Package store is the result store: what a run found, as written to disk
// and emitted by --json. It is the contract every renderer reads.
package store

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/shopspring/decimal"
)

// Run is one run of the installed packs over a window of history.
type Run struct {
	SchemaVersion int       `json:"schema_version"`
	ID            string    `json:"id"`
	StartedAt     time.Time `json:"started_at"`
	FinishedAt    time.Time `json:"finished_at"`
	Window        Window    `json:"window"`
	// Sessions is how many sessions the run read.
	Sessions int `json:"sessions"`
	// SessionFacts are by session id, with paths shortened and redacted.
	// Resumed files share one entry, so there can be fewer than Sessions.
	SessionFacts map[string]collected.SessionFacts `json:"session_facts,omitempty"`
	// SetupReadAt is when this run read the current setup. HeldBy comes from
	// the setup history, not from this read.
	SetupReadAt time.Time `json:"setup_read_at,omitzero"`
	// Packs are the packs that produced this run, stamped with the version
	// each was at, so a later pack release cannot change what this run said.
	Packs           []Pack           `json:"packs"`
	Recommendations []Recommendation `json:"recommendations"`
	// Usage is what this run's model calls used, every refresh's added
	// together. A run saved before it was recorded has none.
	Usage *collected.RunUsage `json:"usage,omitempty"`
}

// Window is the history a run read.
type Window struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Pack is one pack a run used.
type Pack struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version"`
	Section string `json:"section,omitempty"`
	Accent  string `json:"accent,omitempty"`
	// Trust and Repo say whether this pack is one we ship, and where its
	// files came from when it is not.
	Trust string `json:"trust,omitempty"`
	Repo  string `json:"repo,omitempty"`
	// Kind is how the pack's files reached this machine: builtin, installed,
	// pinned or local. Empty on runs saved before it was recorded.
	Kind string `json:"kind,omitempty"`
	// Source is the directory a local pack was read from.
	Source string `json:"source,omitempty"`
}

// Unverified reports whether a pack's prompt text came from a source that
// is neither built in nor allowed.
func (p Pack) Unverified() bool { return p.Trust == "unverified" }

// PackNote names the pack behind an item whose prompt text came from a source
// that is neither built in nor allowed, or from a working copy mid-edit.
func (f Recommendation) PackNote() string {
	if f.PackKind == "local" && f.PackRepo == "" {
		return "From " + f.PackID + ", a local pack read from a working directory"
	}
	if f.PackTrust != "unverified" {
		return ""
	}
	line := "Proposed by " + f.PackID + ", an unverified pack"
	if f.PackRepo != "" {
		line += " from " + f.PackRepo
	}
	return line
}

// Status is what a recommendation says about the pattern it came from.
type Status string

const (
	// Met is a case where the person already did the thing.
	Met Status = "met"
	// Opportunity is a case where they did not, and could.
	Opportunity Status = "opportunity"
)

// Slot is a purpose a pack writes copy for, never a host surface. A renderer
// draws the slots it can and drops the rest.
type Slot string

// The slot vocabulary. It is closed: a pack cannot add one.
const (
	SlotSummary   Slot = "summary"
	SlotReport    Slot = "report"
	SlotNextStep  Slot = "next_step"
	SlotAdvice    Slot = "advice"
	SlotInterrupt Slot = "interrupt"
	SlotFixPrompt Slot = "fix_prompt"
)

// Slots is every slot, in the order a renderer that can draw all of them
// would.
var Slots = []Slot{SlotSummary, SlotReport, SlotNextStep, SlotAdvice, SlotInterrupt, SlotFixPrompt}

// Recommendation is one pattern's result for one run, from either detection
// block. Text is already resolved against the pack that produced it, so
// nothing here needs the pack to read.
type Recommendation struct {
	PackID         string `json:"pack_id"`
	PackVersion    string `json:"pack_version"`
	PatternID      string `json:"pattern_id"`
	PatternVersion int    `json:"pattern_version"`
	// PackTrust, PackRepo and PackKind carry the producing pack's standing, so
	// an item shows it without the reader having to look the pack up.
	PackTrust string `json:"pack_trust,omitempty"`
	PackRepo  string `json:"pack_repo,omitempty"`
	PackKind  string `json:"pack_kind,omitempty"`
	// ItemID names one of several records a pattern produced. A code
	// pattern makes one record and leaves it empty; a model item uses the
	// id it was proposed under.
	ItemID string `json:"item_id,omitempty"`
	// Number is how a report and the evidence command name an opportunity,
	// from 1 within this run. Met records and runs saved before it have none.
	Number int `json:"number,omitempty"`
	// Name is the record as it is shown: the pattern's name for a code
	// pattern, the item's title for a model item.
	Name        string `json:"name"`
	Preview     bool   `json:"preview,omitempty"`
	PreviewNote string `json:"preview_note,omitempty"`
	Status      Status `json:"status"`
	// Kind is what sort of change this is, in the producing pack's own
	// vocabulary, and Effect what its savings figures mean.
	Kind   string `json:"kind,omitempty"`
	Effect string `json:"effect,omitempty"`
	// AccountKey is the agent account the record was made for, where the
	// pattern works per account. Existing names the skill, command or
	// instruction file a fix edits.
	AccountKey string `json:"account_key,omitempty"`
	Existing   string `json:"existing,omitempty"`
	// Checks are the detection.code entries that produced this record, in
	// the order the pattern lists them. A model item files the cases it
	// cites under one check whose block is propose.
	Checks []Check `json:"checks"`
	// HeldBy are the continuous.mechanisms, by id, that passed in the setup
	// observed before each session the pattern applied to, whatever Status
	// says about past calls.
	HeldBy []string `json:"held_by,omitempty"`
	// Figures are the counts the text was filled from, kept so a renderer
	// can show them its own way.
	Figures map[string]string `json:"figures,omitempty"`
	// Text is the resolved copy, by slot. A slot the pack left empty is
	// absent. A fix prompt is SlotFixPrompt, whichever block produced it.
	Text map[Slot]string `json:"text,omitempty"`
	// Savings and Evidence are what acting on this is worth and what was
	// counted to say so. Both are absent where the pattern works out
	// neither.
	Savings  *Savings  `json:"savings,omitempty"`
	Evidence *Evidence `json:"evidence,omitempty"`
	// Signal is the structural test for the problem, and Rate how often it
	// matched when the record was last verified; a fix is confirmed when
	// the rate falls.
	Signal *Signal `json:"signal,omitempty"`
	Rate   *Rate   `json:"rate,omitempty"`
	// OriginRunID names the run that produced this record, where that is not
	// the run holding it: a model call does not run every time, so a run
	// carries forward what the last call proposed.
	OriginRunID string `json:"origin_run_id,omitempty"`
}

// Savings are estimates for a 30-day month. A figure is absent without a
// defensible basis, or when it is too small to be worth showing.
type Savings struct {
	MinutesPerMonth *int             `json:"minutes_per_month,omitempty"`
	USDPerMonth     *decimal.Decimal `json:"usd_per_month,omitempty"`
	Basis           string           `json:"basis,omitempty"`
}

// Evidence is what the citations show: how many prompts, job runs and
// command sessions they cite, the sessions those span, and their spend. How
// often the signal matched is the Rate.
type Evidence struct {
	Count    int              `json:"count"`
	Sessions int              `json:"sessions"`
	SpendUSD *decimal.Decimal `json:"spend_usd,omitempty"`
}

// Signal is a structural test for a recommendation's problem, counted from
// a history without reading what anyone wrote.
type Signal struct {
	Type    string `json:"type"`
	Value   string `json:"value,omitempty"`
	Project string `json:"project,omitempty"`
}

// Rate is how often a signal matched: occurrences over the sessions in the
// window it could have matched in.
type Rate struct {
	Occurrences int       `json:"occurrences"`
	Sessions    int       `json:"sessions"`
	Since       time.Time `json:"since"`
}

// Check is one detection.code entry and what it matched.
type Check struct {
	ID    string `json:"id,omitempty"`
	Block string `json:"block"`
	// Applicable is the cases the check was counted against, Met those
	// where the pattern held.
	Applicable  int          `json:"applicable"`
	Met         int          `json:"met"`
	Occurrences []Occurrence `json:"occurrences,omitempty"`
}

// Occurrence is one case a check matched, cited back to the history.
type Occurrence struct {
	SessionID  string    `json:"session_id,omitempty"`
	At         time.Time `json:"at,omitzero"`
	EvidenceID string    `json:"evidence_id,omitempty"`
	// Detail is the command or tool call the check matched, shortened.
	Detail string `json:"detail,omitempty"`
	// Index is the call's place in its turn. One record can hold several
	// calls, so the record alone does not identify a case.
	Index int `json:"index,omitempty"`
	// Asked is the person's prompt behind the case, redacted and clipped.
	// Empty where no prompt came before the call or the quote failed its check.
	Asked string `json:"asked,omitempty"`
	// Ended is how the call's result ended: ran, failed, refused or no_result.
	Ended string `json:"ended,omitempty"`
	// Unit is session or project for a case that is not a call. A session
	// case's EvidenceID is the session id, a project case's its directory.
	Unit string `json:"unit,omitempty"`
}

// FigureSessions is the figure counting the sessions a code finding's cases
// came from, all of them and not only those kept.
const FigureSessions = "sessions"

// Sessions is how many sessions a record's cases came from: the figure for
// a code finding, the evidence for a model item. It reports false for a
// record saved before either was kept.
func (f Recommendation) Sessions() (int, bool) {
	if s, ok := f.Figures[FigureSessions]; ok {
		n, err := strconv.Atoi(s)
		return n, err == nil
	}
	if f.Evidence != nil {
		return f.Evidence.Sessions, true
	}
	return 0, false
}

// KeptOccurrences is how many cases one check cites, newest first. The
// figures count them all, so a long history cannot write an unbounded run.
const KeptOccurrences = 20

// SchemaVersion is written on every saved run. Raise it when a saved run can
// no longer be read as the current shape.
const SchemaVersion = 2

// CheckSchema refuses a saved run written under another schema version.
func CheckSchema(what string, v int, rebuild string) error {
	switch {
	case v == SchemaVersion:
		return nil
	case v > SchemaVersion:
		return fmt.Errorf("%s was made by a newer version of dram; update dram, or %s", what, rebuild)
	}
	return fmt.Errorf("%s was made by an older version of dram; %s", what, rebuild)
}

// Opportunities are the recommendations a person could act on.
func (r *Run) Opportunities() []Recommendation {
	out := []Recommendation{}
	for _, f := range r.Recommendations {
		if f.Status == Opportunity {
			out = append(out, f)
		}
	}
	return out
}

// Ordered is a run's records in the order a report shows them: by pack in
// run order, opportunities first. A record from a pack the run did not load
// goes last.
func Ordered(r *Run) []Recommendation {
	out := slices.Clone(r.Recommendations)
	slices.SortStableFunc(out, func(a, b Recommendation) int {
		return cmp.Or(cmp.Compare(packAt(r, a), packAt(r, b)), compareBool(a.Status != Opportunity, b.Status != Opportunity))
	})
	return out
}

// Number puts a run's records in Ordered order and numbers the
// opportunities from 1. A record from a pack the run did not load gets no
// number, so the numbers shown have no gaps. Numbering a numbered run changes
// nothing.
func Number(r *Run) {
	r.Recommendations = Ordered(r)
	n := 0
	for i := range r.Recommendations {
		f := &r.Recommendations[i]
		f.Number = 0
		if f.Status == Opportunity && packAt(r, *f) < len(r.Packs) {
			n++
			f.Number = n
		}
	}
}

// packAt is where a record's pack comes in the run, or past the end when the
// run did not load it.
func packAt(r *Run, f Recommendation) int {
	if i := slices.IndexFunc(r.Packs, func(p Pack) bool { return p.ID == f.PackID }); i >= 0 {
		return i
	}
	return len(r.Packs)
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// WrapFix wraps a fix prompt where it is first made, so every renderer gets
// the same guarded text. existing is the file the fix edits, when known.
func WrapFix(body, existing string) string {
	if body == "" {
		return ""
	}
	read := "Read any file before you change it, and keep everything else it says."
	if existing != "" {
		read = "This edits " + existing + ". Read it first and keep everything else it says."
	}
	return body + "\n\n" + read + "\n\nShow me the exact change before you save it."
}

// WithoutCases is f with its checks' counts and no occurrences: the form that
// leaves a saved run, since a case quotes the person's own text.
func (f Recommendation) WithoutCases() Recommendation {
	checks := make([]Check, 0, len(f.Checks))
	for _, c := range f.Checks {
		c.Occurrences = nil
		checks = append(checks, c)
	}
	f.Checks = checks
	return f
}

// Count is how many cases a recommendation covers across its checks.
func (f Recommendation) Count() int {
	n := 0
	for _, c := range f.Checks {
		n += len(c.Occurrences)
	}
	return n
}

// Ref is how a person names one recommendation on the command line: the
// item's own id where a model proposed it, else the pattern that made it,
// since a code pattern makes one record and leaves the item id empty.
func (f Recommendation) Ref() string {
	if f.ItemID != "" {
		return f.ItemID
	}
	return f.PatternID
}
