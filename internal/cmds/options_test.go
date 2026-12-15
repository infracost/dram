package cmds

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/infracost/dram/internal/config"
)

// limits.parallel_calls is left out: nothing reads it since the model pass
// went, and removing the setting is its own change.
// Every setting that tunes a run must reach the options the run uses: set
// each to a non-default value and compare with the defaults.
func TestEverySettingReachesItsOption(t *testing.T) {
	state := t.TempDir()
	used := func(s *config.Settings) any { return []any{reviewOptions(s), s.RunConfig()} }
	values := map[string]string{
		"limits.duration": "20m", "budget.usd_30d": "3", "budget.agent_headroom_percent": "50",
		"git.fetch": "true", "days": "3", "name": "Pat", "sources": "codex", "exclude_sessions": "s1",
		"work.orgs": "acme", "work.no_repo": "personal", "work.exclude_paths": filepath.Join(state, "personal"),
	}
	for _, a := range config.Agents {
		values["agents."+a+".model"] = "fixture-model"
		values["agents."+a+".args"] = "--fixture"
		values["agents."+a+".account_dir"] = filepath.Join(state, a)
		values["agents."+a+".locations"] = filepath.Join(state, "root")
	}
	base, err := config.LoadSettings(state)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range values {
		t.Run(key, func(t *testing.T) {
			changed, err := config.LoadSettings(state)
			if err != nil {
				t.Fatal(err)
			}
			if err := changed.Set(key, value); err != nil {
				t.Fatal(err)
			}
			if reflect.DeepEqual(used(base), used(changed)) {
				t.Fatalf("%s %s did not change what a run uses", key, value)
			}
		})
	}
}
