package pipeline

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
	"github.com/shopspring/decimal"
)

// usageWindow is how far back the budget counts.
const usageWindow = 30 * 24 * time.Hour

// An agent pause without a reset time lasts long enough to stop a run
// hammering an exhausted account, but is retried within a working day.
const (
	defaultPause = time.Hour
	maxPause     = 8 * 24 * time.Hour
)

// Budget is the usage ledger, usage.json: the model calls of the last 30
// days with what each was charged, and the accounts an agent has paused.
// Every run on the machine shares it. It implements review.Budget.
type Budget struct {
	mu    sync.Mutex
	path  string
	limit decimal.Decimal
	file  usageFile
}

type usageFile struct {
	Version int                    `json:"version"`
	Calls   []collected.ReviewCall `json:"calls"`
	Limits  map[string]AgentPause  `json:"limits"`
}

// AgentPause is an agent account that refused calls until ResetsAt.
type AgentPause struct {
	Agent      string    `json:"agent"`
	ResetsAt   time.Time `json:"resets_at"`
	Detail     string    `json:"detail,omitempty"`
	ObservedAt time.Time `json:"observed_at"`
}

// LoadBudget reads the ledger, dropping calls older than the budget window
// and pauses that have ended. A call left pending by a crash stays charged
// at its estimate. A ledger that exists but can't be read is an error:
// starting empty would spend the budget again and, on the next save, erase
// the record and every saved pause.
func LoadBudget(state string, limit decimal.Decimal) (*Budget, error) {
	u := &Budget{path: filepath.Join(state, "usage.json"), limit: limit}
	if err := fsutil.ReadJSON(u.path, &u.file); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("the usage ledger %s can't be read, so the 30-day budget can't be kept (%w); fix or remove it to start the budget again", u.path, err)
	}
	u.file.Version = 1
	since := time.Now().Add(-usageWindow)
	u.file.Calls = slices.DeleteFunc(u.file.Calls, func(c collected.ReviewCall) bool {
		return c.At.Before(since)
	})
	for account, p := range u.file.Limits {
		if !p.ResetsAt.After(time.Now()) {
			delete(u.file.Limits, account)
		}
	}
	if u.file.Limits == nil {
		u.file.Limits = map[string]AgentPause{}
	}
	return u, nil
}

// Budget is the limit and what the last 30 days were charged.
func (u *Budget) Budget() (decimal.Decimal, decimal.Decimal) {
	u.mu.Lock()
	defer u.mu.Unlock()
	spent := decimal.Zero
	for _, c := range u.file.Calls {
		spent = spent.Add(c.ChargedUSD)
	}
	return u.limit, spent
}

// AddedSpent is what packs that are not built in were charged over the last
// 30 days. A call recorded before packs were tracked counts as built in.
func (u *Budget) AddedSpent() decimal.Decimal {
	u.mu.Lock()
	defer u.mu.Unlock()
	spent := decimal.Zero
	for _, c := range u.file.Calls {
		if c.PackTrust != "" && c.PackTrust != string(pack.TrustBuiltin) {
			spent = spent.Add(c.ChargedUSD)
		}
	}
	return spent
}

// SpentSince is what calls of kind made at or after t were charged, a
// pending one at its estimate.
func (u *Budget) SpentSince(t time.Time, kind string) decimal.Decimal {
	u.mu.Lock()
	defer u.mu.Unlock()
	spent := decimal.Zero
	for _, c := range u.file.Calls {
		if c.Kind == kind && !c.At.Before(t) {
			spent = spent.Add(c.ChargedUSD)
		}
	}
	return spent
}

// Reserve saves a call at its estimate before it starts.
func (u *Budget) Reserve(c collected.ReviewCall) (string, error) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	c.ID = hex.EncodeToString(b)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.file.Calls = append(u.file.Calls, c)
	return c.ID, u.save()
}

// Settle replaces a reservation with what the call cost. A refused call
// cost nothing and is removed.
func (u *Budget) Settle(id string, c collected.ReviewCall) error {
	c.ID = id
	u.mu.Lock()
	defer u.mu.Unlock()
	i := slices.IndexFunc(u.file.Calls, func(x collected.ReviewCall) bool { return x.ID == id })
	switch {
	case i < 0:
		return nil
	case c.Priced == collected.PricedRefund:
		u.file.Calls = slices.Delete(u.file.Calls, i, i+1)
	default:
		u.file.Calls[i] = c
	}
	return u.save()
}

// Paused is the account's agent pause, or nil.
func (u *Budget) Paused(account string) *agent.LimitError {
	u.mu.Lock()
	defer u.mu.Unlock()
	p, ok := u.file.Limits[account]
	if !ok {
		return nil
	}
	return &agent.LimitError{Agent: p.Agent, Basis: "saved_backoff", ResetsAt: p.ResetsAt, Detail: p.Detail}
}

// Pause saves an agent's refusal until it resets, bounded so a bad reset
// time cannot stop an account for long.
func (u *Budget) Pause(account string, e *agent.LimitError) error {
	now := time.Now().UTC()
	resets := e.ResetsAt
	if !resets.After(now) {
		resets = now.Add(defaultPause)
	}
	if limit := now.Add(maxPause); resets.After(limit) {
		resets = limit
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.file.Limits[account] = AgentPause{Agent: e.Agent, ResetsAt: resets, Detail: e.Detail, ObservedAt: now}
	return u.save()
}

// Pauses are the agent pauses in force, for status and doctor.
func (u *Budget) Pauses() map[string]AgentPause {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make(map[string]AgentPause, len(u.file.Limits))
	for k, v := range u.file.Limits {
		out[k] = v
	}
	return out
}

func (u *Budget) save() error { return fsutil.AtomicJSON(u.path, u.file) }
