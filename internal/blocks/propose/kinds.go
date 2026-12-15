package propose

import "github.com/infracost/dram/internal/store"

// The record types a recommendation is made of live in the result store, so
// a proposed item and a code check produce the same shapes.
type (
	Rate     = store.Rate
	Savings  = store.Savings
	Evidence = store.Evidence
)

// kindSkillChange is the one kind id the CLI has a rule of its own for: an
// item that changes a skill must name a skill the person has. Every other
// kind is whatever the pattern calls it.
const kindSkillChange = "skill-change"

// Effects say what the figures for a recommendation mean.
const (
	// effectRemovesTurns: the cited prompts would not be sent.
	effectRemovesTurns = "removes-turns"
	// effectReprices: the cited work runs on a cheaper model.
	effectReprices = "reprices"
	// effectShrinksContext: requests are held under the context signal's
	// token count, by compacting or starting fresh sooner.
	effectShrinksContext = "shrinks-context"
	// effectAvoidsRebuilds: the cache-rebuild signal's rebuilds stop.
	effectAvoidsRebuilds = "avoids-rebuilds"
	// effectReducesWork: the cited work still happens, but less of it.
	effectReducesWork = "reduces-work"
)

// effects are the effects a proposal can name.
var effects = []string{effectRemovesTurns, effectReprices, effectShrinksContext, effectAvoidsRebuilds, effectReducesWork}

// effectHelp is what the prompt's {{effects}} says about each effect: when it
// applies and how code counts it. It describes the savings code, so it lives
// beside it rather than in a pack.
var effectHelp = map[string]string{
	effectRemovesTurns:   `if the change means the cited prompts would no longer be sent, such as asking for status, pasting output back, correcting the same mistake, or asking for what a skill should have done itself. Code counts all of a cited prompt that did no work, with the person's time replying before it, and of one whose work moves into a skill, script, hook or earlier turn, the larger of the turn it saves and your "share". When the problem is work done again (rewriting a PR description, re-running a command after a fix), use a "redo" signal: code then counts every prompt it matches in full.`,
	effectReprices:       `if it moves recurring work to a cheaper model or effort: set "from_model" to the model it uses now and "to_model" to the cheaper one, and a signal that matches that work (a skill's runs, a job, a project, or the model itself). Every call on from_model in every prompt the signal matches is repriced.`,
	effectShrinksContext: `if it holds requests to a smaller size, such as a lower autoCompactWindow or starting fresh sooner: use a "context" signal whose value is the token count it would hold requests under. Code prices the tokens above it in every matching prompt.`,
	effectAvoidsRebuilds: `if it stops the cache being rebuilt, such as compacting or handing off before a break, or picking the model up front: use a "cache-rebuild" signal. Code sums those rebuilds' extra cost.`,
	effectReducesWork:    `if the work still happens with fewer turns or calls: code counts your "share" of the cited prompts' wait and spend.`,
}

// effectSignal is the signal an effect's help tells the model to use. A
// pattern that does not offer it does not offer the effect.
var effectSignal = map[string]string{effectShrinksContext: signalContext, effectAvoidsRebuilds: signalCacheRebuild}
