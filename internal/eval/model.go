package eval

// This file judges a model-detected pattern's cases. The model's answer is
// checked in beside the fixture, so the parse and verify stages are judged
// against fixed bytes: CI makes no model call, needs no key and no price
// catalog, costs nothing, and cannot fail on a change of wording.

import (
	"fmt"
	"io/fs"
	"strings"

	"github.com/infracost/dram/internal/blocks/propose"
)

// answerSuffix is how a case's recorded model response is named: the
// fixture's own name with this in place of .json.
const answerSuffix = ".answer.json"

// judgeModel replays one case's recorded answer against its history under
// cfg, and reports every item that survived verification. None means the case
// proposed nothing.
func judgeModel(fsys fs.FS, fixture string, cfg propose.Config) ([]Proposes, error) {
	r, err := LoadFixture(fsys, fixture)
	if err != nil {
		return nil, err
	}
	path := answerPath(fixture)
	answer, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, fmt.Errorf("no recorded model response at %s", path)
	}
	items, err := propose.Judge(r, answer, cfg)
	if err != nil {
		return nil, err
	}
	out := make([]Proposes, 0, len(items))
	for _, item := range items {
		one := Proposes{Kind: item.Kind}
		if item.Signal != nil {
			one.Signal = item.Signal.Type
		}
		out = append(out, one)
	}
	return out, nil
}

// answerPath is where a case's recorded response lives, beside its fixture.
func answerPath(fixture string) string {
	return strings.TrimSuffix(fixture, ".json") + answerSuffix
}

// sameProposal reports whether verification left exactly what the case
// declared. An extra item is a false positive, not a pass.
func sameProposal(want *Proposes, got []Proposes) bool {
	switch {
	case want == nil:
		return false
	case want.Nothing:
		return len(got) == 0
	case len(got) != 1:
		return false
	}
	return want.Kind == got[0].Kind && want.Signal == got[0].Signal
}

// shown is what verification left, as a result line names it.
func shown(got []Proposes) string {
	if len(got) == 0 {
		return "proposes nothing"
	}
	out := make([]string, 0, len(got))
	for _, p := range got {
		out = append(out, p.Kind+"/"+p.Signal)
	}
	return "proposes " + strings.Join(out, ", ")
}
