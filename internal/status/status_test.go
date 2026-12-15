package status

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/infracost/dram/internal/store"
)

// records are n recommendations, as a propose call leaves them.
func records(n int) []store.Recommendation {
	out := []store.Recommendation{}
	for i := range n {
		out = append(out, store.Recommendation{ItemID: fmt.Sprintf("rec-%d", i), Kind: "script", Name: fmt.Sprintf("Item %d", i), AccountKey: "claude"})
	}
	return out
}

func TestConcurrentWritersAllLand(t *testing.T) {
	dir := t.TempDir()
	all := records(3)
	var wg sync.WaitGroup
	for n, i := range all {
		wg.Go(func() {
			if err := Set(dir, i, Dismissed, "", time.Unix(int64(n), 0)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if s, err := Load(dir); err != nil || len(s) != len(all) {
		t.Fatalf("saved %d of %d dismissals: %v", len(s), len(all), err)
	}
}

func TestAFailedUpdateWritesNothing(t *testing.T) {
	dir := t.TempDir()
	err := Update(dir, func(s Statuses) error {
		s["a"] = Entry{Status: Fixed}
		return fmt.Errorf("stop")
	})
	if _, statErr := os.Stat(filepath.Join(dir, "recommendation-statuses.json")); err == nil || !os.IsNotExist(statErr) {
		t.Fatalf("update %v, file %v", err, statErr)
	}
}

// A status is kept with no time limit, so the item it keeps carries counts
// but no quoted prompts.
func TestAStatusKeepsNoQuotedPrompts(t *testing.T) {
	dir := t.TempDir()
	rec := records(1)[0]
	rec.Checks = []store.Check{{Block: "propose", Applicable: 1, Occurrences: []store.Occurrence{{SessionID: "s1", Asked: "ship the vpc change"}}}}
	if err := Set(dir, rec, Dismissed, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	s, _ := Load(dir)
	e := s[Key(rec)]
	if len(e.Item.Checks) != 1 || e.Item.Checks[0].Applicable != 1 || len(e.Item.Checks[0].Occurrences) != 0 {
		t.Fatalf("saved checks %+v", e.Item.Checks)
	}
	if len(rec.Checks[0].Occurrences) != 1 {
		t.Fatal("the caller's item is left as it was")
	}
}

func TestSettingTheSameStatusAgainKeepsWhenItStarted(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	rec := records(1)[0]
	for _, now := range []time.Time{at, at.Add(time.Hour)} {
		if err := Set(dir, rec, InProgress, "", now); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := Load(dir)
	if e := s[Key(rec)]; !e.At.Equal(at) {
		t.Fatalf("started at %s, want %s: a fix is measured from when it started", e.At, at)
	}
	if err := Set(dir, rec, "maybe", "", at); err == nil {
		t.Fatal("an unknown status is refused")
	}
}

func TestAFileFromBeforeTheRenameKeepsItsEntries(t *testing.T) {
	dir := t.TempDir()
	old := `{"rec-a":{"status":"dismissed","at":"2026-10-01T00:00:00Z","note":"I like asking","item":{"id":"rec-a","kind":"script","title":"A prs script","problem":"You list PRs by hand.","change":"Write a prs script.","fix_prompt":"Write the script."}}}`
	if err := os.WriteFile(filepath.Join(dir, "recommendation-statuses.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := s["infracost/recommend/infracost/recommend/rec-a"]
	if !ok || e.Status != Dismissed || e.Note != "I like asking" || e.Item.ItemID != "rec-a" {
		t.Fatalf("dismissal did not survive the re-keying: %+v", s)
	}
	if e.Item.Name != "A prs script" || e.Item.Text[store.SlotReport] != "You list PRs by hand." ||
		e.Item.Text[store.SlotNextStep] != "Write a prs script." || e.Item.Text[store.SlotFixPrompt] != "Write the script." {
		t.Fatalf("an entry a refresh no longer proposes lost its wording: %+v", e.Item)
	}
}

// A snooze hides the item for SnoozeFor, then it reads as open.
func TestASnoozeEndsAfterSnoozeFor(t *testing.T) {
	dir := t.TempDir()
	recs := records(2)
	if err := Set(dir, recs[0], Snoozed, "", time.Now().Add(-SnoozeFor-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := Set(dir, recs[1], Snoozed, "", time.Now().Add(-SnoozeFor+time.Hour)); err != nil {
		t.Fatal(err)
	}
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s[Key(recs[0])]; ok {
		t.Fatal("a snooze past SnoozeFor is still saved")
	}
	if s[Key(recs[1])].Status != Snoozed {
		t.Fatalf("a current snooze reads as %+v", s[Key(recs[1])])
	}
}
