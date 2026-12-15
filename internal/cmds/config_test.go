package cmds

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/config"
)

func TestConfigSetGetListAndValidation(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	mustExecute(t, state, "config", "set", "limits.parallel_calls", "3")
	mustExecute(t, state, "config", "set", "agents.claude.args", "--as=infracost", "--quiet")
	mustExecute(t, state, "config", "set", "budget.usd_30d", "2.5")
	before, _ := os.ReadFile(filepath.Join(state, config.SettingsFile))
	for _, bad := range [][]string{{"limits.parallel_calls", "0"}, {"days", "0"}, {"nope", "1"}, {"agents.claude.locations", state}} {
		if _, err := execute(t, state, append([]string{"config", "set"}, bad...)...); err == nil {
			t.Errorf("config set %v accepted", bad)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(state, config.SettingsFile)); !bytes.Equal(before, after) {
		t.Fatal("a refused setting changed the file")
	}
	if got := strings.TrimSpace(mustExecute(t, state, "config", "get", "limits.parallel_calls")); got != "3" {
		t.Fatal(got)
	}
	s, err := config.LoadSettings(state)
	if err != nil {
		t.Fatal(err)
	}
	opts := reviewOptions(s)
	if strings.Join(opts.Agents["claude"].Args, " ") != "--as=infracost --quiet" {
		t.Fatal(opts)
	}
	if budget := s.RunConfig().Budget.String(); budget != "2.5" {
		t.Fatal(budget)
	}
	var rows []configRow
	if err := json.Unmarshal([]byte(mustExecute(t, state, "config", "list", "--json")), &rows); err != nil || len(rows) != len(config.Keys()) {
		t.Fatal(err, len(rows))
	}
	mustExecute(t, state, "config", "unset", "limits.parallel_calls")
	if got := strings.TrimSpace(mustExecute(t, state, "config", "get", "limits.parallel_calls")); got != "4" {
		t.Fatal(got)
	}
}

func TestConfigSetTakesDashValuesAndResetsOnEmpty(t *testing.T) {
	state := t.TempDir()
	if _, err := execute(t, state, "config", "set", "limits.parallel_calls", "-1"); err == nil || strings.Contains(err.Error(), "shorthand") || !strings.Contains(err.Error(), "between") {
		t.Fatal(err)
	}
	mustExecute(t, state, "config", "set", "name", "Pat")
	if out := mustExecute(t, state, "config", "set", "name", ""); !strings.Contains(out, "(default)") {
		t.Fatal(out)
	}
	if got := strings.TrimSpace(mustExecute(t, state, "config", "get", "name")); got != "Local engineer" {
		t.Fatal(got)
	}
	mustExecute(t, state, "config", "set", "agents.claude.args", "--as=a,b", "--quiet")
	s, _ := config.LoadSettings(state)
	if got := s.Agents.Claude.Args; !reflect.DeepEqual(got, []string{"--as=a,b", "--quiet"}) {
		t.Fatal(got)
	}
	if _, err := execute(t, state, "config", "set", "agents.claude.binary", filepath.Join(state, "no-such-agent")); err == nil {
		t.Fatal("a missing binary was accepted")
	}
}

// A bad saved value of a privacy setting stops commands that read the
// settings, and config set or unset repairs it.
func TestConfigRepairsABadPrivacyValue(t *testing.T) {
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, config.SettingsFile), []byte(`{"settings":{"name":"Pat","work":{"exclude_paths":"/home/pat/personal"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, state, "config", "get", "name"); err == nil || !strings.Contains(err.Error(), "work.exclude_paths") || !strings.Contains(err.Error(), "config unset") {
		t.Fatal(err)
	}
	mustExecute(t, state, "config", "set", "work.exclude_paths", filepath.Join(state, "personal"))
	if got := strings.TrimSpace(mustExecute(t, state, "config", "get", "name")); got != "Pat" {
		t.Fatal(got)
	}

	// A misspelled privacy setting stops commands too, and unset removes it.
	if err := os.WriteFile(filepath.Join(state, config.SettingsFile), []byte(`{"settings":{"name":"Pat","work":{"exclude_path":["/home/pat/personal"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, state, "config", "get", "name"); err == nil || !strings.Contains(err.Error(), "unknown setting work.exclude_path") {
		t.Fatal(err)
	}
	if _, err := execute(t, state, "config", "set", "work.exclude_path", "/x"); err == nil {
		t.Fatal("set an unknown setting")
	}
	if out := mustExecute(t, state, "config", "unset", "work.exclude_path"); strings.TrimSpace(out) != "work.exclude_path removed" {
		t.Fatal(out)
	}
	if got := strings.TrimSpace(mustExecute(t, state, "config", "get", "name")); got != "Pat" {
		t.Fatal(got)
	}
	if _, err := execute(t, state, "config", "unset", "work.exclude_path"); err == nil || !strings.Contains(err.Error(), "unknown setting") {
		t.Fatal("unset an unknown setting that is not saved:", err)
	}
}
