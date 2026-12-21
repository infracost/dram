package cmds

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/claudeplugin"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/testutil"
)

// TestMain fails the package if a test copied the test binary into the
// user's real ~/.local/bin or built the real notifier app (InstallSelf and
// InstallNotifier must only see temporary homes).
func TestMain(m *testing.M) {
	if err := os.Setenv(catalog.EnvVar, "off"); err != nil {
		panic(err)
	}
	shared, err := os.MkdirTemp("", "dram-shared-id")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv(telemetry.EnvEndpoint, telemetry.TestEndpoint); err != nil {
		panic(err)
	}
	// The same shared install id on every machine, so no test depends on
	// whether the developer has the infracost CLI, or writes an id of its own.
	sharedID := filepath.Join(shared, "installId")
	if err := os.WriteFile(sharedID, []byte("00000000-0000-4000-8000-000000000001\n"), 0o600); err != nil {
		panic(err)
	}
	restoreID := telemetry.UseSharedIDFile(sharedID)
	// No test reads the developer's own managed settings.
	claudeplugin.Managed = func(string) bool { return false }
	home, _ := os.UserHomeDir()
	config, _ := os.UserConfigDir()
	targets := []string{
		filepath.Join(home, ".local", "bin", "dram"),
		filepath.Join(config, "infracost", "dram", "Dram.app", "Contents", "Resources", ".build-stamp"),
	}
	before := map[string]os.FileInfo{}
	for _, t := range targets {
		before[t], _ = os.Stat(t)
	}
	cleanup, err := testutil.IsolateGit()
	if err != nil {
		panic(err)
	}
	code := m.Run()
	restoreID()
	cleanup()
	_ = os.RemoveAll(shared)
	for _, t := range targets {
		after, err := os.Stat(t)
		if err == nil && (before[t] == nil || !after.ModTime().Equal(before[t].ModTime())) {
			println("a test wrote", t, "- isolate HOME in the test")
			code = 1
		}
	}
	os.Exit(code)
}

// execute runs the CLI in process against state and returns stdout.
func execute(t *testing.T, state string, args ...string) (string, error) {
	t.Helper()
	c := Root()
	var out bytes.Buffer
	c.SetOut(&out)
	c.SetErr(&bytes.Buffer{})
	c.SetArgs(append([]string{"--state-dir", state}, args...))
	err := c.Execute()
	return out.String(), err
}

func mustExecute(t *testing.T, state string, args ...string) string {
	t.Helper()
	out, err := execute(t, state, args...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out
}

func codexFixture(t *testing.T, dir string) string {
	t.Helper()
	history := filepath.Join(dir, "history")
	if err := os.MkdirAll(filepath.Join(history, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(history, "sessions", "fixture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(f).Encode(map[string]any{"type": "session_meta", "payload": map[string]any{"id": "native", "cwd": dir}})
	_, _ = f.WriteString(`{"type":"response_item","timestamp":"2026-09-01T00:00:00Z","payload":{"type":"message","role":"user","content":[{"text":"Explore a design; this is not corrective rework."}]}}` + "\n")
	_, _ = f.WriteString(`{"type":"token_usage_record","timestamp":"2026-09-01T00:00:00Z","payload":{"response_id":"r","usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}` + "\n")
	_ = f.Close()
	return history
}
