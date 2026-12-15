package collected

import (
	"time"

	"github.com/shopspring/decimal"
)

// Causes of a cache rebuild. Idle and model switch are avoidable; other
// covers rebuilds the logs do not explain, such as the provider evicting the
// cache early or the tools or instructions changing mid-session.
const (
	RebuildIdle        = "idle"
	RebuildModelSwitch = "model_switch"
	RebuildOther       = "other"
)

// RebuildFixes is how to avoid each avoidable cause of a rebuild.
var RebuildFixes = map[string]string{
	RebuildIdle:        "After a break longer than the cache lasts, start a fresh session with a short handoff rather than resuming a long one, or compact it before you step away",
	RebuildModelSwitch: "Choose the model when a session starts, or hand work to a subagent on the other model, rather than switching mid-session",
}

// RebuildTally is how many priced rebuilds one cause had, and what they cost.
type RebuildTally struct {
	Count int
	USD   decimal.Decimal
}

// Avoidable tallies the priced idle and model-switch rebuilds by cause.
func (c *CacheRebuilds) Avoidable() map[string]*RebuildTally {
	out := map[string]*RebuildTally{}
	for _, rb := range c.Rebuilds {
		if rb.Cause == RebuildOther || rb.ExtraUSD == nil {
			continue
		}
		if out[rb.Cause] == nil {
			out[rb.Cause] = &RebuildTally{}
		}
		out[rb.Cause].Count++
		out[rb.Cause].USD = out[rb.Cause].USD.Add(*rb.ExtraUSD)
	}
	return out
}

// CacheRebuilds are the model calls that sent most of a session's context
// again instead of reading it from the provider's prompt cache, and what that
// cost above reading it from the cache.
type CacheRebuilds struct {
	// AvoidableHighUSD is the extra cost of the idle and model-switch
	// rebuilds, and SpendHighUSD the priced cost of the same sessions'
	// calls, both at the cost rows' high estimate.
	AvoidableHighUSD decimal.Decimal `json:"avoidable_high_usd"`
	Rebuilds         []CacheRebuild  `json:"rebuilds"`
	SpendHighUSD     decimal.Decimal `json:"spend_high_usd"`
}

// CacheRebuild is one model call that rebuilt the cache.
type CacheRebuild struct {
	At       time.Time        `json:"at"`
	Cause    string           `json:"cause"`
	ExtraUSD *decimal.Decimal `json:"extra_high_usd,omitempty"`
	// IdleMinutes is the time since the session's previous model call.
	IdleMinutes   int    `json:"idle_minutes"`
	Model         string `json:"model"`
	PreviousModel string `json:"previous_model,omitempty"`
	SessionID     string `json:"session_id"`
	Source        string `json:"source"`
	Tokens        int64  `json:"tokens"`
	// TTL is the cache lifetime the session's earlier writes recorded, 5m
	// or 1h, or "" when they recorded none: what decides whether it expired.
	TTL     string `json:"ttl,omitempty"`
	UsageID string `json:"usage_id"`
}
