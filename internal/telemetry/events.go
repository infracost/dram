// Package telemetry holds the usage events Dram can send, the consent
// rules that decide whether they are sent, and the request that sends them.
// Every property is an enum, a count, a bucket, a boolean or a USD amount.
package telemetry

import (
	"regexp"
	"strings"
	"time"
)

// Event is one usage event. Its exported fields are its properties.
type Event interface{ Name() string }

type SetupCompleted struct {
	ClaudeFound  bool `json:"claudeFound"`
	CodexFound   bool `json:"codexFound"`
	CopilotFound bool `json:"copilotFound"`
	ScheduleOn   bool `json:"scheduleOn"`
}

// NoModel is a run that made no model call by design. One whose calls were
// all stopped says so in StopReason and ErrorClass.
type RunCompleted struct {
	Trigger         Trigger       `json:"trigger"`
	DurationSeconds int64         `json:"durationSeconds"`
	SessionCount    SessionBucket `json:"sessionCount"`
	StopReason      StopReason    `json:"stopReason"`
	ErrorClass      ErrorClass    `json:"errorClass"`
	NoModel         bool          `json:"noModel"`
	RecsNew         int           `json:"recsNew"`
	// RecsNewDropped counts the new recommendations sent no created event.
	RecsNewDropped     int `json:"recsNewDropped"`
	RecsOpen           int `json:"recsOpen"`
	CallsSkippedBudget int `json:"callsSkippedBudget"`
	CallsSkippedLimit  int `json:"callsSkippedLimit"`
	CallsFailed        int `json:"callsFailed"`
	// AgentTokens is what the person's agents used in the sessions the run
	// read.
	AgentTokens int64 `json:"agentTokens"`
	WindowDays  int   `json:"windowDays"`
	// The model calls this command made, and what they were charged at
	// catalog API rates.
	ModelCalls       int     `json:"modelCalls"`
	EstimatedCalls   int     `json:"estimatedCalls"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CachedTokens     int64   `json:"cachedTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	ChargedUSD       float64 `json:"chargedUsd"`
	// Agents splits the numbers above by agent.
	Agents ByAgent `json:"-"`
	// Packs are the packs the run used, as id@version.
	Packs []PackUsed `json:"packs,omitempty"`
}

type ReportViewed struct {
	Format    ReportFormat `json:"format"`
	FromAgent bool         `json:"fromAgent"`
}

type LoggedIn struct {
	Method LoginMethod `json:"method"`
}

// EvidenceViewed carries no text, only whether the reference resolved.
type EvidenceViewed struct {
	Resolved bool `json:"resolved"`
}

// RecommendationActioned carries no text: a reason or note is only flagged as
// given.
type RecommendationActioned struct {
	Action     RecAction `json:"action"`
	View       RecView   `json:"view"`
	FromStatus RecStatus `json:"fromStatus"`
	PackRef
	WithNote         bool       `json:"withNote"`
	SinceFirstSetup  SinceSetup `json:"sinceFirstSetup"`
	FirstImprovement bool       `json:"firstImprovement"`
	Kind             RecKind    `json:"kind"`
	Age              Age        `json:"age"`
	Via              RecVia     `json:"via"`
	RecID            RecID      `json:"recId,omitempty"`
	// Signal none means no later event can say whether the fix worked.
	Signal RecSignal `json:"signal"`
}

// AfterConfirmedFix is whether a fix of the same pattern was confirmed
// before.
type RecommendationCreated struct {
	PackRef
	Kind              RecKind    `json:"kind"`
	SinceFirstSetup   SinceSetup `json:"sinceFirstSetup"`
	AfterConfirmedFix bool       `json:"afterConfirmedFix"`
	RecID             RecID      `json:"recId,omitempty"`
}

// RecommendationChecked is a refresh confirming or reopening a fix in
// progress.
type RecommendationChecked struct {
	Outcome CheckOutcome `json:"outcome"`
	PackRef
	Kind            RecKind    `json:"kind"`
	Signal          RecSignal  `json:"signal"`
	DaysSinceFix    Age        `json:"daysSinceFix"`
	SinceFirstSetup SinceSetup `json:"sinceFirstSetup"`
	FirstConfirmed  bool       `json:"firstConfirmed"`
	RecID           RecID      `json:"recId,omitempty"`
}

