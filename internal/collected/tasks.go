package collected

import (
	"time"

	"github.com/shopspring/decimal"
)

// Tasks are the window's sessions grouped into pieces of work.
type Tasks struct {
	SelfCallsExcluded int    `json:"self_calls_excluded"`
	Tasks             []Task `json:"tasks"`
}

// Task is one piece of work, often several sessions, with its metrics.
type Task struct {
	Context     TaskContext   `json:"context"`
	Corrections int           `json:"corrections"`
	Cost        TaskCost      `json:"cost"`
	Edits       int           `json:"edits"`
	End         time.Time     `json:"end,omitzero"`
	ID          string        `json:"id"`
	Key         string        `json:"key,omitempty"`
	Refs        []TaskRef     `json:"refs,omitempty"`
	Repeats     int           `json:"repeats"`
	Repo        string        `json:"repo,omitempty"`
	Sessions    []TaskSession `json:"sessions"`
	Signal      string        `json:"signal"`
	Start       time.Time     `json:"start,omitzero"`
	TestRuns    int           `json:"test_runs"`
	Title       string        `json:"title"`
	Tokens      Tokens        `json:"tokens"`
	UserTurns   int           `json:"user_turns"`
}

// TaskRef is a PR, issue, ticket or push to main that a task's sessions name.
// Role is created only with Evidence for it, otherwise seen. Weight counts the
// records that name it, with a prompt or branch counting more.
type TaskRef struct {
	At       time.Time `json:"at,omitzero"`
	Evidence string    `json:"evidence,omitempty"`
	From     []string  `json:"from"`
	ID       string    `json:"id"`
	Role     string    `json:"role"`
	Scope    string    `json:"scope"`
	Tracker  string    `json:"tracker"`
	Type     string    `json:"type"`
	Weight   int       `json:"weight"`
}

// TaskSession is one session in a task and the signal that joined it.
type TaskSession struct {
	End       time.Time `json:"end,omitzero"`
	SessionID string    `json:"session_id"`
	Source    string    `json:"source"`
	Start     time.Time `json:"start,omitzero"`
	Via       string    `json:"via"`
}

// TaskCost is the task's usage priced from the catalog.
type TaskCost struct {
	HighUSD decimal.Decimal `json:"high_usd"`
	LowUSD  decimal.Decimal `json:"low_usd"`
	// TopTierHighUSD is the part of HighUSD on premium models. Nil when the
	// task has no cost rows.
	TopTierHighUSD  *decimal.Decimal `json:"top_tier_high_usd,omitempty"`
	UnpricedRecords int              `json:"unpriced_records"`
}

// TaskContext is the task's recorded context telemetry.
type TaskContext struct {
	Compactions int `json:"compactions"`
	LimitErrors int `json:"limit_errors"`
	// PeakTokens is the largest context the task's sessions recorded.
	PeakTokens *int64 `json:"peak_tokens,omitempty"`
}
