package cmds

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"strings"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
)

func (g *globals) trackRun(r *store.Run, trigger analytics.DramRunCompletedTrigger, started time.Time, err error, o runOutcome) {
	o.recsOpen = g.openRecs()
	g.track(telemetry.Of(analytics.TrackDramRunCompleted, runCompletedEvent(r, trigger, time.Since(started), err, o)))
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
// maxPacks is the most packs a run's event lists.
const maxPacks = 20

func runCompletedEvent(r *store.Run, trigger analytics.DramRunCompletedTrigger, took time.Duration, err error, o runOutcome) analytics.DramRunCompletedProperties {
	u := o.usage
	e := analytics.DramRunCompletedProperties{
		Trigger: trigger, DurationSeconds: int(took.Seconds()), SessionCount: telemetry.SessionBucketOf(o.read.sessions),
		ModelCalls: &u.Calls, EstimatedCalls: &u.EstimatedCalls, InputTokens: telemetry.Ptr(int(u.Input)), OutputTokens: telemetry.Ptr(int(u.Output)),
		CachedTokens: telemetry.Ptr(int(u.CachedInput)), CacheWriteTokens: telemetry.Ptr(int(u.CacheWrite)), ChargedUsd: telemetry.Ptr(u.ChargedUSD.InexactFloat64()),
		RecsOpen: &o.recsOpen, AgentTokens: telemetry.Ptr(int(o.read.tokens)), WindowDays: &o.read.days,
	}
	if r != nil {
		e.SessionCount = telemetry.SessionBucketOf(r.Sessions)
		packs := make([]string, 0, min(len(r.Packs), maxPacks))
		for _, p := range r.Packs[:min(len(r.Packs), maxPacks)] {
			packs = append(packs, p.ID+"@"+p.Version)
		}
		if len(packs) > 0 {
			e.Packs = &packs
		}
	}
	byAgentOf(o).Fill(&e)
	stop, class := stopOf(err)
	var recsNew, dropped, skippedBudget, skippedLimit, failed int
	f := o.refresh
	if f != nil {
		recsNew, dropped = f.life.recsNew, f.life.dropped
		skippedBudget, skippedLimit, failed = f.calls.SkippedBudget, f.calls.SkippedLimit, f.calls.Failed
	}
	switch {
	case err != nil:
	case o.refreshErr != nil:
		stop, class = stopOf(o.refreshErr)
	case f != nil:
		stop, class = callsStop(f.calls)
	}
	e.StopReason, e.ErrorClass = stop, &class
	e.RecsNew, e.RecsNewDropped = &recsNew, &dropped
	e.CallsSkippedBudget, e.CallsSkippedLimit, e.CallsFailed = &skippedBudget, &skippedLimit, &failed
	e.NoModel = stop == analytics.DramRunCompletedStopReason_None && u.Calls == 0 && (f == nil || f.calls == propose.Outcomes{})
	return e
}

func byAgentOf(o runOutcome) telemetry.ByAgent {
	b := telemetry.ByAgent{}
	for a, u := range o.byAgent {
		b.Add(telemetry.AgentNameOf(a), telemetry.AgentUsage{
			ModelCalls: u.Calls, EstimatedCalls: u.EstimatedCalls, InputTokens: int(u.Input), OutputTokens: int(u.Output),
			CachedTokens: int(u.CachedInput), CacheWriteTokens: int(u.CacheWrite), ChargedUSD: u.ChargedUSD.InexactFloat64(),
		})
	}
	for source, t := range o.read.bySource {
		b.Add(telemetry.AgentNameOf(source), telemetry.AgentUsage{AgentTokens: int(t)})
	}
	return b
}

func stopOf(err error) (analytics.DramRunCompletedStopReason, analytics.DramRunCompletedErrorClass) {
	switch c := errorClassOf(err); c {
	case analytics.DramRunCompletedErrorClass_None:
		return analytics.DramRunCompletedStopReason_None, c
	case analytics.DramRunCompletedErrorClass_Interrupted:
		return analytics.DramRunCompletedStopReason_Interrupted, c
	case analytics.DramRunCompletedErrorClass_TimeLimit:
		return analytics.DramRunCompletedStopReason_TimeLimit, c
	case analytics.DramRunCompletedErrorClass_AgentLimit:
		return analytics.DramRunCompletedStopReason_AgentLimit, c
	case analytics.DramRunCompletedErrorClass_Budget:
		return analytics.DramRunCompletedStopReason_BudgetLimit, c
	default:
		return analytics.DramRunCompletedStopReason_Error, c
	}
}

// callsStop is why a refresh that returned no error proposed nothing. One
// done call, or none to send, is no stop.
func callsStop(o propose.Outcomes) (analytics.DramRunCompletedStopReason, analytics.DramRunCompletedErrorClass) {
	switch {
	case o.Done > 0:
	case o.SkippedBudget > 0 && o.SkippedBudget >= o.SkippedLimit:
		return analytics.DramRunCompletedStopReason_BudgetLimit, analytics.DramRunCompletedErrorClass_Budget
	case o.SkippedLimit > 0:
		return analytics.DramRunCompletedStopReason_AgentLimit, analytics.DramRunCompletedErrorClass_AgentLimit
	case o.Failed > 0:
		return analytics.DramRunCompletedStopReason_Error, analytics.DramRunCompletedErrorClass_AgentFailed
	case o.SkippedUnavailable > 0:
		return analytics.DramRunCompletedStopReason_Error, analytics.DramRunCompletedErrorClass_AgentUnavailable
	case o.SkippedOther > 0:
		return analytics.DramRunCompletedStopReason_Error, analytics.DramRunCompletedErrorClass_NoModel
	}
	return analytics.DramRunCompletedStopReason_None, analytics.DramRunCompletedErrorClass_None
}

// classedError marks an error with what failed, where its type alone does not
// say.
type classedError struct {
	class analytics.DramRunCompletedErrorClass
	err   error
}

func (e *classedError) Error() string { return e.err.Error() }
func (e *classedError) Unwrap() error { return e.err }

func classed(class analytics.DramRunCompletedErrorClass, err error) error {
	if err == nil {
		return nil
	}
	return &classedError{class, err}
}

func errorClassOf(err error) analytics.DramRunCompletedErrorClass {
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
		return analytics.DramRunCompletedErrorClass_None
	case errors.As(err, &interrupted), errors.Is(err, context.Canceled):
		return analytics.DramRunCompletedErrorClass_Interrupted
	case errors.Is(err, context.DeadlineExceeded):
		return analytics.DramRunCompletedErrorClass_TimeLimit
	case errors.Is(err, fsutil.ErrHeld):
		return analytics.DramRunCompletedErrorClass_LockHeld
	case errors.As(err, &limit):
		return analytics.DramRunCompletedErrorClass_AgentLimit
	case errors.Is(err, agent.ErrUnavailable), errors.As(err, &preflight), errors.As(err, &missing):
		return analytics.DramRunCompletedErrorClass_AgentUnavailable
	case errors.As(err, &marked):
		return marked.class
	case errors.As(err, &legacy):
		return analytics.DramRunCompletedErrorClass_Settings
	case errors.As(err, &path):
		return analytics.DramRunCompletedErrorClass_Storage
	}
	return analytics.DramRunCompletedErrorClass_Other
}