// RecommendationMeasured is sent on every refresh for 90 days after a fix. It
// reports counts and judges nothing.
type RecommendationMeasured struct {
	RecID     RecID     `json:"recId,omitempty"`
	Status    RecStatus `json:"status"`
	Confirmed bool      `json:"confirmed"`
	PackRef
	Kind              RecKind    `json:"kind"`
	Signal            RecSignal  `json:"signal"`
	DaysInStatus      int        `json:"daysInStatus"`
	OccurrencesSince  int        `json:"occurrencesSince"`
	SessionsSince     int        `json:"sessionsSince"`
	OccurrencesBefore int        `json:"occurrencesBefore"`
	SessionsBefore    int        `json:"sessionsBefore"`
	FallsByPercent    int        `json:"fallsByPercent"`
	AfterSessions     int        `json:"afterSessions"`
	SinceFirstSetup   SinceSetup `json:"sinceFirstSetup"`
}

// RecommendationsViewed is a person opening the list, never a background
// read.
type RecommendationsViewed struct {
	View            RecView    `json:"view"`
	OpenedBy        Opener     `json:"openedBy"`
	OpenCount       int        `json:"openCount"`
	Stale           bool       `json:"stale"`
	SinceFirstSetup SinceSetup `json:"sinceFirstSetup"`
}

// HintSeen leaves out a snooze from the hint: that is a
// RecommendationActioned with Via hint, so it is counted once.
type HintSeen struct {
	Outcome HintOutcome `json:"outcome"`
	PackRef
	By MatchBy `json:"by"`
}

type SetupFailed struct {
	Reason       SetupFailReason `json:"reason"`
	Step         SetupStep       `json:"step"`
	ClaudeFound  *bool           `json:"claudeFound,omitempty"`
	CodexFound   *bool           `json:"codexFound,omitempty"`
	CopilotFound *bool           `json:"copilotFound,omitempty"`
}

// ScheduleChanged is sent only when the schedule flips.
type ScheduleChanged struct {
	On  bool        `json:"on"`
	Via ScheduleVia `json:"via"`
}

// PackChanged carries the kind of pack and counts, never an id or repository.
type PackChanged struct {
	Action PackAction `json:"action"`
	Pack   PackKind   `json:"pack,omitempty"`
	Count  int        `json:"count"`
	Failed int        `json:"failed"`
}

// TurnedOff is sent before the setting that stops telemetry is saved.
type TurnedOff struct{}

func (SetupCompleted) Name() string  { return "dram-setup-completed" }
func (SetupFailed) Name() string     { return "dram-setup-failed" }
func (ScheduleChanged) Name() string { return "dram-schedule-changed" }
func (PackChanged) Name() string     { return "dram-pack-changed" }
func (TurnedOff) Name() string       { return "dram-telemetry-turned-off" }
func (RunCompleted) Name() string    { return "dram-run-completed" }
func (ReportViewed) Name() string    { return "dram-report-viewed" }
func (LoggedIn) Name() string        { return "dram-login" }
func (EvidenceViewed) Name() string  { return "dram-evidence-viewed" }
func (RecommendationActioned) Name() string {
	return "dram-recommendation-actioned"
}
func (RecommendationCreated) Name() string { return "dram-recommendation-created" }
func (RecommendationChecked) Name() string { return "dram-recommendation-checked" }
func (RecommendationMeasured) Name() string {
	return "dram-recommendation-measured"
}
func (RecommendationsViewed) Name() string { return "dram-recommendations-viewed" }
func (HintSeen) Name() string              { return "dram-hint" }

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

// ErrorClass is what stopped a run, or its refresh, without its message.
type ErrorClass string

