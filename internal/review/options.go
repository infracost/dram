package review

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/shopspring/decimal"
)

// Options are the accounts a model call may use.
type Options struct {
	// Agents are the per-agent accounts and models.
	Agents map[string]agent.Config
	// Headroom skips a Codex account whose plan use is at or above this
	// percent; 100 or more never skips.
	Headroom int
}

// Budget is the rolling 30-day budget every run on the machine shares, and
// the accounts an agent has paused. It must be safe for concurrent use.
type Budget interface {
	// Budget is the limit and what the last 30 days have been charged.
	Budget() (limit, spent decimal.Decimal)
	// AddedSpent is what packs that are not built in were charged of that.
	AddedSpent() decimal.Decimal
	// SpentSince is what calls of kind made at or after t were charged.
	SpentSince(t time.Time, kind string) decimal.Decimal
	// Reserve records a call at its estimate before it starts.
	Reserve(c collected.ReviewCall) (id string, err error)
	// Settle replaces a reservation with what the call cost; a refused call
	// is removed.
	Settle(id string, c collected.ReviewCall) error
	Paused(account string) *agent.LimitError
	Pause(account string, e *agent.LimitError) error
}

// Blocked is why account cannot take calls: a saved agent pause, or
// Codex's plan use at or above headroom percent.
func Blocked(b Budget, headroom int, name, account string, cfg agent.Config) *agent.LimitError {
	if limit := b.Paused(account); limit != nil {
		return limit
	}
	if name == config.Codex && headroom > 0 {
		return agent.CodexHeadroom(cfg, headroom)
	}
	return nil
}

// Settle charges a reserved call for what it used: its tokens at the
// answering model's rate when the catalog has it, else at the requested
// model's, and nothing when the agent refused it for a limit. It settles
// before it pauses the account, so a refused call is never left charged.
// It returns the settled call and the limit, if any.
func Settle(b Budget, id string, rc collected.ReviewCall, resp agent.Response, runErr error) (collected.ReviewCall, *agent.LimitError, error) {
	rc.ActualModel, rc.Tokens, rc.Status = resp.Model, resp.Tokens, collected.CallOK
	if resp.Tokens.Known {
		rate, _ := catalog.Active().RateFor(rc.Model, providersOf[rc.Agent]...)
		if actual, exact := catalog.Active().RateFor(resp.Model); resp.Model != "" && exact {
			rate = actual
		}
		rc.ChargedUSD = rate.Cost(resp.Tokens)
	}
	var limit *agent.LimitError
	switch {
	case errors.As(runErr, &limit):
		rc.ChargedUSD, rc.Priced, rc.Status = decimal.Zero, collected.PricedRefund, collected.CallFailed
	case runErr != nil:
		rc.Status = collected.CallFailed
	}
	if err := b.Settle(id, rc); err != nil {
		return rc, limit, err
	}
	if limit != nil {
		if err := b.Pause(rc.Account, limit); err != nil {
			return rc, limit, err
		}
	}
	return rc, limit, nil
}

// DefaultAgents are the accounts and models a review uses without settings.
func DefaultAgents() map[string]agent.Config {
	return map[string]agent.Config{
		config.Claude:  {Binary: "claude", Model: "claude-sonnet-5"},
		config.Codex:   {Binary: "codex", Model: agent.CodexModel("")},
		config.Copilot: {Binary: "copilot", Model: "gpt-6-luna"},
	}
}

// DefaultLocationConfigDir is the account directory that reviews a history
// root: the root itself, or empty for the agent's standard directory, which
// keeps the normal login. Claude Code keys its credential by the value of
// CLAUDE_CONFIG_DIR, so when the environment already points the agent's
// variable at root, that value is kept exactly as set.
func DefaultLocationConfigDir(name, root string) string {
	if root == "" {
		return ""
	}
	if v := agent.ConfigEnv[name]; v != "" {
		if set := os.Getenv(v); set != "" && fsutil.Absolute(set) == fsutil.Absolute(root) {
			return set
		}
	}
	home, _ := os.UserHomeDir()
	if home != "" && fsutil.Absolute(root) == fsutil.Absolute(filepath.Join(home, "."+name)) {
		return ""
	}
	return fsutil.Absolute(root)
}

// AgentForLocation is the account that reviews history under location: the
// agent's settings, with the location's default config dir when they name
// none.
func (o Options) AgentForLocation(name, location string) agent.Config {
	a := o.Agents[name]
	a.Args = slices.Clone(a.Args)
	if location == "" {
		return a
	}
	if a.ConfigDir == "" {
		a.ConfigDir = DefaultLocationConfigDir(name, location)
		a.StandardConfig = a.ConfigDir == ""
	}
	return a
}

// AccountID identifies the account a config runs as, for agent pauses.
func AccountID(name string, c agent.Config) string {
	return collected.Hash([]byte(name + "\x00" + agent.AccountContext(c, name)))
}

// providersOf are the catalog providers an agent's models come from, for
// pricing a model the catalog does not list.
var providersOf = map[string][]string{config.Claude: {"anthropic"}, config.Codex: {"openai"}, config.Copilot: {"openai", "anthropic"}}
