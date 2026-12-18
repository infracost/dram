package cmds

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"math"
	"strings"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
)

func (g *globals) trackRun(r *store.Run, trigger telemetry.Trigger, started time.Time, err error, o runOutcome) {
	o.recsOpen = g.openRecs()
	g.track(runCompletedEvent(r, trigger, time.Since(started), err, o))
}

// openRecs is zero when the recommendations cannot be listed.
func (g *globals) openRecs() int {
	l, err := recsList(g)
	if err != nil {
		return 0
	}
	return l.Counts[status.Open] + l.Counts[status.InProgress]
}

// runOutcome is what a run's event says beyond the saved run and its error.
type runOutcome struct {
	read       historyRead
	usage      collected.RunUsage
	byAgent    map[string]collected.RunUsage
	refresh    *refreshOutcome
	refreshErr error
	recsOpen   int
}

// historyRead is the sessions a run read and the tokens the person's agents
// used in them.
type historyRead struct {
	sessions int
	tokens   int64
	days     int
	bySource map[string]int64
}

func readOf(r *collected.Report) historyRead {
	if r == nil || r.Activity == nil {
		return historyRead{}
	}
	a := r.Activity
	out := historyRead{sessions: len(a.Sessions), bySource: map[string]int64{}}
	for _, s := range a.Sessions {
		if t := s.Tokens.TotalTokens; t != nil {
			out.tokens += *t
			out.bySource[s.Meta.Source] += *t
		}
	}
	if span := a.Window.End.Sub(a.Window.Start); span > 0 {
		out.days = int(math.Ceil(span.Hours() / 24))
	}
	return out
}

// runCompletedEvent describes a finished run in buckets, with what the model
// calls this command made used.
func runCompletedEvent(r *store.Run, trigger telemetry.Trigger, took time.Duration, err error, o runOutcome) telemetry.RunCompleted {
	u := o.usage
	e := telemetry.RunCompleted{
		Trigger: trigger, DurationSeconds: int64(took.Seconds()), SessionCount: telemetry.SessionBucketOf(o.read.sessions),
		ModelCalls: u.Calls, EstimatedCalls: u.EstimatedCalls, InputTokens: u.Input, OutputTokens: u.Output,
		CachedTokens: u.CachedInput, CacheWriteTokens: u.CacheWrite, ChargedUSD: u.ChargedUSD.InexactFloat64(),
		RecsOpen: o.recsOpen, AgentTokens: o.read.tokens, WindowDays: o.read.days,
	}
	if r != nil {
		e.SessionCount = telemetry.SessionBucketOf(r.Sessions)
	}
	e.Agents = byAgentOf(o)
	e.StopReason, e.ErrorClass = stopOf(err)
	f := o.refresh
	if f != nil {
		e.RecsNew, e.RecsNewDropped = f.life.recsNew, f.life.dropped
		e.CallsSkippedBudget, e.CallsSkippedLimit, e.CallsFailed = f.calls.SkippedBudget, f.calls.SkippedLimit, f.calls.Failed
	}
	switch {
	case err != nil:
	case o.refreshErr != nil:
		e.StopReason, e.ErrorClass = stopOf(o.refreshErr)
	case f != nil:
		e.StopReason, e.ErrorClass = callsStop(f.calls)
	}
	e.NoModel = e.StopReason == telemetry.StopNone && u.Calls == 0 && (f == nil || f.calls == propose.Outcomes{})
	return e
}

func byAgentOf(o runOutcome) telemetry.ByAgent {
	b := telemetry.ByAgent{}
	for a, u := range o.byAgent {
		b.Add(telemetry.AgentNameOf(a), telemetry.AgentUsage{
			ModelCalls: u.Calls, EstimatedCalls: u.EstimatedCalls, InputTokens: u.Input, OutputTokens: u.Output,
			CachedTokens: u.CachedInput, CacheWriteTokens: u.CacheWrite, ChargedUSD: u.ChargedUSD.InexactFloat64(),
		})
	}
	for source, t := range o.read.bySource {
		b.Add(telemetry.AgentNameOf(source), telemetry.AgentUsage{AgentTokens: t})
	}
	return b
}

func stopOf(err error) (telemetry.StopReason, telemetry.ErrorClass) {
	switch c := errorClassOf(err); c {
	case telemetry.ErrorNone:
		return telemetry.StopNone, c
	case telemetry.ErrorInterrupted:
		return telemetry.StopInterrupted, c
	case telemetry.ErrorTimeLimit:
		return telemetry.StopTimeLimit, c
	case telemetry.ErrorAgentLimit:
		return telemetry.StopAgentLimit, c
	case telemetry.ErrorBudget:
		return telemetry.StopBudgetLimit, c
	default:
		return telemetry.StopError, c
	}
}