const (
	ErrorNone             ErrorClass = "none"
	ErrorLockHeld         ErrorClass = "lock-held"
	ErrorAgentUnavailable ErrorClass = "agent-unavailable"
	ErrorAgentFailed      ErrorClass = "agent-failed"
	ErrorAgentLimit       ErrorClass = "agent-limit"
	ErrorBudget           ErrorClass = "budget"
	// ErrorNoModel is every call skipped for want of a model or a price.
	ErrorNoModel     ErrorClass = "no-model"
	ErrorSettings    ErrorClass = "settings"
	ErrorPacks       ErrorClass = "packs"
	ErrorStorage     ErrorClass = "storage"
	ErrorInterrupted ErrorClass = "interrupted"
	ErrorTimeLimit   ErrorClass = "time-limit"
	ErrorOther       ErrorClass = "other"
)

type ReportFormat string

const (
	FormatTerminal ReportFormat = "terminal"
	FormatJSON     ReportFormat = "json"
	FormatPlugin   ReportFormat = "plugin"
)

type LoginMethod string

const (
	LoginBrowser LoginMethod = "browser"
	LoginDevice  LoginMethod = "device"
)

// Client is the program that ran dram, from EnvClient.
type Client string

const (
	ClientCLI        Client = "cli"
	ClientClaudeCode Client = "claude-code"
	ClientOther      Client = "other"
)

// ClientOf is other for a wrapper not named here, so it is not counted as the
// CLI.
func ClientOf(v string) Client {
	switch c := Client(strings.ToLower(strings.TrimSpace(v))); c {
	case "", ClientCLI:
		return ClientCLI
	case ClientClaudeCode:
		return c
	}
	return ClientOther
}

type RecAction string

const (
	RecFix     RecAction = "fix"
	RecSend    RecAction = "send"
	RecDone    RecAction = "done"
	RecSnooze  RecAction = "snooze"
	RecDismiss RecAction = "dismiss"
	RecRestore RecAction = "restore"
	// RecCancel reopens a fix in progress, such as a prompt never sent.
	RecCancel RecAction = "cancel"
)

// Applies is whether the action starts, sends or completes a fix.
func (a RecAction) Applies() bool { return a == RecFix || a == RecSend || a == RecDone }

// RecView is where the action was taken. The plugin's actions run commands,
// so they read command with client claude-code.
type RecView string

const (
	ViewCommand RecView = "command"
	ViewBrowser RecView = "browser"
	ViewPlugin  RecView = "plugin"
)

type RecVia string

const (
	ViaList RecVia = "list"
	ViaHint RecVia = "hint"
)

type Opener string

const (
	OpenedByPerson Opener = "person"
	OpenedByAgent  Opener = "agent"
	OpenedByHint   Opener = "hint"
	OpenedByRun    Opener = "run"
)

type HintOutcome string

const (
	HintShown  HintOutcome = "shown"
	HintOpened HintOutcome = "opened"
	HintHidden HintOutcome = "hidden"
)

// Known reports whether o is an outcome recs hinted records.
func (o HintOutcome) Known() bool {
	switch o {
	case HintShown, HintOpened, HintHidden:
		return true
	}
	return false
}

type MatchBy string

const (
	MatchBySignal   MatchBy = "signal"
	MatchByKeywords MatchBy = "keywords"
	MatchByUnknown  MatchBy = "unknown"
)

func MatchByOf(by string) MatchBy {
	switch b := MatchBy(by); b {
	case MatchBySignal, MatchByKeywords:
		return b
	}
	return MatchByUnknown
}

type RecStatus string

const (
	RecOpen       RecStatus = "open"
	RecInProgress RecStatus = "in-progress"
	RecFixed      RecStatus = "fixed"
	RecSnoozed    RecStatus = "snoozed"
	RecDismissed  RecStatus = "dismissed"
	RecOther      RecStatus = "other"
)

type SinceSetup string

const (
	SinceUnknown    SinceSetup = "unknown"
	SinceUnder1h    SinceSetup = "under-1h"
	SinceUnder4h    SinceSetup = "under-4h"
	SinceUnder1d    SinceSetup = "under-1d"
	SinceUnder3d    SinceSetup = "under-3d"
	SinceUnder7d    SinceSetup = "under-7d"
	SinceUnder14d   SinceSetup = "under-14d"
	SinceUnder30d   SinceSetup = "under-30d"
	SinceAtLeast30d SinceSetup = "at-least-30d"
)

