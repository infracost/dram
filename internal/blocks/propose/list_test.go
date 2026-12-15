package propose

import (
	"encoding/json"
	"fmt"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"strings"
	"testing"
	"time"
)

func items(n int) []store.Recommendation {
	out := []store.Recommendation{}
	for i := range n {
		out = append(out, store.Recommendation{ItemID: fmt.Sprintf("rec-%d", i), Kind: "script", Name: fmt.Sprintf("Item %d", i), Text: map[store.Slot]string{store.SlotReport: "p"}, AccountKey: "claude"})
	}
	return out
}

// The plugin reads this list, so it carries no quoted prompts, whether the
// item comes from the run or from a status saved before quotes were cleared.
func TestTheListCarriesNoQuotedPrompts(t *testing.T) {
	quoted := []store.Check{{Block: "propose", Occurrences: []store.Occurrence{{SessionID: "s1", Asked: "ship the vpc change"}}}}
	run := items(1)
	run[0].Checks = quoted
	old := items(2)[1]
	old.Checks = quoted
	s := status.Statuses{status.Key(old): {Status: status.Dismissed, At: time.Now(), Item: old}}
	now := time.Now()
	l := Listed(run, s, &now, now, Configs{})
	if len(l.Items) != 2 {
		t.Fatalf("items %+v", l.Items)
	}
	for _, v := range l.Items {
		if len(v.Checks) != 1 || len(v.Checks[0].Occurrences) != 0 {
			t.Errorf("%s checks %+v", v.ItemID, v.Checks)
		}
	}
	if len(run[0].Checks[0].Occurrences) != 1 {
		t.Fatal("the run's own record is left as it was")
	}
}

func TestADismissalOutlivesTheItemAndARestoreClearsIt(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	item := items(1)[0]
	for range 2 {
		if err := status.Set(dir, item, status.Dismissed, "I like asking", now); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := status.Load(dir)
	at := now.Add(time.Hour)
	l := Listed(nil, s, &at, at, shippedConfigs())
	v, ok := l.Find(item.ItemID)
	if !ok || v.Status != status.Dismissed || v.Note != "I like asking" || v.Text[store.SlotReport] == "" || len(l.Active().Items) != 0 || len(l.Items) != 1 {
		t.Fatalf("dismissed: %+v", l)
	}
	if err := status.Set(dir, v.Recommendation, status.Open, "", at); err != nil {
		t.Fatal(err)
	}
	if s, _ = status.Load(dir); len(s) != 0 {
		t.Fatalf("restored: %+v", s)
	}
	if err := status.Set(dir, item, "maybe", "", at); err == nil {
		t.Fatal("an unknown status is refused")
	}
}

// The plugin reads when a snooze ends and the pack's caution from the list,
// so neither the snooze length nor the caution's wording lives in it.
func TestTheListSaysWhenASnoozeEndsAndCautionsAboutItsPack(t *testing.T) {
	all := items(3)
	all[1].PackID, all[1].PackKind, all[1].PackTrust, all[1].PackRepo = "acme/x", "installed", "unverified", "github.com/acme/x"
	at := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	s := status.Statuses{
		status.Key(all[0]): {Status: status.Snoozed, At: at, Item: all[0]},
		status.Key(all[2]): {Status: status.Dismissed, At: at, Item: all[2]},
	}
	l := Listed(all, s, &at, at.Add(time.Hour), shippedConfigs())
	for _, v := range l.Items {
		wantUntil := v.Status == status.Snoozed
		if (v.SnoozedUntil != nil) != wantUntil || wantUntil && !v.SnoozedUntil.Equal(at.Add(status.SnoozeFor)) {
			t.Errorf("%s (%s) snoozed until %v", v.ItemID, v.Status, v.SnoozedUntil)
		}
		if want := v.PackNote(); v.Caution != want || (v.ItemID == "rec-1") != (want != "") {
			t.Errorf("%s caution %q, want %q", v.ItemID, v.Caution, want)
		}
	}
	out, err := json.Marshal(l.Items)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); strings.Count(got, `"snoozed_until":`) != 1 || strings.Count(got, `"pack_note":`) != 1 {
		t.Fatalf("each field only where it applies: %s", got)
	}
}

