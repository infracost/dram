package propose

import (
	"cmp"
	"slices"
	"time"

	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
)

// stale is how long open items are listed without a refresh.
const stale = 30 * 24 * time.Hour

// Rec is a recommendation with its status, and its kind as its tag reads:
// script, skill, config, instructions or model.
type Rec struct {
	store.Recommendation
	Tag    string     `json:"tag"`
	Status string     `json:"status"`
	At     *time.Time `json:"at,omitempty"`
	Note   string     `json:"note,omitempty"`
	// Restorable is whether the item can be restored: it is fixed, snoozed or
	// dismissed and the latest refresh, if not stale, still has it, or it is in progress, which
	// a cancelled fix leaves even once a refresh has dropped it.
	Restorable bool `json:"restorable"`
	// SnoozedUntil is when a snoozed item reads as open again.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
	// Caution is PackNote's sentence, sent so the plugin needn't word it.
	// Named apart from it, since a PackNote field would hide the method.
	Caution string `json:"pack_note,omitempty"`
}

// List is the recommendations to show: the latest refresh's, joined with
// what the person did, plus acted-on items later refreshes no longer find.
type List struct {
	RefreshedAt *time.Time `json:"refreshed_at"`
	// Stale is whether the last refresh is too old for its open items to
	// be listed, so a new one is needed.
	Stale  bool           `json:"stale"`
	Counts map[string]int `json:"counts"`
	Items  []Rec          `json:"items"`
	// Calls are how the last proposal call for each account went.
	Calls map[string]Call `json:"calls,omitempty"`
	// Problems are warning lines and Notes muted lines. An empty Problems is
	// sent, so a reader does not fall back to each call's own problem.
	Problems []string `json:"problems"`
	Notes    []string `json:"notes,omitempty"`
	// Reviewing is set while a review is in progress, so the
	// Claude Code plugin can say recommendations are on their way.
	Reviewing bool `json:"reviewing,omitempty"`
	// FirstReview is set with Reviewing while no review has ever finished:
	// the only one the plugin announces.
	FirstReview bool `json:"first_review,omitempty"`
}

// Listed joins a run's recommendations with the saved statuses. The run's
// wording and figures win over an older saved copy. A record carried forward
// from an earlier run drops off once the last propose call is more than 30
// days old; one this run produced is always listed. In progress comes first,
// then open, snoozed, fixed and dismissed; within each, the run's records in its
// order, then acted-on records it no longer has, latest action first.
func Listed(items []store.Recommendation, s status.Statuses, refreshedAt *time.Time, now time.Time, cfgs Configs) List {
	l := List{RefreshedAt: refreshedAt, Stale: refreshedAt != nil && now.Sub(*refreshedAt) > stale, Counts: map[string]int{}, Items: []Rec{}}
	seen := map[string]bool{}
	for _, i := range items {
		seen[status.Key(i)] = true
		// A code pattern is counted again every run, so its record is always
		// current. A model item is only as current as the call that proposed
		// it, whether this run made that call or carried it forward.
		fresh := i.ItemID == "" || refreshedAt != nil && !l.Stale
		if e, ok := s[status.Key(i)]; ok {
			// Restoring a closed item a stale list no longer lists as open would only make it vanish.
			restorable := e.Status == status.InProgress || (e.Status != status.Open && fresh)
			l.Items = append(l.Items, Rec{Recommendation: i, Status: e.Status, At: &e.At, Note: e.Note, Restorable: restorable})
		} else if fresh {
			l.Items = append(l.Items, Rec{Recommendation: i, Status: status.Open})
		}
	}
	rest := []Rec{}
	for id, e := range s {
		// An item reopened by confirmation is open only while refreshes
		// still find it.
		if !seen[id] && e.Status != status.Open {
			// Canceling a fix undoes the click, so the item lists as it would have: dropped.
			rest = append(rest, Rec{Recommendation: e.Item, Status: e.Status, At: &e.At, Note: e.Note, Restorable: e.Status == status.InProgress})
		}
	}
	slices.SortFunc(rest, func(a, b Rec) int { return cmp.Or(b.At.Compare(*a.At), cmp.Compare(a.ItemID, b.ItemID)) })
	l.Items = append(l.Items, rest...)
	slices.SortStableFunc(l.Items, func(a, b Rec) int {
		return cmp.Compare(slices.Index(status.Order, a.Status), slices.Index(status.Order, b.Status))
	})
	for i := range l.Items {
		l.Items[i].Tag = cfgs.Tag(l.Items[i].Recommendation)
		// The plugin reads this list; quoted prompts stay in the saved run.
		l.Items[i].Recommendation = l.Items[i].WithoutCases()
		l.Items[i].Caution = l.Items[i].PackNote()
		if l.Items[i].Status == status.Snoozed {
			until := l.Items[i].At.Add(status.SnoozeFor)
			l.Items[i].SnoozedUntil = &until
		}
	}
	for _, status := range status.Order {
		l.Counts[status] = 0
	}
	for _, v := range l.Items {
		l.Counts[v.Status]++
	}
	return l
}

// Find returns the recommendation a person named: its item id, or the
// pattern that made it where a code pattern left the item id empty.
func (l List) Find(id string) (Rec, bool) {
	i := slices.IndexFunc(l.Items, func(v Rec) bool { return v.Ref() == id })
	if i < 0 {
		return Rec{}, false
	}
	return l.Items[i], true
}

// Active keeps the open and in-progress items. Counts still cover every
// status.
func (l List) Active() List {
	out := l
	out.Items = slices.DeleteFunc(slices.Clone(l.Items), func(v Rec) bool {
		return v.Status != status.Open && v.Status != status.InProgress
	})
	return out
}