// SinceSetupOf is unknown when no setup was recorded.
func SinceSetupOf(first *time.Time, now time.Time) SinceSetup {
	if first == nil {
		return SinceUnknown
	}
	const day = 24 * time.Hour
	switch d := now.Sub(*first); {
	case d < time.Hour:
		return SinceUnder1h
	case d < 4*time.Hour:
		return SinceUnder4h
	case d < day:
		return SinceUnder1d
	case d < 3*day:
		return SinceUnder3d
	case d < 7*day:
		return SinceUnder7d
	case d < 14*day:
		return SinceUnder14d
	case d < 30*day:
		return SinceUnder30d
	}
	return SinceAtLeast30d
}

// SinceSetupBefore is for an install known only to be set up before bound:
// only the open-ended bucket can be told from that.
func SinceSetupBefore(bound time.Time, now time.Time) SinceSetup {
	if SinceSetupOf(&bound, now) == SinceAtLeast30d {
		return SinceAtLeast30d
	}
	return SinceUnknown
}

type PackKind string

const (
	PackBuiltin   PackKind = "builtin"
	PackInstalled PackKind = "installed"
	PackPinned    PackKind = "pinned"
	PackLocal     PackKind = "local"
	PackUnknown   PackKind = "unknown"
)

func PackKindOf(kind string) PackKind {
	switch k := PackKind(kind); k {
	case PackBuiltin, PackInstalled, PackPinned, PackLocal:
		return k
	}
	return PackUnknown
}

// PatternID is a pattern's id, such as infracost/recommend.
type PatternID string

// PackID is a pack's id, such as infracost/recommend. It is sent for every
// pack, including ones a person added.
type PackID string

// PackVersion is a pack's version, such as 0.1.0.
type PackVersion string

// PackUsed is a pack a run used, as id@version.
type PackUsed string

// PackRef names the pack and pattern behind a recommendation.
type PackRef struct {
	Pack        PackKind    `json:"pack"`
	PackID      PackID      `json:"packId,omitempty"`
	PackVersion PackVersion `json:"packVersion,omitempty"`
	PatternID   PatternID   `json:"patternId,omitempty"`
}

// RecKind is a recommendation's tag. A tag an added pack names is other.
type RecKind string

const (
	KindScript       RecKind = "script"
	KindSkill        RecKind = "skill"
	KindConfig       RecKind = "config"
	KindInstructions RecKind = "instructions"
	KindModel        RecKind = "model"
	KindNone         RecKind = "none"
	KindOther        RecKind = "other"
)

func RecKindOf(tag string) RecKind {
	switch k := RecKind(tag); k {
	case KindScript, KindSkill, KindConfig, KindInstructions, KindModel:
		return k
	case "":
		return KindNone
	}
	return KindOther
}

type CheckOutcome string

const (
	CheckConfirmed CheckOutcome = "confirmed"
	CheckReopened  CheckOutcome = "reopened"
)

// RecSignal names match the propose block's signal types.
type RecSignal string

const (
	SignalNone                 RecSignal = "none"
	SignalSkill                RecSignal = "skill"
	SignalTool                 RecSignal = "tool"
	SignalShell                RecSignal = "shell"
	SignalToolError            RecSignal = "tool-error"
	SignalDeclined             RecSignal = "declined"
	SignalBackgroundUnseen     RecSignal = "background-unseen"
	SignalFollowUpChangesFiles RecSignal = "followup-changes-files"
	SignalModel                RecSignal = "model"
	SignalModelSwitch          RecSignal = "model-switch"
	SignalContext              RecSignal = "context"
	SignalCompaction           RecSignal = "compaction"
	SignalCacheRebuild         RecSignal = "cache-rebuild"
	SignalJob                  RecSignal = "job"
	SignalProject              RecSignal = "project"
	SignalShortPrompt          RecSignal = "short-prompt"
	SignalCommandOnly          RecSignal = "command-only"
	SignalRedo                 RecSignal = "redo"
	SignalOther                RecSignal = "other"
)

