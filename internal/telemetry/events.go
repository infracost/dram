// Package telemetry holds the usage events Dram can send, the consent
// rules that decide whether they are sent, and the request that sends them.
// Every property is an enum, a count, a bucket, a boolean or a USD amount.
package telemetry

import (
	"regexp"
	"strings"
)

// Event is one usage event. Its exported fields are its properties.
type Event interface{ Name() string }

type SetupCompleted struct {
	ClaudeFound  bool `json:"claudeFound"`
	CodexFound   bool `json:"codexFound"`
	CopilotFound bool `json:"copilotFound"`
	ScheduleOn   bool `json:"scheduleOn"`
}

type RunCompleted struct {
	Trigger         Trigger       `json:"trigger"`
	DurationSeconds int64         `json:"durationSeconds"`
	SessionCount    SessionBucket `json:"sessionCount"`
	StopReason      StopReason    `json:"stopReason"`
	NoModel         bool          `json:"noModel"`
	// The model calls this command made, and what they were charged at
	// catalog API rates.
	ModelCalls       int     `json:"modelCalls"`
	EstimatedCalls   int     `json:"estimatedCalls"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CachedTokens     int64   `json:"cachedTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	ChargedUSD       float64 `json:"chargedUsd"`
}

type ReportViewed struct {
	Format           ReportFormat `json:"format"`
	FromNotification bool         `json:"fromNotification"`
	FromAgent        bool         `json:"fromAgent"`
}

type LoggedIn struct {
	Method LoginMethod `json:"method"`
}

// EvidenceViewed carries no text, only whether the reference resolved.
type EvidenceViewed struct {
	Resolved bool `json:"resolved"`
}

func (SetupCompleted) Name() string { return "dram-setup-completed" }
func (RunCompleted) Name() string   { return "dram-run-completed" }
func (ReportViewed) Name() string   { return "dram-report-viewed" }
func (LoggedIn) Name() string       { return "dram-login" }
func (EvidenceViewed) Name() string { return "dram-evidence-viewed" }

type OS string

const (
	OSDarwin  OS = "darwin"
	OSLinux   OS = "linux"
	OSWindows OS = "windows"
	OSOther   OS = "other"
)

func OSOf(goos string) OS {
	switch v := OS(goos); v {
	case OSDarwin, OSLinux, OSWindows:
		return v
	}
	return OSOther
}

type Version string

const VersionDev Version = "dev"

var releasePattern = regexp.MustCompile(`^v?(\d+\.\d+\.\d+)$`)

// VersionOf is MAJOR.MINOR.PATCH for a release build and dev for anything
// else, such as a git describe or prerelease version.
func VersionOf(s string) Version {
	if m := releasePattern.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		return Version(m[1])
	}
	return VersionDev
}

type Trigger string

const (
	TriggerManual    Trigger = "manual"
	TriggerScheduled Trigger = "scheduled"
	TriggerSetup     Trigger = "setup"
	TriggerRefresh   Trigger = "refresh"
)

type SessionBucket string

const (
	SessionsZero       SessionBucket = "zero"
	SessionsUnder10    SessionBucket = "under-10"
	SessionsUnder50    SessionBucket = "under-50"
	SessionsUnder200   SessionBucket = "under-200"
	SessionsAtLeast200 SessionBucket = "at-least-200"
)

func SessionBucketOf(n int) SessionBucket {
	switch {
	case n <= 0:
		return SessionsZero
	case n < 10:
		return SessionsUnder10
	case n < 50:
		return SessionsUnder50
	case n < 200:
		return SessionsUnder200
	}
	return SessionsAtLeast200
}

type StopReason string

const (
	StopNone        StopReason = "none"
	StopTimeLimit   StopReason = "time-limit"
	StopBudgetLimit StopReason = "budget-limit"
	StopAgentLimit  StopReason = "agent-limit"
	StopInterrupted StopReason = "interrupted"
	StopError       StopReason = "error"
)

type ReportFormat string

const (
	FormatTerminal ReportFormat = "terminal"
	FormatHTML     ReportFormat = "html"
	FormatJSON     ReportFormat = "json"
	FormatPlugin   ReportFormat = "plugin"
)

type LoginMethod string

const (
	LoginBrowser LoginMethod = "browser"
	LoginDevice  LoginMethod = "device"
)
