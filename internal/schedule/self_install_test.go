package schedule

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/infracost/dram/internal/config"
)

func selfInstallFixture(t *testing.T) (source, target string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	source = filepath.Join(t.TempDir(), "Downloads", config.CommandName)
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("binary v1"), 0o700); err != nil {
		t.Fatal(err)
	}
	self := selfExecutable
	t.Cleanup(func() { selfExecutable = self })
	selfExecutable = func() (string, error) { return source, nil }
	useFakeScheduler(t)
	target, err := SelfInstallPath()
	if err != nil {
		t.Fatal(err)
	}
	return source, target
}

func TestInstallSelfCopiesFromElsewhere(t *testing.T) {
	_, target := selfInstallFixture(t)
	t.Setenv("PATH", filepath.Dir(target))
	r, err := InstallSelf(context.Background())
	if err != nil || !r.Copied || r.Path != target || !r.OnPath {
		t.Fatal(r, err)
	}
	b, err := os.ReadFile(target)
	if err != nil || string(b) != "binary v1" {
		t.Fatal(string(b), err)
	}
	if st, _ := os.Stat(target); runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
		t.Fatal(st.Mode())
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".*"))
	if len(leftovers) != 0 {
		t.Fatal("temporary file left behind", leftovers)
	}
}

func TestInstallSelfFromTargetDoesNothing(t *testing.T) {
	_, target := selfInstallFixture(t)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("installed"), 0o755); err != nil {
		t.Fatal(err)
	}
	selfExecutable = func() (string, error) { return target, nil }
	t.Setenv("PATH", "/usr/bin")
	r, err := InstallSelf(context.Background())
	if err != nil || r.Copied || r.OnPath {
		t.Fatal(r, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "installed" {
		t.Fatal("target rewritten")
	}
}

// Re-running setup refreshes an out-of-date installed copy but leaves an
// identical one alone.
func TestInstallSelfUpdatesOnlyWhenContentsDiffer(t *testing.T) {
	source, target := selfInstallFixture(t)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("binary v0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r, err := InstallSelf(context.Background()); err != nil || !r.Copied {
		t.Fatal(r, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "binary v1" {
		t.Fatal("stale copy not replaced:", string(b))
	}
	if r, err := InstallSelf(context.Background()); err != nil || r.Copied {
		t.Fatal("identical copy rewritten", r, err)
	}
	_ = source
}
