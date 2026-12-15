package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const fakeClaudeHelp = "--model --output-format --safe-mode --no-session-persistence --tools --json-schema"

// fakeAgent writes a POSIX script that answers --version, --help and one call.
func fakeAgent(t *testing.T, help, reply string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	path := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo '2.1.4 (Claude Code)'; exit 0;; *--help*) echo '" + help + "'; exit 0;; esac\ncat >/dev/null\n" + reply + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDetectAgentsReportsVersionAndCapability(t *testing.T) {
	good := fakeAgent(t, fakeClaudeHelp, "")
	old := fakeAgent(t, "--model --output-format", "")
	look := agentLookPath
	t.Cleanup(func() { agentLookPath = look })
	for _, tc := range []struct {
		binary, missing string
		compatible      bool
	}{{good, "", true}, {old, "--safe-mode", false}} {
		agentLookPath = func(name string) (string, error) {
			if name == "claude" {
				return tc.binary, nil
			}
			return "", os.ErrNotExist
		}
		got := Detect(context.Background(), nil)
		if len(got) != 3 || got[1].Installed || got[2].Installed {
			t.Fatal(got)
		}
		c := got[0]
		if !c.Installed || c.Binary != tc.binary || c.Version != "2.1.4" || c.Compatible != tc.compatible || c.Missing != tc.missing {
			t.Fatalf("%+v", c)
		}
	}
}

// Wrappers that switch user cannot enter the caller's private directory, so
// detection must probe from the same directory analysis runs in.
func TestDetectAgentsProbesFromAnalysisDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	record := filepath.Join(t.TempDir(), "dirs")
	binary := fakeAgent(t, fakeClaudeHelp, "")
	script, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(string(script), "case ", "pwd -P >> "+record+"\ncase ", 1)
	if err := os.WriteFile(binary, []byte(patched), 0o700); err != nil {
		t.Fatal(err)
	}
	look := agentLookPath
	t.Cleanup(func() { agentLookPath = look })
	agentLookPath = func(name string) (string, error) {
		if name == "claude" {
			return binary, nil
		}
		return "", os.ErrNotExist
	}
	t.Chdir(t.TempDir())
	if got := Detect(context.Background(), nil); !got[0].Compatible {
		t.Fatalf("%+v", got[0])
	}
	base := os.TempDir()
	if runtime.GOOS == "darwin" {
		base = "/private/tmp"
	}
	want, _ := filepath.EvalSymlinks(base)
	b, _ := os.ReadFile(record)
	dirs := strings.Fields(string(b))
	if len(dirs) != 2 {
		t.Fatalf("probes = %q", dirs)
	}
	for _, d := range dirs {
		if filepath.Dir(d) != want || !strings.HasPrefix(filepath.Base(d), "dram-probe-") {
			t.Fatalf("probe ran in %s, want a work directory under %s", d, want)
		}
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Fatalf("probe directory %s left behind", d)
		}
	}
}

func TestAnAgentUpdateKeepsItsAccount(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(binary, []byte("v1"), 0o700); err != nil {
		t.Fatal(err)
	}
	c := Config{Binary: binary, ConfigDir: t.TempDir()}
	before := AccountContext(c, "claude")
	if err := os.WriteFile(binary, []byte("version 2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if AccountContext(c, "claude") != before {
		t.Fatal("an updated binary is the same account, so its saved pause still applies")
	}
	c.Args = []string{"--as=review-sandbox"}
	if AccountContext(c, "claude") == before {
		t.Fatal("a wrapper running as another user is another account")
	}
}
