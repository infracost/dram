// Package eval is the vocabulary of a pattern's evaluation cases: the labeled
// case file, the fixture each case is judged against, and the three-way
// result the merge bar reports. A fixture is a collected.Report, which is
// what the check blocks consume at run time, so a case that passes here
// cannot behave differently on a real session.
package eval

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/store"
)

// Stage is what a code-checked case expects detection to reach. A pack does
// not add to this list.
type Stage string

// Outcome is how one case came out.
type Outcome string

// Case is one line of patterns/<name>/eval/cases.jsonl.
type Case struct {
	ID     string `json:"id"`
	Packet string `json:"packet"`
	Expect Expect `json:"expect"`
	Why    string `json:"why"`
	// Unevaluable is the author saying this case cannot be judged from a
	// fixture, and why. It is reported, never run, and never a pass.
	Unevaluable string `json:"unevaluable,omitempty"`
}

// Expect is a stage for a code-checked pattern, or a proposal for a
// model-judged one. Exactly one of the two is set.
type Expect struct {
	Stage    Stage
	Proposes *Proposes
}

// Proposes is what a model-judged case expects to come back. Nothing is a
// case that must produce no proposal at all.
type Proposes struct {
	Nothing bool
	Kind    string
	Signal  string
}

// Result is one judged case, as the runner reports it and --json emits it.
type Result struct {
	Pattern  string  `json:"pattern"`
	CaseID   string  `json:"case"`
	Outcome  Outcome `json:"outcome"`
	Expected string  `json:"expected"`
	Got      string  `json:"got,omitempty"`
	// Reason says what stopped an unevaluable case from being judged.
	Reason string `json:"reason,omitempty"`
	Why    string `json:"why,omitempty"`
	// HeldBy are the mechanisms that put the case at StageContinuous, and
	// SetupReadAt when the configuration they read was read.
	HeldBy      []string  `json:"held_by,omitempty"`
	SetupReadAt time.Time `json:"setup_read_at,omitzero"`
}

// The stages a case may expect. A pattern reaches StageContinuous when one of
// its mechanisms holds; a case expecting it over a mechanism this build does
// not run is reported unevaluable rather than failed.
const (
	StageSeen        Stage = "seen"
	StageContinuous  Stage = "continuous"
	StageOpportunity Stage = "opportunity"
	StageNone        Stage = "none"
)

// How a case comes out. Unevaluable is not a pass: a case whose detection
// needs a block this build does not run has not been judged, and saying so
// is the only safe answer. Errored is the pack being wrong rather than the
// rules, so it is reported apart from a failure.
const (
	Pass        Outcome = "pass"
	Fail        Outcome = "fail"
	Unevaluable Outcome = "unevaluable"
	Errored     Outcome = "error"
)

// LoadCases reads a pattern's cases.jsonl. A blank line is skipped; a line
// that does not parse, or a case missing an id, packet or expect, is an
// error, because a case the runner silently drops is a bar nobody is held to.
func LoadCases(fsys fs.FS, path string) ([]Case, error) {
	f, err := fsys.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []Case
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 0, 64*1024), maxCaseLine)
	for line := 1; s.Scan(); line++ {
		text := strings.TrimSpace(s.Text())
		if text == "" {
			continue
		}
		var c Case
		if err := json.Unmarshal([]byte(text), &c); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		if err := c.valid(); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		out = append(out, c)
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// LoadFixture reads one case's packet: a collected.Report in the shape a run
// collects, which is the only input type the cases use.
func LoadFixture(fsys fs.FS, path string) (*collected.Report, error) {
	f, err := fsys.Open(path)
	if err != nil {
		return nil, fmt.Errorf("fixture: %w", err)
	}
	defer func() { _ = f.Close() }()
	var r collected.Report
	dec := json.NewDecoder(f)
	// A hand-authored fixture with a misspelled field is a broken case, not
	// an empty one, so an unknown field is an error.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("fixture %s: %w", path, err)
	}
	return &r, nil
}

// StageOf is the stage one pattern's detection reached. A pattern that
// produced no finding reached StageNone, because it was counted against
// nothing.
func StageOf(f *store.Recommendation) Stage {
	switch {
	case f == nil:
		return StageNone
	case len(f.HeldBy) > 0:
		return StageContinuous
	case f.Status == store.Opportunity:
		return StageOpportunity
	default:
		return StageSeen
	}
}

// String is the expectation as the case file wrote it, for the line a
// failure prints.
func (e Expect) String() string {
	if e.Proposes == nil {
		return string(e.Stage)
	}
	if e.Proposes.Nothing {
		return "proposes nothing"
	}
	return "proposes " + e.Proposes.Kind + "/" + e.Proposes.Signal
}

// UnmarshalJSON reads either vocabulary: a stage name for a code-checked
// case, or a proposes object for a model-judged one.
func (e *Expect) UnmarshalJSON(b []byte) error {
	var stage string
	if err := json.Unmarshal(b, &stage); err == nil {
		if !knownStage(Stage(stage)) {
			return fmt.Errorf("expect: unknown stage %q", stage)
		}
		*e = Expect{Stage: Stage(stage)}
		return nil
	}
	var model struct {
		Proposes json.RawMessage `json:"proposes"`
	}
	if err := json.Unmarshal(b, &model); err != nil || len(model.Proposes) == 0 {
		return errors.New("expect: want a stage name or a proposes object")
	}
	p, err := proposesOf(model.Proposes)
	if err != nil {
		return err
	}
	*e = Expect{Proposes: p}
	return nil
}

// MarshalJSON writes an expectation back in the shape the case file uses, so
// a case round-trips.
func (e Expect) MarshalJSON() ([]byte, error) {
	if e.Proposes == nil {
		return json.Marshal(string(e.Stage))
	}
	if e.Proposes.Nothing {
		return []byte(`{"proposes":"nothing"}`), nil
	}
	return json.Marshal(map[string]any{"proposes": map[string]string{
		"kind": e.Proposes.Kind, "signal": e.Proposes.Signal,
	}})
}

// maxCaseLine bounds one case line, so a corrupt file is an error rather
// than an allocation.
const maxCaseLine = 1 << 20

func (c Case) valid() error {
	switch {
	case c.ID == "":
		return errors.New("case: no id")
	case c.Packet == "":
		return fmt.Errorf("case %s: no packet", c.ID)
	case c.Expect.Stage == "" && c.Expect.Proposes == nil:
		return fmt.Errorf("case %s: no expect", c.ID)
	}
	return nil
}

func knownStage(s Stage) bool {
	switch s {
	case StageSeen, StageContinuous, StageOpportunity, StageNone:
		return true
	}
	return false
}

// proposesOf reads the two shapes a model case expects: the word nothing, or
// a kind and a signal.
func proposesOf(raw json.RawMessage) (*Proposes, error) {
	var word string
	if err := json.Unmarshal(raw, &word); err == nil {
		if word != "nothing" {
			return nil, fmt.Errorf("expect: unknown proposes %q", word)
		}
		return &Proposes{Nothing: true}, nil
	}
	var one struct {
		Kind   string `json:"kind"`
		Signal string `json:"signal"`
	}
	if err := json.Unmarshal(raw, &one); err != nil {
		return nil, fmt.Errorf("expect: %w", err)
	}
	if one.Kind == "" || one.Signal == "" {
		return nil, errors.New("expect: proposes needs a kind and a signal")
	}
	return &Proposes{Kind: one.Kind, Signal: one.Signal}, nil
}