// recVia is where a status change came from.
type recVia struct {
	view analytics.DramRecommendationActionedView
	send bool
	from analytics.DramRecommendationActionedVia
}

// recActioned describes a status change from v's status to want. A note's
// text is never sent.
func recActioned(v propose.Rec, want string, withNote bool, via recVia) analytics.DramRecommendationActionedProperties {
	i := v.Recommendation
	signal := ""
	if v.Signal != nil {
		signal = v.Signal.Type
	}
	e := analytics.DramRecommendationActionedProperties{
		View: via.view, FromStatus: recStatusOf[analytics.DramRecommendationActionedFromStatus](v.Status), WithNote: withNote,
		SinceFirstSetup: analytics.DramRecommendationActionedSinceFirstSetup_Unknown,
		Kind:            telemetry.RecKindOf[analytics.DramRecommendationActionedKind](v.Tag),
		Age:             analytics.DramRecommendationActionedAge_Unknown,
		Via:             cmp.Or(via.from, analytics.DramRecommendationActionedVia_List),
		Pack:            telemetry.PackKindOf[analytics.DramRecommendationActionedPack](i.PackKind),
		PackId:          telemetry.Opt(i.PackID), PackVersion: telemetry.Opt(i.PackVersion), PatternId: telemetry.Opt(i.PatternID),
		Signal: telemetry.RecSignalOf[analytics.DramRecommendationActionedSignal](signal),
	}
	switch want {
	case status.InProgress:
		e.Action = analytics.DramRecommendationActionedAction_Fix
		if via.send {
			e.Action = analytics.DramRecommendationActionedAction_Send
		}
	case status.Fixed:
		e.Action = analytics.DramRecommendationActionedAction_Done
	case status.Snoozed:
		e.Action = analytics.DramRecommendationActionedAction_Snooze
	case status.Dismissed:
		e.Action = analytics.DramRecommendationActionedAction_Dismiss
	case status.Open:
		e.Action = analytics.DramRecommendationActionedAction_Restore
		if v.Status == status.InProgress {
			e.Action = analytics.DramRecommendationActionedAction_Cancel
		}
	}
	return e
}