// callsStop is why a refresh that returned no error proposed nothing. One
// done call, or none to send, is no stop.
func callsStop(o propose.Outcomes) (telemetry.StopReason, telemetry.ErrorClass) {
	switch {
	case o.Done > 0:
	case o.SkippedBudget > 0 && o.SkippedBudget >= o.SkippedLimit:
		return telemetry.StopBudgetLimit, telemetry.ErrorBudget
	case o.SkippedLimit > 0:
		return telemetry.StopAgentLimit, telemetry.ErrorAgentLimit
	case o.Failed > 0:
		return telemetry.StopError, telemetry.ErrorAgentFailed
	case o.SkippedUnavailable > 0:
		return telemetry.StopError, telemetry.ErrorAgentUnavailable
	case o.SkippedOther > 0:
		return telemetry.StopError, telemetry.ErrorNoModel
	}
	return telemetry.StopNone, telemetry.ErrorNone
}

// classedError marks an error with what failed, where its type alone does not
// say.
type classedError struct {
	class telemetry.ErrorClass
	err   error
}

func (e *classedError) Error() string { return e.err.Error() }
func (e *classedError) Unwrap() error { return e.err }

func classed(class telemetry.ErrorClass, err error) error {
	if err == nil {
		return nil
	}
	return &classedError{class, err}
}

func errorClassOf(err error) telemetry.ErrorClass {
	var (
		interrupted *InterruptedError
		limit       *agent.LimitError
		preflight   *agent.PreflightError
		missing     *agent.MissingCapabilityError
		marked      *classedError
		legacy      *config.LegacyError
		path        *fs.PathError
	)
	switch {
	case err == nil:
		return telemetry.ErrorNone
	case errors.As(err, &interrupted), errors.Is(err, context.Canceled):
		return telemetry.ErrorInterrupted
	case errors.Is(err, context.DeadlineExceeded):
		return telemetry.ErrorTimeLimit
	case errors.Is(err, fsutil.ErrHeld):
		return telemetry.ErrorLockHeld
	case errors.As(err, &limit):
		return telemetry.ErrorAgentLimit
	case errors.Is(err, agent.ErrUnavailable), errors.As(err, &preflight), errors.As(err, &missing):
		return telemetry.ErrorAgentUnavailable
	case errors.As(err, &marked):
		return marked.class
	case errors.As(err, &legacy):
		return telemetry.ErrorSettings
	case errors.As(err, &path):
		return telemetry.ErrorStorage
	}
	return telemetry.ErrorOther
}

// recVia is where a status change came from.
type recVia struct {
	view telemetry.RecView
	send bool
	from telemetry.RecVia
}

// recActioned describes a status change from v's status to want. A note's
// text is never sent.
func recActioned(v propose.Rec, want string, withNote bool, via recVia) telemetry.RecommendationActioned {
	e := telemetry.RecommendationActioned{
		View: via.view, FromStatus: recStatusOf(v.Status), WithNote: withNote,
		SinceFirstSetup: telemetry.SinceUnknown, Kind: telemetry.RecKindOf(v.Tag), Age: telemetry.AgeUnknown,
		Via: cmp.Or(via.from, telemetry.ViaList),
	}
	e.Pack, e.PatternID = packOf(v)
	e.Signal = telemetry.SignalNone
	if v.Signal != nil {
		e.Signal = telemetry.RecSignalOf(v.Signal.Type)
	}
	switch want {
	case status.InProgress:
		e.Action = telemetry.RecFix
		if via.send {
			e.Action = telemetry.RecSend
		}
	case status.Fixed:
		e.Action = telemetry.RecDone
	case status.Snoozed:
		e.Action = telemetry.RecSnooze
	case status.Dismissed:
		e.Action = telemetry.RecDismiss
	case status.Open:
		e.Action = telemetry.RecRestore
		if v.Status == status.InProgress {
			e.Action = telemetry.RecCancel
		}
	}
	return e
}

// packOf is v's pack kind, and its pattern id for a built-in pack only.
func packOf(v propose.Rec) (telemetry.PackKind, telemetry.PatternID) {
	return telemetry.PackKindOf(v.PackKind), builtinPattern(v.Recommendation)
}

func (g *globals) trackRecsViewed(l propose.List, view telemetry.RecView, by telemetry.Opener) {
	open := 0
	for _, v := range l.Items {
		if v.Status == status.Open || v.Status == status.InProgress {
			open++
		}
	}
	g.track(telemetry.RecommendationsViewed{
		View: view, OpenedBy: by, OpenCount: open, Stale: l.Stale,
		SinceFirstSetup: sinceFirstSetup(g.state, time.Now()),
	})
}

