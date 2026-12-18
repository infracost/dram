package cmds

import (
	"maps"
	"slices"
	"strings"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
)

// maxCreated is the most created events one refresh sends; the run's event
// counts the rest.
const maxCreated = 50

// recLife is what a refresh did to each recommendation, worked out from the
// state before and after it, so the propose block knows nothing of telemetry.
type recLife struct {
	events  []telemetry.Event
	recsNew int
	dropped int
}

func recLifeOf(state string, before, after *propose.Candidates, was status.Statuses, now time.Time) recLife {
	cfgs, err := recsConfigs(state)
	if err != nil {
		return recLife{}
	}
	is, err := status.Load(state)
	if err != nil {
		return recLife{}
	}
	l, err := listWith(state, cfgs)
	if err != nil {
		return recLife{}
	}
	since := sinceFirstSetup(state, now)
	found := newRecs(before, after, l)
	keys := make([]string, 0, len(found))
	for _, v := range found {
		keys = append(keys, status.Key(v.Recommendation))
	}
	live := map[string]bool{}
	for _, x := range after.Items {
		live[status.Key(x.Item)] = true
	}
	_ = telemetry.RecordSeen(state, now, keys, func(key string) bool {
		_, acted := is[key]
		return acted || live[key]
	})
	out := recLife{recsNew: len(found), dropped: max(len(found)-maxCreated, 0)}
	for _, v := range found[:min(len(found), maxCreated)] {
		out.events = append(out.events, telemetry.Of(analytics.TrackDramRecommendationCreated, createdEvent(state, v, is, since)))
	}
	for _, f := range checkedFixes(was, is) {
		e := checkedEvent(state, f, cfgs, since, now)
		if e.Outcome == analytics.DramRecommendationCheckedOutcome_Confirmed && telemetryOn(state) {
			e.FirstConfirmed, _ = telemetry.MarkConfirmed(state, now)
		}
		out.events = append(out.events, telemetry.Of(analytics.TrackDramRecommendationChecked, e))
	}
	return out
}

// newRecs are the recommendations a refresh verified for the first time, in
// key order. One the person already acted on is not new.
func newRecs(before, after *propose.Candidates, l propose.List) []propose.Rec {
	had := map[string]bool{}
	for _, x := range before.Items {
		if x.Verified {
			had[status.Key(x.Item)] = true
		}
	}
	listed := map[string]propose.Rec{}
	for _, v := range l.Items {
		listed[status.Key(v.Recommendation)] = v
	}
	out := []propose.Rec{}
	for _, k := range slices.Sorted(maps.Keys(after.Items)) {
		x := after.Items[k]
		key := status.Key(x.Item)
		if !x.Verified || had[key] {
			continue
		}
		if v, ok := listed[key]; ok && v.Status == status.Open && v.At == nil {
			out = append(out, v)
		}
	}
	return out
}

type checkedFix struct {
	was     status.Entry
	outcome analytics.DramRecommendationCheckedOutcome
}

// checkedFixes are the fixes in progress that the refresh closed or reopened,
// in key order.
func checkedFixes(was, is status.Statuses) []checkedFix {
	out := []checkedFix{}
	for _, k := range slices.Sorted(maps.Keys(is)) {
		b, ok := was[k]
		if !ok || b.Status != status.InProgress {
			continue
		}
		switch e := is[k]; {
		case propose.Confirmed(e):
			out = append(out, checkedFix{b, analytics.DramRecommendationCheckedOutcome_Confirmed})
		case e.Status == status.Open && strings.HasPrefix(e.Note, propose.NoteNotFixed):
			out = append(out, checkedFix{b, analytics.DramRecommendationCheckedOutcome_Reopened})
		}
	}
	return out
}

func createdEvent(state string, v propose.Rec, is status.Statuses, since telemetry.SinceSetup) analytics.DramRecommendationCreatedProperties {
	i := v.Recommendation
	return analytics.DramRecommendationCreatedProperties{
		RecId:  telemetry.Opt(recIDOf(state, status.Key(i))),
		Pack:   telemetry.PackKindOf[analytics.DramRecommendationCreatedPack](i.PackKind),
		PackId: telemetry.Opt(i.PackID), PackVersion: telemetry.Opt(i.PackVersion), PatternId: telemetry.Opt(i.PatternID),
		Kind:            telemetry.RecKindOf[analytics.DramRecommendationCreatedKind](v.Tag),
		SinceFirstSetup: analytics.DramRecommendationCreatedSinceFirstSetup(since), AfterConfirmedFix: confirmedBefore(is, i),
	}
}