func (g *globals) trackRecsViewed(l propose.List, view analytics.DramRecommendationActionedView, by analytics.DramRecommendationsViewedOpenedBy) {
	open := 0
	for _, v := range l.Items {
		if v.Status == status.Open || v.Status == status.InProgress {
			open++
		}
	}
	g.track(telemetry.Of(analytics.TrackDramRecommendationsViewed, analytics.DramRecommendationsViewedProperties{
		View: analytics.DramRecommendationsViewedView(view), OpenedBy: by, OpenCount: open, Stale: l.Stale,
		SinceFirstSetup: analytics.DramRecommendationsViewedSinceFirstSetup(sinceFirstSetup(g.state, time.Now())),
	}))
}

// telemetryOn is whether events are sent now. State only telemetry needs is
// written while it is on.
func telemetryOn(state string) bool {
	s, err := config.LoadSettings(state)
	return err == nil && telemetryConsent(s).Mode == telemetry.On
}

// recIDOf is empty while telemetry is off, so the salt is never written then.
func recIDOf(state, key string) string {
	if !telemetryOn(state) {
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
func improvementMarks(state string, a analytics.DramRecommendationActionedAction, now time.Time) (telemetry.SinceSetup, bool) {
	since := sinceFirstSetup(state, now)
	if a != analytics.DramRecommendationActionedAction_Fix && a != analytics.DramRecommendationActionedAction_Send && a != analytics.DramRecommendationActionedAction_Done {
		return since, false
	}
	first, err := telemetry.MarkImprovement(state, now)
	return since, err == nil && first
}

func (g *globals) setupDone(agents []agent.Presence, scheduled bool) {
	g.track(telemetry.Of(analytics.TrackDramSetupCompleted, setupCompleted(agents, scheduled)))
}

// markFirstSetup records the first setup once, when setup saves the settings.
// An install with no recorded setup uses its oldest saved run: as the time
// itself while no run has been pruned, else as a bound.
func markFirstSetup(state string) {
	_ = telemetry.MarkSource(state, telemetry.InstallSourceOf(os.Getenv(telemetry.EnvSource)))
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

func recStatusOf[T telemetry.Enum](s string) T {
	switch s {
	case status.Open:
		return "open"
	case status.InProgress:
		return "in-progress"
	case status.Fixed:
		return "fixed"
	case status.Snoozed:
		return "snoozed"
	case status.Dismissed:
		return "dismissed"
	}
	return "other"
}

type setupAttempt struct {
	step      analytics.DramSetupFailedStep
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
	reason analytics.DramSetupFailedReason
	step   analytics.DramSetupFailedStep
	err    error
}

func (e *setupError) Error() string { return e.err.Error() }
func (e *setupError) Unwrap() error { return e.err }

func setupFailure(reason analytics.DramSetupFailedReason, err error) error {
	if err == nil {
		return nil
	}
	return &setupError{reason: reason, err: err}
}

// setupFailed is the one place setup failures are sent from.
func setupFailed(err error, a *setupAttempt) analytics.DramSetupFailedProperties {
	e := analytics.DramSetupFailedProperties{Reason: analytics.DramSetupFailedReason_Other, Step: a.step}
	var known *setupError
	var legacy *config.LegacyError
	switch {
	case a.interrupted, errors.Is(err, errSetupCancelled), errors.Is(err, context.Canceled):
		e.Reason = analytics.DramSetupFailedReason_Cancelled
	case errors.As(err, &known):
		e.Reason = known.reason
	case errors.As(err, &legacy):
		e.Reason = analytics.DramSetupFailedReason_LegacySettings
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
