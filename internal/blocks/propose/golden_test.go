package propose

import (
	"testing"

	"github.com/infracost/dram/internal/testutil"
)

// The proposal call's prompt and answer schema, as the shipped pattern's
// judge.md, agents.md and kinds.yaml build them. These files are what the
// pack-built output is held to, byte for byte: they were written against the
// Go constants the pack replaced, and still match them.
func TestTheProposalCallIsTheBytesInTestdata(t *testing.T) {
	testutil.Golden(t, "testdata/prompt.golden", request{cfgs: group{shipped()}}.render(nil))
	testutil.Golden(t, "testdata/answer-schema.golden", group{shipped()}.proposalSchema())
}

// recommend's section is its rules, kinds, signals and effects as they read
// before the CLI took the frame: only the role line and the inputs list left
// it, for the frame to write once.
func TestRecommendsSectionKeepsItsRules(t *testing.T) {
	testutil.Golden(t, "testdata/recommend-section.golden", shipped().section())
}
