package eval

// This file is the evaluation runner: it reads a pack directory's cases,
// runs each one's fixture through the same detection path a run takes, and
// judges the result against what the case declared.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/detection"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/setuplog"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/tasks"
	"github.com/infracost/dram/packs"
)

// Report is how a pack directory's declared cases came out.
type Report struct {
	Results []Result `json:"results"`
}

// Verdict is what a report means for the merge bar, and the command's exit
// code.
type Verdict int

// Green is every declared case giving exactly its answer. Red is a wrong
// answer, or a pattern held to nothing because none of its cases could run.
// Unrun is a case the runner could not attempt, which says nothing either
// way about the rules.
const (
	Green Verdict = 0
	Red   Verdict = 1
	Unrun Verdict = 2
)

// Dir evaluates the pack in dir, loaded beside the built-in packs as validate
// loads it, so a pattern it reuses resolves. Only dir's own cases are judged.
// A pack that does not load is an error, not a failing case: nothing was judged.
func Dir(dir string) (*Report, error) {
	set, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{{ID: dir, Dir: dir, Kind: pack.KindLocal}}, pack.Policy{})
	if err != nil {
		return nil, err
	}
	if err := set.Refused(dir); err != nil {
		return nil, err
	}
	out := &Report{Results: []Result{}}
	for _, p := range set.Packs() {
		if p.Source != dir {
			continue
		}
		if err := out.judgePack(os.DirFS(dir), ".", set, p); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Run evaluates every pattern that declares cases in the packs rooted at
// roots within fsys, which is the same pair the pack loader takes: a root
// path by the source name shown in an error. Detection runs over all of them
// at once, as it does in a run, and each case reads the finding its own
// pattern produced.
func Run(fsys fs.FS, roots map[string]string) (*Report, error) {
	set, err := pack.LoadSet(fsys, roots)
	if err != nil {
		return nil, err
	}
	at, err := rootOf(fsys, roots)
	if err != nil {
		return nil, err
	}
	out := &Report{Results: []Result{}}
	for _, p := range set.Packs() {
		if err := out.judgePack(fsys, at[p.Manifest.ID], set, p); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// judgePack adds every case p's patterns declare under root in fsys.
func (r *Report) judgePack(fsys fs.FS, root string, set *pack.Set, p *pack.Pack) error {
	for _, pat := range p.Patterns {
		results, err := pattern(fsys, root, set, pat)
		if err != nil {
			return err
		}
		r.Results = append(r.Results, results...)
	}
	return nil
}

// rootOf is each pack's root within fsys, by pack id. The loader keeps the
// source label rather than the path it read, and a case file is found by the
// path, so the roots are read back here.
func rootOf(fsys fs.FS, roots map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for root, source := range roots {
		p, err := pack.Load(fsys, root, source)
		if err != nil {
			return nil, err
		}
		out[p.Manifest.ID] = root
	}
	return out, nil
}

// Failed are the cases that gave the wrong answer.
func (r *Report) Failed() []Result { return r.with(Fail) }

// Unjudged are the cases this build has no block for.
func (r *Report) Unjudged() []Result { return r.with(Unevaluable) }

// Errors are the cases that could not be run: no fixture, or one that does
// not read. Every one is reported, so a pack's gaps are named in a single
// run rather than one per attempt.
func (r *Report) Errors() []Result { return r.with(Errored) }

// Passed counts the cases that gave exactly their expected answer.
func (r *Report) Passed() int { return len(r.with(Pass)) }

// Patterns are the pattern ids that declared a case, in order.
func (r *Report) Patterns() []string {
	seen := map[string]bool{}
	var out []string
	for _, one := range r.Results {
		if !seen[one.Pattern] {
			seen[one.Pattern] = true
			out = append(out, one.Pattern)
		}
	}
	sort.Strings(out)
	return out
}

// Verdict is the report's bar. A case that could not be run outranks a
// wrong answer, because a run that did not finish has not judged anything.
func (r *Report) Verdict() Verdict {
	switch {
	case len(r.Errors()) > 0:
		return Unrun
	case len(r.Failed()) > 0, len(r.Unheld()) > 0:
		return Red
	}
	return Green
}

// Unheld are the patterns that declared cases and ran none of them, so a
// green bar would say nothing about them.
func (r *Report) Unheld() []string {
	var out []string
	for _, id := range r.Patterns() {
		if !r.Evaluable(id) {
			out = append(out, id)
		}
	}
	return out
}

// Evaluable reports whether pattern id had at least one case that ran. A
// pattern with none has not been held to anything.
func (r *Report) Evaluable(pattern string) bool {
	for _, one := range r.Results {
		if one.Pattern == pattern && (one.Outcome == Pass || one.Outcome == Fail) {
			return true
		}
	}
	return false
}

func (r *Report) with(o Outcome) []Result {
	out := []Result{}
	for _, one := range r.Results {
		if one.Outcome == o {
			out = append(out, one)
		}
	}
	return out
}

// pattern judges one pattern's cases. A pattern with no case file declares
// nothing and is left out.
func pattern(fsys fs.FS, root string, set *pack.Set, pat *pack.Pattern) ([]Result, error) {
	dir := path.Join(root, "patterns", pat.Name, "eval")
	cases, err := LoadCases(fsys, path.Join(dir, "cases.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	id := pat.Manifest.ID
	blocked := unevaluable(pat)
	out := make([]Result, 0, len(cases))
	for _, c := range cases {
		one := Result{Pattern: id, CaseID: c.ID, Expected: c.Expect.String(), Why: c.Why}
		if reason := blocked(c); reason != "" {
			one.Outcome, one.Reason = Unevaluable, reason
			out = append(out, one)
			continue
		}
		if c.Expect.Proposes != nil {
			out = append(out, model(fsys, path.Join(dir, c.Packet), c, one, propose.ConfigFrom(pat)))
			continue
		}
		run, err := judge(fsys, set, path.Join(dir, c.Packet))
		if err != nil {
			one.Outcome, one.Reason = Errored, err.Error()
			out = append(out, one)
			continue
		}
		f := findingOf(run, id)
		got := StageOf(f)
		if got == StageContinuous {
			one.HeldBy, one.SetupReadAt = f.HeldBy, run.SetupReadAt
		}
		one.Got = string(got)
		one.Outcome = Fail
		if got == c.Expect.Stage {
			one.Outcome = Pass
		}
		out = append(out, one)
	}
	return out, nil
}

// model judges one model-detected case against its recorded response, under
// the pattern's own evidence bar and vocabulary.
func model(fsys fs.FS, fixture string, c Case, one Result, cfg propose.Config) Result {
	got, err := judgeModel(fsys, fixture, cfg)
	if err != nil {
		one.Outcome, one.Reason = Errored, err.Error()
		return one
	}
	one.Got = shown(got)
	one.Outcome = Fail
	if sameProposal(c.Expect.Proposes, got) {
		one.Outcome = Pass
	}
	return one
}

// judge runs one fixture through detection. It supplies no Model, so
// replaying a case never reaches one.
func judge(fsys fs.FS, set *pack.Set, fixture string) (*store.Run, error) {
	r, err := LoadFixture(fsys, fixture)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no fixture at %s", fixture)
	}
	if err != nil {
		return nil, err
	}
	return detection.Checked(set, r, synthetic(set, r), time.Now()), nil
}

// synthetic is a fixture's setup as setup history: one observation per scope,
// dated at the fixture's first session start, so the case's sessions are
// judged as a run would judge them. A session without a start takes the
// earliest timestamp of the evidence its work records cite.
func synthetic(set *pack.Set, r *collected.Report) *setuplog.History {
	h := &setuplog.History{SchemaVersion: setuplog.SchemaVersion}
	if r.Activity == nil {
		return h
	}
	at := tasks.EvidenceByID(r)
	var first time.Time
	for i := range r.Activity.Sessions {
		s := &r.Activity.Sessions[i]
		if s.Started.IsZero() {
			s.Started = earliest(s.WorkRecords, at)
		}
		if !s.Started.IsZero() && (first.IsZero() || s.Started.Before(first)) {
			first = s.Started
		}
	}
	h.Observations = detection.Observe(set, r, first)
	return h
}

// earliest is the first timestamp among the work records' evidence.
func earliest(works []collected.WorkRecord, at map[string]*collected.Evidence) time.Time {
	var out time.Time
	for _, w := range works {
		for _, id := range w.EvidenceIDs {
			if e := at[id]; e != nil && !e.Timestamp.IsZero() && (out.IsZero() || e.Timestamp.Before(out)) {
				out = e.Timestamp
			}
		}
	}
	return out
}

func findingOf(run *store.Run, id string) *store.Recommendation {
	for i := range run.Recommendations {
		if run.Recommendations[i].PatternID == id {
			return &run.Recommendations[i]
		}
	}
	return nil
}

// unevaluable reports, per case, why that case cannot be judged by this
// build, or an empty string when it can. A block this build does not run
// makes detection narrow to nothing, which looks exactly like the pattern
// not applying, so a case over it is not judged rather than guessed at.
func unevaluable(pat *pack.Pattern) func(Case) string {
	var gate, code, mechanism []string
	// A reused pattern runs its base's gate and checks, so those count too.
	var refs []pack.BlockRef
	for p := pat; p != nil; p = p.Base {
		refs = append(refs, p.Blocks()...)
	}
	for _, ref := range refs {
		switch {
		case ref.Field == "applies_to":
			if !checks.GateImplemented(ref.Name) {
				gate = append(gate, ref.Name)
			}
		case strings.HasPrefix(ref.Field, "detection.code["):
			if !checks.Implemented(ref.Name) {
				code = append(code, ref.Name)
			}
		case strings.HasPrefix(ref.Field, "continuous.mechanisms["):
			if !checks.MechanismImplemented(ref.Name) {
				mechanism = append(mechanism, ref.Name)
			}
		}
	}
	whole := ""
	switch {
	case len(gate) > 0:
		whole = "applies_to needs " + strings.Join(gate, ", ") + ", which this build does not run"
	case len(code) > 0:
		whole = "detection.code needs " + strings.Join(code, ", ") + ", which this build does not run"
	}
	return func(c Case) string {
		// What the author declared comes first: they know what the case
		// needs, and this build may not be able to see that it is missing.
		if c.Unevaluable != "" {
			return c.Unevaluable
		}
		if whole != "" {
			return whole
		}
		if c.Expect.Stage == StageContinuous && len(mechanism) > 0 {
			return "continuous needs " + strings.Join(mechanism, ", ") + ", which this build does not run"
		}
		return ""
	}
}