// recIDOf is empty while telemetry is off, so the salt is never written then.
func recIDOf(state, key string) telemetry.RecID {
	s, err := config.LoadSettings(state)
	if err != nil || telemetryConsent(s).Mode != telemetry.On {
		return ""
	}
	return telemetry.RecIDOf(state, key)
}

// sinceFirstSetup falls back to the oldest saved run for an install with no
// recorded setup, without writing anything.
func sinceFirstSetup(state string, now time.Time) telemetry.SinceSetup {
	m := telemetry.ReadMilestones(state)
	switch {
	case m.FirstSetupAt != nil:
		return telemetry.SinceSetupOf(m.FirstSetupAt, now)
	case m.SetupBefore != nil:
		return telemetry.SinceSetupBefore(*m.SetupBefore, now)
	}
	oldest, first := oldestRun(state)
	switch {
	case oldest.IsZero():
		return telemetry.SinceUnknown
	case first:
		return telemetry.SinceSetupOf(&oldest, now)
	}
	return telemetry.SinceSetupBefore(oldest, now)
}

// improvementMarks is the time since first setup, and whether an applying
// action is the install's first.
func improvementMarks(state string, a telemetry.RecAction, now time.Time) (telemetry.SinceSetup, bool) {
	since := sinceFirstSetup(state, now)
	if !a.Applies() {
		return since, false
	}
	first, err := telemetry.MarkImprovement(state, now)
	return since, err == nil && first
}

func (g *globals) setupDone(agents []agent.Presence, scheduled bool) {
	g.track(setupCompleted(agents, scheduled))
}

// markFirstSetup records the first setup once, when setup saves the settings.
// An install with no recorded setup uses its oldest saved run: as the time
// itself while no run has been pruned, else as a bound.
func markFirstSetup(state string) {
	oldest, first := oldestRun(state)
	if !oldest.IsZero() && !first {
		_ = telemetry.MarkSetupBefore(state, oldest)
		return
	}
	_ = telemetry.MarkSetup(state, time.Now(), oldest)
}

// oldestRun is when the oldest saved run started, and whether no run has been
// pruned yet.
func oldestRun(state string) (at time.Time, first bool) {
	ids, err := store.IDs(state)
	if err != nil || len(ids) == 0 {
		return time.Time{}, false
	}
	stamp, _, _ := strings.Cut(ids[0], "-")
	at, err = time.Parse("20060102T150405Z", stamp)
	if err != nil {
		return time.Time{}, false
	}
	return at, len(ids) < store.Keep
}

func recStatusOf(s string) telemetry.RecStatus {
	switch s {
	case status.Open:
		return telemetry.RecOpen
	case status.InProgress:
		return telemetry.RecInProgress
	case status.Fixed:
		return telemetry.RecFixed
	case status.Snoozed:
		return telemetry.RecSnoozed
	case status.Dismissed:
		return telemetry.RecDismissed
	}
	return telemetry.RecOther
}

type setupAttempt struct {
	step      telemetry.SetupStep
	agents    []agent.Presence
	looked    bool
	completed bool
	// interrupted keeps a step cut short by an interrupt from reading as
	// another failure.
	interrupted bool
}

func (a *setupAttempt) detected(agents []agent.Presence) {
	a.agents, a.looked = agents, true
}

// done records a completed setup, which is never also sent as failed.
func (a *setupAttempt) done(g *globals, agents []agent.Presence, scheduled bool) {
	a.completed = true
	g.setupDone(agents, scheduled)
}

// setupError is a setup error that knows why setup stopped.
type setupError struct {
	reason telemetry.SetupFailReason
	step   telemetry.SetupStep
	err    error
}

func (e *setupError) Error() string { return e.err.Error() }
func (e *setupError) Unwrap() error { return e.err }

func setupFailure(reason telemetry.SetupFailReason, err error) error {
	if err == nil {
		return nil
	}
	return &setupError{reason: reason, err: err}
}

// setupFailed is the one place setup failures are sent from.
func setupFailed(err error, a *setupAttempt) telemetry.SetupFailed {
	e := telemetry.SetupFailed{Reason: telemetry.SetupOther, Step: a.step}
	var known *setupError
	var legacy *config.LegacyError
	switch {
	case a.interrupted, errors.Is(err, errSetupCancelled), errors.Is(err, context.Canceled):
		e.Reason = telemetry.SetupCancelled
	case errors.As(err, &known):
		e.Reason = known.reason
	case errors.As(err, &legacy):
		e.Reason = telemetry.SetupLegacySettings
	}
	if errors.As(err, &known) && known.step != "" {
		e.Step = known.step
	}
	if a.looked {
		found := setupCompleted(a.agents, false)
		e.ClaudeFound, e.CodexFound, e.CopilotFound = &found.ClaudeFound, &found.CodexFound, &found.CopilotFound
	}
	return e
}
