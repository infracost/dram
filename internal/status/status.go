// Package status is the lifecycle store: what the person did with each
// recommendation, kept apart from the run so it survives the next one.
package status

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/store"
)

// The statuses a recommendation can have. One with no saved entry is open.
const (
	Open       = "open"
	InProgress = "in_progress"
	Snoozed    = "snoozed"
	Fixed      = "fixed"
	Dismissed  = "dismissed"
)

// SnoozeFor is how long a snoozed item is hidden before it is open again.
const SnoozeFor = 7 * 24 * time.Hour

// Order lists them in the order a list shows them.
var Order = []string{InProgress, Open, Snoozed, Fixed, Dismissed}

// Entry is what the person did with one recommendation. It keeps the record,
// so a dismissed or fixed one can still be shown once refreshes drop it.
type Entry struct {
	Status string    `json:"status"`
	At     time.Time `json:"at"`
	Note   string    `json:"note,omitempty"`
	// Confirmed is set only when a refresh closed the fix, never by a person.
	Confirmed bool                 `json:"confirmed,omitempty"`
	Item      store.Recommendation `json:"item"`
}

// UnmarshalJSON reads an entry written before the record was renamed, where
// the item's words were id, title, problem, change and fix_prompt.
func (e *Entry) UnmarshalJSON(b []byte) error {
	type entry Entry
	var now entry
	if err := json.Unmarshal(b, &now); err != nil {
		return err
	}
	*e = Entry(now)
	var was struct {
		Item struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Problem   string `json:"problem"`
			Change    string `json:"change"`
			FixPrompt string `json:"fix_prompt"`
		} `json:"item"`
	}
	if json.Unmarshal(b, &was) != nil {
		return nil
	}
	e.Item.ItemID, e.Item.Name = cmp.Or(e.Item.ItemID, was.Item.ID), cmp.Or(e.Item.Name, was.Item.Title)
	for slot, text := range map[store.Slot]string{store.SlotReport: was.Item.Problem, store.SlotNextStep: was.Item.Change, store.SlotFixPrompt: was.Item.FixPrompt} {
		if text == "" || e.Item.Text[slot] != "" {
			continue
		}
		if e.Item.Text == nil {
			e.Item.Text = map[store.Slot]string{}
		}
		e.Item.Text[slot] = text
	}
	return nil
}

// Statuses is every recommendation the person acted on, by Key.
type Statuses map[string]Entry

// Key identifies one recommendation across runs. A code pattern makes one
// record and leaves the item empty.
func Key(r store.Recommendation) string {
	return r.PackID + "/" + r.PatternID + "/" + r.ItemID
}

// FirstProducer is the only pattern that made recommendations before they
// were keyed by pattern, so a bare-id entry is one of its.
const FirstProducer = "infracost/recommend"

// lockWait is how long a status change waits for another writer.
const lockWait = 10 * time.Second

func file(dir string) string { return filepath.Join(dir, "recommendation-statuses.json") }

// Load reads the saved statuses; none saved is none. A snooze past
// SnoozeFor reads as open, and the next write drops it.
func Load(dir string) (Statuses, error) {
	path := file(dir)
	s := Statuses{}
	if err := fsutil.ReadJSON(path, &s); errors.Is(err, fs.ErrNotExist) {
		return Statuses{}, nil
	} else if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", path, err)
	}
	if s == nil {
		return Statuses{}, nil
	}
	maps.DeleteFunc(s, func(_ string, e Entry) bool { return e.Status == Snoozed && time.Since(e.At) >= SnoozeFor })
	return migrated(s), nil
}

// migrated brings a file written before recommendations were keyed by
// pattern up to the current key, under the only producer there was.
func migrated(s Statuses) Statuses {
	for id, e := range s {
		if strings.Contains(id, "/") {
			continue
		}
		if e.Item.ItemID == "" {
			e.Item.ItemID = id
		}
		e.Item.PackID, e.Item.PatternID = FirstProducer, FirstProducer
		delete(s, id)
		s[Key(e.Item)] = e
	}
	return s
}

// ErrUnchanged is what a change returns to Update when it changed
// nothing, so nothing is written.
var ErrUnchanged = errors.New("no change")

// Update changes the saved statuses under the recommendation-update lock.
// Nothing is written when change fails or returns ErrUnchanged.
func Update(dir string, change func(Statuses) error) error {
	release, err := fsutil.LockStateWait(dir, "recommendation-update", lockWait)
	if err != nil {
		return err
	}
	defer release()
	s, err := Load(dir)
	if err != nil {
		return err
	}
	if err := change(s); errors.Is(err, ErrUnchanged) {
		return nil
	} else if err != nil {
		return err
	}
	return fsutil.AtomicJSON(file(dir), s)
}

// Set records a status for a record, or clears it when status is Open.
func Set(dir string, item store.Recommendation, status, how string, now time.Time) error {
	if !slices.Contains(Order, status) {
		return fmt.Errorf("unknown status %q", status)
	}
	return Update(dir, func(s Statuses) error {
		if status == Open {
			delete(s, Key(item))
			return nil
		}
		// Setting the same status again keeps when it was set: a fix in
		// progress is measured from when it started.
		at := now.UTC()
		if e, ok := s[Key(item)]; ok && e.Status == status {
			at = e.At
		}
		// Kept with no time limit, so it keeps no quoted prompts.
		s[Key(item)] = Entry{Status: status, At: at, Note: how, Item: item.WithoutCases()}
		return nil
	})
}