var recSignals = []RecSignal{
	SignalNone, SignalSkill, SignalTool, SignalShell, SignalToolError, SignalDeclined, SignalBackgroundUnseen,
	SignalFollowUpChangesFiles, SignalModel, SignalModelSwitch, SignalContext, SignalCompaction, SignalCacheRebuild,
	SignalJob, SignalProject, SignalShortPrompt, SignalCommandOnly, SignalRedo,
}

func RecSignalOf(typ string) RecSignal {
	if typ == "" {
		return SignalNone
	}
	for _, s := range recSignals {
		if string(s) == typ {
			return s
		}
	}
	return SignalOther
}

type Age string

const (
	AgeUnknown    Age = "unknown"
	AgeUnder1d    Age = "under-1d"
	AgeUnder3d    Age = "under-3d"
	AgeUnder7d    Age = "under-7d"
	AgeUnder14d   Age = "under-14d"
	AgeUnder30d   Age = "under-30d"
	AgeAtLeast30d Age = "at-least-30d"
)

func AgeOf(since *time.Time, now time.Time) Age {
	if since == nil || since.IsZero() {
		return AgeUnknown
	}
	const day = 24 * time.Hour
	switch d := now.Sub(*since); {
	case d < day:
		return AgeUnder1d
	case d < 3*day:
		return AgeUnder3d
	case d < 7*day:
		return AgeUnder7d
	case d < 14*day:
		return AgeUnder14d
	case d < 30*day:
		return AgeUnder30d
	}
	return AgeAtLeast30d
}

type SetupFailReason string

const (
	// SetupCancelled is an interrupt; a second one exits at once and sends
	// nothing.
	SetupCancelled      SetupFailReason = "cancelled"
	SetupNoHistory      SetupFailReason = "no-history"
	SetupAgentsBlocked  SetupFailReason = "agents-blocked"
	SetupLegacySettings SetupFailReason = "legacy-settings"
	SetupNotInteractive SetupFailReason = "not-interactive"
	SetupSettingsError  SetupFailReason = "settings-error"
	SetupOther          SetupFailReason = "other"
)

type SetupStep string

const (
	StepDetect  SetupStep = "detect"
	StepConfirm SetupStep = "confirm"
	StepApply   SetupStep = "apply"
)

type ScheduleVia string

const (
	ViaCommand ScheduleVia = "command"
	ViaSetup   ScheduleVia = "setup"
)

type PackAction string

const (
	PackInstall        PackAction = "install"
	PackUninstall      PackAction = "uninstall"
	PackUpdate         PackAction = "update"
	PackTrust          PackAction = "trust"
	PackRegistryAdd    PackAction = "registry-add"
	PackRegistryRemove PackAction = "registry-remove"
)

// InstallState is sent with every event. It holds no path or pack id.
type InstallState struct {
	SinceFirstSetup SinceSetup    `json:"sinceFirstSetup"`
	ScheduleOn      bool          `json:"scheduleOn"`
	PacksAdded      int           `json:"packsAdded"`
	PluginInstalled bool          `json:"pluginInstalled"`
	InstallMethod   InstallMethod `json:"installMethod"`
	InstallSource   InstallSource `json:"installSource"`
}

// InstallSource is where the person found Dram: a short lowercase name such
// as docs or site.
type InstallSource string

const (
	SourceUnknown InstallSource = "unknown"
	SourceOther   InstallSource = "other"
)

var sourcePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// InstallSourceOf is v as a source, other when it is not a short name, and
// empty when v is.
func InstallSourceOf(v string) InstallSource {
	v = strings.ToLower(strings.TrimSpace(v))
	switch {
	case v == "":
		return ""
	case sourcePattern.MatchString(v):
		return InstallSource(v)
	}
	return SourceOther
}

type InstallMethod string

const (
	InstallPlugin InstallMethod = "plugin"
	// InstallLocalBin is where the install script and schedule on put dram.
	InstallLocalBin InstallMethod = "local-bin"
	InstallGo       InstallMethod = "go"
	InstallCheckout InstallMethod = "checkout"
	InstallOther    InstallMethod = "other"
)
