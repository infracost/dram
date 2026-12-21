// Package setuplog is the local history of the setup each saved run observed:
// per scope, which mechanisms passed and which failed, and when. It holds only
// hashes and dates, never paths, commands, rules or file contents.
package setuplog

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

// History is the observations kept, oldest first.
type History struct {
	SchemaVersion int           `json:"schema_version"`
	Observations  []Observation `json:"observations"`
}

// Observation is one scope's mechanisms as one run read them. Scope is a hash
// of the agent, account and project; Mechanisms maps each mechanism's
// fingerprint to whether it passed.
type Observation struct {
	At         time.Time       `json:"at"`
	Scope      string          `json:"scope"`
	Mechanisms map[string]bool `json:"mechanisms"`
}

// Name is the history file under the state directory, apart from runs/.
const Name = "setup-history.json"

// SchemaVersion is the shape of the history file.
const SchemaVersion = 1

// Keep is how long an observation is kept and read.
const Keep = 30 * 24 * time.Hour

// Load reads the observations made within Keep of now. A missing file is an
// empty history; any other failure is logged and also gives an empty history.
func Load(state string, now time.Time) *History {
	h, err := read(state)
	if err != nil {
		slog.Warn("setup history not read; no mechanism earns credit from it", "err", err)
		return &History{SchemaVersion: SchemaVersion}
	}
	h.prune(now)
	return h
}

// Record adds observations to the history and drops those older than Keep.
// The write is atomic; the caller holds the run lock. Only a history that is
// not valid JSON is replaced; any other read error is
// returned and the file left alone. An observation that repeats its scope's
// latest one from the same UTC day is not added. With no observations and no
// file, nothing is written.
func Record(state string, now time.Time, obs []Observation) error {
	if _, err := os.Stat(filepath.Join(state, Name)); len(obs) == 0 && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	h, err := read(state)
	if err != nil {
		var syntax *json.SyntaxError
		var typ *json.UnmarshalTypeError
		if !errors.As(err, &syntax) && !errors.As(err, &typ) {
			return err
		}
		slog.Warn("setup history unreadable; starting it again", "err", err)
		h = &History{SchemaVersion: SchemaVersion}
	}
	for _, o := range obs {
		last := h.At(o.Scope, o.At)
		if last != nil && last.At.UTC().Truncate(24*time.Hour).Equal(o.At.UTC().Truncate(24*time.Hour)) && maps.Equal(last.Mechanisms, o.Mechanisms) {
			continue
		}
		h.Observations = append(h.Observations, o)
	}
	h.prune(now)
	return fsutil.AtomicJSON(filepath.Join(state, Name), h)
}

// At is the scope's latest observation at or before t, or nil when there is
// none. Of two at the same time, the one recorded later wins.
func (h *History) At(scope string, t time.Time) *Observation {
	if h == nil || t.IsZero() {
		return nil
	}
	var out *Observation
	for i := range h.Observations {
		o := &h.Observations[i]
		if o.Scope != scope || o.At.After(t) {
			continue
		}
		if out == nil || !o.At.Before(out.At) {
			out = o
		}
	}
	return out
}

func read(state string) (*History, error) {
	h := &History{}
	err := fsutil.ReadJSON(filepath.Join(state, Name), h)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &History{SchemaVersion: SchemaVersion}, nil
	case err != nil:
		return nil, err
	case h.SchemaVersion > SchemaVersion:
		return nil, errors.New("the setup history was made by a newer version of dram")
	}
	return h, nil
}

func (h *History) prune(now time.Time) {
	cutoff := now.Add(-Keep)
	h.Observations = slices.DeleteFunc(h.Observations, func(o Observation) bool { return o.At.Before(cutoff) })
}
