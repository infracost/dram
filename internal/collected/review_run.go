package collected

import (
	"regexp"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// ReviewRun records one review: what was planned and reviewed, every model
// call and what it cost against the budget, and why it stopped early.
type ReviewRun struct {
	AgentPauses []AgentPause  `json:"agent_pauses,omitzero"`
	Budget      ReviewBudget  `json:"budget"`
	Calls       []ReviewCall  `json:"calls"`
	Chunks      ChunkCounts   `json:"chunks"`
	Complete    bool          `json:"complete"`
	Coverage    string        `json:"coverage"`
	Errors      []ReviewError `json:"errors"`
	FinishedAt  time.Time     `json:"finished_at,omitzero"`
	StartedAt   time.Time     `json:"started_at"`
	Stop        StopReason    `json:"stop,omitempty"`
	Strata      StrataCounts  `json:"strata"`
	Window      Window        `json:"window"`
}

// AgentPause is an agent whose provider refused calls until it resets.
type AgentPause struct {
	Agent       string    `json:"agent"`
	Basis       string    `json:"basis"`
	Detail      string    `json:"detail"`
	ResetsAt    time.Time `json:"resets_at,omitzero"`
	UsedPercent *float64  `json:"used_percent,omitempty"`
}

// Review coverage: every chunk was planned, or the plan left some out.
const (
	CoverageAll    = "all"
	CoverageSample = "sample"
)

// ChunkCounts counts a run's chunks. Planned chunks are cached or sent;
// skipped ones were left out or never reached.
type ChunkCounts struct {
	Cached   int `json:"cached"`
	Failed   int `json:"failed"`
	Planned  int `json:"planned"`
	Reviewed int `json:"reviewed"`
	Salvaged int `json:"salvaged"`
	Skipped  int `json:"skipped"`
	Total    int `json:"total"`
}

// Done is the planned chunks that have an answer, cached or new.
func (c ChunkCounts) Done() int { return c.Cached + c.Reviewed }

// StrataCounts counts the day, project and session strata the chunks fall
// in, and how many a finished chunk covers.
type StrataCounts struct {
	Covered int `json:"covered"`
	Total   int `json:"total"`
}

// ReviewBudget is the rolling 30-day budget: the limit, what earlier runs
// spent, what this run planned and what it was charged.
type ReviewBudget struct {
	ChargedUSD     decimal.Decimal `json:"charged_usd"`
	LimitUSD       decimal.Decimal `json:"limit_usd"`
	PlannedUSD     decimal.Decimal `json:"planned_usd"`
	SpentBeforeUSD decimal.Decimal `json:"spent_before_usd"`
}

// ReviewCall is one model call, as the usage ledger keeps it.
type ReviewCall struct {
	Account     string          `json:"account,omitempty"`
	ActualModel string          `json:"actual_model,omitempty"`
	Agent       string          `json:"agent"`
	At          time.Time       `json:"at"`
	ChargedUSD  decimal.Decimal `json:"charged_usd"`
	Chunk       string          `json:"chunk,omitempty"`
	EstimateUSD decimal.Decimal `json:"estimate_usd"`
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	Location    string          `json:"location,omitempty"`
	Model       string          `json:"model"`
	PackID      string          `json:"pack_id,omitempty"`
	PackTrust   string          `json:"pack_trust,omitempty"`
	PatternID   string          `json:"pattern_id,omitempty"`
	Priced      string          `json:"priced"`
	Status      CallStatus      `json:"status"`
	Tokens      CallTokens      `json:"tokens"`
}

// CallStatus is how a ReviewCall ended.
type CallStatus string

const (
	CallPending CallStatus = "pending"
	CallOK      CallStatus = "ok"
	CallInvalid CallStatus = "invalid"
	CallFailed  CallStatus = "failed"
)

// ReviewCall pricing bases.
const (
	PricedExact  = "catalog"
	PricedRefund = "refused"
)

// ReviewError is a chunk that could not be reviewed, or an agent that could
// not be started.
type ReviewError struct {
	Agent    string `json:"agent,omitempty"`
	Chunk    string `json:"chunk,omitempty"`
	Error    string `json:"error"`
	Location string `json:"location,omitempty"`
	Stage    Stage  `json:"stage,omitempty"`
}

// Stage is where a ReviewError happened.
type Stage string

const (
	StageStart   Stage = "start"
	StageCall    Stage = "call"
	StageAnswer  Stage = "answer"
	StageStopped Stage = "stopped"
)

// StopReason is why a review stopped early, or StopNone.
type StopReason string

// Why a review stopped early. The first that applies wins.
const (
	StopNone        StopReason = ""
	StopBudget      StopReason = "budget"
	StopFailed      StopReason = "failed"
	StopInterrupted StopReason = "interrupted"
	StopTimeLimit   StopReason = "time_limit"
	StopAgentLimit  StopReason = "agent_limit"
	StopNoPrices    StopReason = "no_prices"
	StopUnpriced    StopReason = "unpriced_model"
)

// Summary is the error without a repeated agent name, with agent log
// output reduced to its last meaningful line.
func (e ReviewError) Summary() string { return errorSummary(e.Agent, e.Error) }

func errorSummary(agent, text string) string {
	msg := strings.TrimSpace(text)
	if agent != "" {
		msg = strings.TrimPrefix(msg, agent+" ")
	}
	head, detail, ok := strings.Cut(msg, ": ")
	if !ok || !strings.Contains(detail, "\n") && !logLine.MatchString(detail) {
		return msg
	}
	if line := lastLogError(detail); line != "" {
		return head + ": " + line
	}
	return head
}

var logLine = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ][0-9:.]+Z?\s+(ERROR|WARN|WARNING|INFO|DEBUG|TRACE)\s+(?:[\w:]+:\s+)?`)

// lastLogError picks the last error line from agent output, without its
// timestamp, level and source; with no error line, the last line.
func lastLogError(s string) string {
	last, lastError := "", ""
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		level := ""
		if m := logLine.FindStringSubmatch(line); m != nil {
			level = m[1]
			line = strings.TrimSpace(strings.TrimPrefix(line[len(m[0]):], "error="))
		}
		if line == "" {
			continue
		}
		last = line
		if level == "ERROR" || strings.HasPrefix(strings.ToLower(line), "error") {
			lastError = line
		}
	}
	if lastError != "" {
		return lastError
	}
	return last
}
