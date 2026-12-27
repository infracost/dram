package propose

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/store"
)

// group is the patterns one call per account judges together, ordered by
// pack id and then pattern id. The built-in patterns share a call; each
// added pack's patterns share one of their own.
type group []Config

// newGroup orders cfgs as the prompt writes their sections. An added pack
// shares a call with no other pack: its text could steer another pack's
// answer.
func newGroup(cfgs []Config) (group, error) {
	g := group(slices.Clone(cfgs))
	slices.SortFunc(g, func(a, b Config) int {
		return cmp.Or(cmp.Compare(a.PackID, b.PackID), cmp.Compare(a.PatternID, b.PatternID))
	})
	if len(g) == 0 || !g.merged() && slices.ContainsFunc(g, func(c Config) bool { return c.PackID != g[0].PackID || c.PackTrust == string(pack.TrustBuiltin) }) {
		return nil, fmt.Errorf("a call judges one added pack's patterns or built-in patterns only: %s", strings.Join(g.ids(), ", "))
	}
	return g, nil
}

// merged reports whether the group is the built-in patterns' shared call,
// recorded under the bare account key, rather than one added pack's own.
func (g group) merged() bool {
	return !slices.ContainsFunc(g, func(c Config) bool { return c.PackTrust != string(pack.TrustBuiltin) })
}

// callKey names the group's call for an account. An added pack's calls are
// named by their first pattern after an empty field, so they differ from
// its patterns' keys from before they shared a call.
func (g group) callKey(account string) string {
	if g.merged() {
		return account
	}
	return g[0].PackID + "\x00\x00" + g[0].PatternID + "\x00" + account
}

// windowDays is the widest window any pattern reads.
func (g group) windowDays() int {
	days := 0
	for _, c := range g {
		days = max(days, c.WindowDays)
	}
	return days
}

// effort is the highest any pattern asks for. Each is already capped at the
// CLI's own; none at all leaves the agent's default.
func (g group) effort() string {
	i := -1
	for _, c := range g {
		i = max(i, slices.Index(efforts, c.Effort))
	}
	if i < 0 {
		return ""
	}
	return efforts[i]
}

// inputs are the data sections any pattern reads, in the order the prompt
// writes them. The history is always read.
func (g group) inputs() []string {
	return slices.DeleteFunc(slices.Clone(allInputs), func(in string) bool {
		return in != inputHistory && !slices.ContainsFunc(g, func(c Config) bool { return slices.Contains(c.Inputs, in) })
	})
}

// output is the answer the call is budgeted for: one pattern's for each.
func (g group) output() int { return proposeOutput * len(g) }

// owns reports whether a saved record came from one of the group's patterns.
func (g group) owns(i store.Recommendation) bool {
	return slices.ContainsFunc(g, func(c Config) bool { return c.owns(i) })
}

// configs are the group's patterns by id, as a list reads them.
func (g group) configs() Configs {
	out := Configs{}
	for _, c := range g {
		out[c.PatternID] = c
	}
	return out
}

// ids are the group's pattern ids, in prompt order.
func (g group) ids() []string {
	out := make([]string, 0, len(g))
	for _, c := range g {
		out = append(out, c.PatternID)
	}
	return out
}

// proposalSchema is the JSON schema the call answers in: one list for each
// pattern, under its answer key, every one required.
func (g group) proposalSchema() string {
	props, required := map[string]any{}, make([]string, 0, len(g))
	for _, c := range g {
		props[c.answerKey()] = map[string]any{"type": "array", "items": c.itemSchema()}
		required = append(required, c.answerKey())
	}
	b, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false, "required": required, "properties": props,
	})
	return string(b)
}