func checkedEvent(state string, f checkedFix, cfgs propose.Configs, since telemetry.SinceSetup, now time.Time) analytics.DramRecommendationCheckedProperties {
	i := f.was.Item
	signal := ""
	if i.Signal != nil {
		signal = i.Signal.Type
	}
	return analytics.DramRecommendationCheckedProperties{
		Outcome: f.outcome,
		Pack:    telemetry.PackKindOf[analytics.DramRecommendationCheckedPack](i.PackKind),
		PackId:  telemetry.Opt(i.PackID), PackVersion: telemetry.Opt(i.PackVersion), PatternId: telemetry.Opt(i.PatternID),
		Kind:            telemetry.RecKindOf[analytics.DramRecommendationCheckedKind](cfgs.Tag(i)),
		Signal:          telemetry.RecSignalOf[analytics.DramRecommendationCheckedSignal](signal),
		DaysSinceFix:    telemetry.AgeOf[analytics.DramRecommendationCheckedDaysSinceFix](&f.was.At, now),
		SinceFirstSetup: analytics.DramRecommendationCheckedSinceFirstSetup(since),
		RecId:           telemetry.Opt(recIDOf(state, status.Key(i))),
	}
}

// maxMeasured is the most measured events one refresh sends, newest first.
const maxMeasured = 50

// measuredEvents sends a fix that two patterns both judge once.
func measuredEvents(state string, found []propose.Measurement, now time.Time) []telemetry.Event {
	if len(found) == 0 {
		return nil
	}
	cfgs, err := recsConfigs(state)
	if err != nil {
		return nil
	}
	slices.SortStableFunc(found, func(a, b propose.Measurement) int { return b.Entry.At.Compare(a.Entry.At) })
	since := sinceFirstSetup(state, now)
	sent := map[string]bool{}
	out := []telemetry.Event{}
	for _, m := range found {
		if sent[m.Key] || len(out) == maxMeasured {
			continue
		}
		sent[m.Key] = true
		out = append(out, telemetry.Of(analytics.TrackDramRecommendationMeasured, measuredEvent(state, m, cfgs, since, now)))
	}
	return out
}

func measuredEvent(state string, m propose.Measurement, cfgs propose.Configs, since telemetry.SinceSetup, now time.Time) analytics.DramRecommendationMeasuredProperties {
	i := m.Entry.Item
	return analytics.DramRecommendationMeasuredProperties{
		RecId:     telemetry.Opt(recIDOf(state, m.Key)),
		Status:    recStatusOf[analytics.DramRecommendationMeasuredStatus](m.Entry.Status),
		Confirmed: propose.Confirmed(m.Entry),
		Pack:      telemetry.PackKindOf[analytics.DramRecommendationMeasuredPack](i.PackKind),
		PackId:    telemetry.Opt(i.PackID), PackVersion: telemetry.Opt(i.PackVersion), PatternId: telemetry.Opt(i.PatternID),
		Kind:             telemetry.RecKindOf[analytics.DramRecommendationMeasuredKind](cfgs.Tag(i)),
		Signal:           telemetry.RecSignalOf[analytics.DramRecommendationMeasuredSignal](i.Signal.Type),
		DaysInStatus:     int(now.Sub(m.Entry.At) / (24 * time.Hour)),
		OccurrencesSince: m.Occurrences, SessionsSince: m.Sessions,
		OccurrencesBefore: i.Rate.Occurrences, SessionsBefore: i.Rate.Sessions,
		FallsByPercent: m.Config.FallsByPercent, AfterSessions: m.Config.AfterSessions,
		SinceFirstSetup: analytics.DramRecommendationMeasuredSinceFirstSetup(since),
	}
}

func confirmedBefore(s status.Statuses, i store.Recommendation) bool {
	for _, e := range s {
		if propose.Confirmed(e) &&
			e.Item.PackID == i.PackID && e.Item.PatternID == i.PatternID && e.Item.AccountKey == i.AccountKey {
			return true
		}
	}
	return false
}
