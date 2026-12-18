package telemetry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

// milestonesFile holds times that are written once and never moved. It is
// kept whether or not telemetry is on.
const milestonesFile = "milestones.json"

// A nil time has not happened, or happened before it was recorded.
type Milestones struct {
	FirstSetupAt *time.Time `json:"first_setup_at,omitempty"`
	// SetupBefore is a time the install was set up by, when FirstSetupAt is
	// not known.
	SetupBefore        *time.Time `json:"setup_before,omitempty"`
	FirstImprovementAt *time.Time `json:"first_improvement_at,omitempty"`
	FirstConfirmedAt   *time.Time `json:"first_confirmed_at,omitempty"`
	// Source is where the person found Dram, from EnvSource at the first
	// setup.
	Source InstallSource `json:"source,omitempty"`
}

// ReadMilestones is empty for a missing or unreadable file.
func ReadMilestones(state string) Milestones {
	var m Milestones
	_ = fsutil.ReadJSON(filepath.Join(state, milestonesFile), &m)
	return m
}

// MarkSetup records the earlier of now and before as the first setup, unless
// one is recorded. A zero before is ignored.
func MarkSetup(state string, now, before time.Time) error {
	return updateMilestones(state, func(m *Milestones) bool {
		if m.FirstSetupAt != nil || m.SetupBefore != nil {
			return false
		}
		at := now
		if !before.IsZero() && before.Before(at) {
			at = before
		}
		at = at.UTC()
		m.FirstSetupAt = &at
		return true
	})
}

// MarkSetupBefore records that the first setup was before bound, unless one
// is recorded.
func MarkSetupBefore(state string, bound time.Time) error {
	return updateMilestones(state, func(m *Milestones) bool {
		if m.FirstSetupAt != nil || m.SetupBefore != nil {
			return false
		}
		bound = bound.UTC()
		m.SetupBefore = &bound
		return true
	})
}

// MarkSource records where the person found Dram, unless one is recorded.
func MarkSource(state string, source InstallSource) error {
	if source == "" {
		return nil
	}
	return updateMilestones(state, func(m *Milestones) bool {
		if m.Source != "" {
			return false
		}
		m.Source = source
		return true
	})
}

// MarkImprovement reports whether this is the first applied recommendation.
func MarkImprovement(state string, now time.Time) (bool, error) {
	return markFirst(state, now, func(m *Milestones) **time.Time { return &m.FirstImprovementAt })
}

// MarkConfirmed reports whether this is the first confirmed fix.
func MarkConfirmed(state string, now time.Time) (bool, error) {
	return markFirst(state, now, func(m *Milestones) **time.Time { return &m.FirstConfirmedAt })
}

func markFirst(state string, now time.Time, field func(*Milestones) **time.Time) (bool, error) {
	first := false
	err := updateMilestones(state, func(m *Milestones) bool {
		at := field(m)
		if *at != nil {
			return false
		}
		now := now.UTC()
		*at, first = &now, true
		return true
	})
	return first && err == nil, err
}

// updateMilestones holds a lock, so two commands finishing together cannot
// both be first. An unreadable file is left alone.
func updateMilestones(state string, change func(*Milestones) bool) error {
	path := filepath.Join(state, milestonesFile)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	release, err := fsutil.Lock(ctx, path+".lock")
	if err != nil {
		return err
	}
	defer release()
	var m Milestones
	if err := fsutil.ReadJSON(path, &m); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !change(&m) {
		return nil
	}
	return fsutil.AtomicJSON(path, m)
}
