package cmds

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/infracost/dram/internal/ui"
)

// stoppedFile holds the choices a person confirmed in a setup they then
// stopped partway, so the next setup starts from them and Enter finishes it.
const stoppedFile = "setup-stopped.json"

// stoppedSetup is what stoppedFile records.
type stoppedSetup struct {
	// FirstRun is true when the stopped setup was the first, so the next one
	// is still a first run.
	FirstRun  bool              `json:"first_run"`
	Plugin    bool              `json:"plugin"`
	Reviews   bool              `json:"reviews"`
	Every     time.Duration     `json:"every"`
	Telemetry bool              `json:"telemetry"`
	Selected  []stoppedLocation `json:"selected"`
	// Was is what was in place when the choices were confirmed. A choice is
	// carried over only where that still holds, so a change the person made
	// after stopping stays.
	Was stoppedWas `json:"was"`
}

type stoppedWas struct {
	Plugin    bool `json:"plugin"`
	Reviews   bool `json:"reviews"`
	Telemetry bool `json:"telemetry"`
}

type stoppedLocation struct {
	Source string `json:"source"`
	Root   string `json:"root"`
}

func saveStopped(state string, c, before setupChoices) error {
	s := stoppedSetup{FirstRun: !before.Saved, Plugin: c.Plugin, Reviews: c.Reviews, Every: c.Every, Telemetry: c.Telemetry}
	s.Was = stoppedWas{Plugin: before.Plugin, Reviews: before.Reviews, Telemetry: before.Telemetry}
	for _, l := range c.Plan.Selected() {
		s.Selected = append(s.Selected, stoppedLocation{Source: l.Source, Root: l.Root})
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(state, stoppedFile), append(data, '\n'), 0o600)
}

// loadStopped returns the choices of a setup stopped partway, or nil when the
// last setup finished. A file that can't be read counts as none.
func loadStopped(state string) *stoppedSetup {
	data, err := os.ReadFile(filepath.Join(state, stoppedFile)) // #nosec G304 -- inside the state directory
	if err != nil {
		return nil
	}
	var s stoppedSetup
	if json.Unmarshal(data, &s) != nil {
		return nil
	}
	return &s
}

// clearStopped deletes the record now that a setup has finished. Failing to
// is no reason to fail that setup, so it returns a warning line to print, or
// "" when the record is gone.
func clearStopped(state string) string {
	if err := os.Remove(filepath.Join(state, stoppedFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "\n  " + ui.MarkWarn() + "  The record of the stopped setup couldn't be deleted: " + err.Error() + "\n"
	}
	return ""
}

// resume returns c with the choices of the stopped setup in place of what is
// installed now. Folders that have since gone are left out, and if none of
// the chosen folders is left the choices are returned as they are. The
// plugin, automatic reviews and telemetry keep what is in place now wherever
// that changed after the stop, and telemetry is never turned back on.
func (s *stoppedSetup) resume(now setupChoices) setupChoices {
	c := now
	c.Plan = clonePlan(now.Plan)
	chosen := map[string]bool{}
	for _, l := range s.Selected {
		chosen[l.Source+"\x00"+l.Root] = true
	}
	for _, a := range c.Plan.Agents {
		if !a.Usable() {
			continue
		}
		for _, l := range a.Locations {
			a.Selected[l.Root] = chosen[l.Source+"\x00"+l.Root]
		}
	}
	if len(c.Plan.Selected()) == 0 {
		return now
	}
	if now.Plugin == s.Was.Plugin {
		c.Plugin = s.Plugin && c.claude() != nil
	}
	if now.Reviews == s.Was.Reviews {
		c.Reviews = s.Reviews
	}
	if s.Every > 0 {
		c.Every = s.Every
	}
	if c.TelemetryEnv == "" && now.Telemetry == s.Was.Telemetry {
		c.Telemetry = s.Telemetry && now.Telemetry
	}
	return c
}
