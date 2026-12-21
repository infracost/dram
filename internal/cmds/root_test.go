package cmds

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/config"
	"github.com/spf13/pflag"
)

func TestLoginAndLogoutAreUnknownCommands(t *testing.T) {
	for _, name := range []string{"login", "logout"} {
		if _, err := execute(t, t.TempDir(), name); err == nil || !strings.Contains(err.Error(), `unknown command "`+name+`"`) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	out := mustExecute(t, t.TempDir(), "__complete", "")
	for line := range strings.Lines(out) {
		if name, _, _ := strings.Cut(strings.TrimSpace(line), "\t"); name == "login" || name == "logout" {
			t.Fatalf("completions offer %s:\n%s", name, out)
		}
	}
}

func TestEveryVisibleCommandAndFlagHasShortPlainHelp(t *testing.T) {
	root := Root()
	visible := []string{}
	for _, c := range root.Commands() {
		if c.Hidden || c.Name() == "help" {
			continue
		}
		visible = append(visible, c.Name())
	}
	if strings.Join(visible, ",") != "setup,run,recommendations,schedule,doctor,config,pack" {
		t.Fatal(visible)
	}
	check := func(name, text string) {
		if strings.ContainsAny(text, "\u2014\u2013") || len(text) > 120 {
			t.Errorf("%s: %q", name, text)
		}
	}
	for _, c := range root.Commands() {
		check(c.Name(), c.Short)
		c.Flags().VisitAll(func(f *pflag.Flag) { check(c.Name()+" --"+f.Name, f.Usage) })
		for _, sub := range c.Commands() {
			check(sub.Name(), sub.Short)
		}
	}
}

func hashTree(t *testing.T, root string) string {
	t.Helper()
	lines := []string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		info, err := d.Info()
		if err != nil {
			return err
		}
		line := rel + " " + info.Mode().String()
		if !d.IsDir() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			line += " " + hex.EncodeToString(sum[:])
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// Read-only commands leave every file in the state directory as it was.
func TestReadOnlyCommandsLeaveStateUntouched(t *testing.T) {
	dir := t.TempDir()
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	saved := `{"settings":{"name":"Saved","limits":{"parallel_calls":7},"agents":{"codex":{"locations":["` + history + `"]}}}}`
	if err := os.WriteFile(filepath.Join(state, config.SettingsFile), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	before := hashTree(t, state)
	for _, args := range [][]string{{"report"}, {"report", "--json"}, {"doctor"}, {"doctor", "--json"}, {"schedule"}, {"schedule", "--json"}, {"config", "list"}, {"config", "get", "limits.parallel_calls"}} {
		_, _ = execute(t, state, args...)
		if after := hashTree(t, state); after != before {
			t.Fatalf("%v changed the state directory:\nbefore:\n%s\nafter:\n%s", args, before, after)
		}
	}
	if out := strings.TrimSpace(mustExecute(t, state, "config", "get", "limits.parallel_calls")); out != "7" {
		t.Fatal("the saved config was not read", out)
	}
}
