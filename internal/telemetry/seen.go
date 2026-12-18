package telemetry

import (
	"context"
	"path/filepath"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

// seenFile holds when a refresh first found each recommendation, by status
// key. It is never sent, and is kept whether or not telemetry is on.
const seenFile = "recs-seen.json"

// seenKeep is how long an entry outlives its recommendation.
const seenKeep = 90 * 24 * time.Hour

func SeenAt(state, key string) *time.Time {
	seen := map[string]time.Time{}
	_ = fsutil.ReadJSON(filepath.Join(state, seenFile), &seen)
	if at, ok := seen[key]; ok {
		return &at
	}
	return nil
}

// RecordSeen records now for each new key in found, and drops entries older
// than seenKeep that live no longer reports.
func RecordSeen(state string, now time.Time, found []string, live func(key string) bool) error {
	path := filepath.Join(state, seenFile)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	release, err := fsutil.Lock(ctx, path+".lock")
	if err != nil {
		return err
	}
	defer release()
	seen := map[string]time.Time{}
	if err := fsutil.ReadJSON(path, &seen); err != nil || seen == nil {
		// An unreadable file starts again: a lost age is only unknown.
		seen = map[string]time.Time{}
	}
	changed := false
	for key, at := range seen {
		if now.Sub(at) > seenKeep && !live(key) {
			delete(seen, key)
			changed = true
		}
	}
	for _, key := range found {
		if _, ok := seen[key]; !ok {
			seen[key] = now.UTC()
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return fsutil.AtomicJSON(path, seen)
}
