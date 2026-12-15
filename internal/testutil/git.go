package testutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GitEnv is the parent environment without any GIT_* variable, with HOME and
// XDG_CONFIG_HOME under home, followed by extra.
func GitEnv(home string, extra ...string) []string {
	out := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(k), "GIT_") || k == "HOME" || k == "XDG_CONFIG_HOME" || k == "USERPROFILE" {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
	return append(out, extra...)
}

// IsolateGit removes every GIT_* variable from the process environment and
// points HOME and XDG_CONFIG_HOME at a new temporary directory, which
// cleanup removes.
func IsolateGit() (cleanup func(), err error) {
	home, err := os.MkdirTemp("", "gittest-home-")
	if err != nil {
		return nil, err
	}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(strings.ToUpper(k), "GIT_") {
			if err := os.Unsetenv(k); err != nil {
				return nil, err
			}
		}
	}
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config")} {
		if err := os.Setenv(k, v); err != nil {
			return nil, err
		}
	}
	return func() { _ = os.RemoveAll(home) }, nil
}

// Main runs the package's tests with git isolated, for use as TestMain.
func Main(m *testing.M) {
	cleanup, err := IsolateGit()
	if err != nil {
		panic(err)
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}