func TestMergeOrdersAndDropsStaleOpenItems(t *testing.T) {
	all := items(3)
	at := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	s := status.Statuses{status.Key(all[2]): {Status: status.InProgress, At: at.Add(time.Hour), Item: all[2]}}
	l := Listed(all, s, &at, at.Add(time.Hour), shippedConfigs())
	if l.Items[0].ItemID != all[2].ItemID || l.Items[1].Status != status.Open || l.Counts[status.Open] != 2 || l.Counts[status.Fixed] != 0 || l.Stale {
		t.Fatalf("in progress first: %+v", l)
	}
	l = Listed(all, s, &at, at.Add(31*24*time.Hour), shippedConfigs())
	if len(l.Items) != 1 || l.Items[0].Status != status.InProgress || !l.Stale {
		t.Fatalf("open items drop after 30 days: %+v", l.Items)
	}
	s[status.Key(all[0])] = status.Entry{Status: status.Dismissed, At: at, Item: all[0]}
	if v, ok := Listed(all, s, &at, at.Add(31*24*time.Hour), shippedConfigs()).Find(all[0].ItemID); !ok || v.Restorable {
		t.Fatalf("a dismissed item on a stale list %+v %v, want not restorable: restored, it would drop off", v, ok)
	}
	if l = Listed(all, status.Statuses{}, nil, at, shippedConfigs()); len(l.Items) != 0 || l.Stale {
		t.Fatalf("no refresh lists nothing open: %+v", l.Items)
	}
}

func TestMergeListsTheRefreshsWordingThenDroppedItemsLatestFirst(t *testing.T) {
	all := items(2)
	at := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	old := all[0]
	old.Name = "Old wording"
	gone1, gone2 := store.Recommendation{ItemID: "gone-1", Name: "Gone 1"}, store.Recommendation{ItemID: "gone-2", Name: "Gone 2"}
	s := status.Statuses{
		status.Key(old):   {Status: status.Dismissed, At: at, Item: old},
		status.Key(gone1): {Status: status.Dismissed, At: at.Add(-2 * time.Hour), Item: gone1},
		status.Key(gone2): {Status: status.Dismissed, At: at.Add(-time.Hour), Item: gone2},
	}
	l := Listed(all, s, &at, at, shippedConfigs())
	ids := []string{}
	for _, v := range l.Items {
		ids = append(ids, v.ItemID)
	}
	if strings.Join(ids, ",") != "rec-1,rec-0,gone-2,gone-1" || l.Items[1].Name != "Item 0" || l.Counts[status.Dismissed] != 3 {
		t.Fatalf("items %v %+v", ids, l.Items[1])
	}
	for i, want := range []bool{false, true, false, false} {
		if l.Items[i].Restorable != want {
			t.Fatalf("%s restorable %v, want %v: only a closed item the refresh still has comes back", l.Items[i].ItemID, l.Items[i].Restorable, want)
		}
	}
	// A fix in progress can always be cancelled, even once a refresh has dropped its item.
	wip := store.Recommendation{ItemID: "gone-wip", Name: "Gone wip"}
	s[status.Key(wip)] = status.Entry{Status: status.InProgress, At: at, Item: wip}
	if v, ok := Listed(all, s, &at, at, shippedConfigs()).Find("gone-wip"); !ok || !v.Restorable {
		t.Fatalf("a dropped fix in progress %+v %v, want restorable", v, ok)
	}
	if _, ok := l.Find("missing"); ok {
		t.Fatal("Find of a missing item")
	}
	if active := l.Active(); len(active.Items) != 1 || active.Counts[status.Dismissed] != 3 {
		t.Fatalf("active %+v", active)
	}
}
