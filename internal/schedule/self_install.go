package schedule

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
)

var selfExecutable = os.Executable

// SelfInstall describes where InstallSelf put the binary.
type SelfInstall struct {
	Path   string `json:"path"`
	Copied bool   `json:"copied"`
	// OnPath is false when the target directory is not on PATH, so the user
	// cannot run the command by name.
	OnPath bool `json:"on_path"`
}

// SelfInstallPath is the stable per-user location the scheduler runs:
// ~/.local/bin on macOS and Linux, %LOCALAPPDATA%\Programs\infracost on Windows.
func SelfInstallPath() (string, error) {
	if goos == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			return "", fmt.Errorf("LOCALAPPDATA is not set")
		}
		return filepath.Join(base, "Programs", "infracost", config.CommandName+".exe"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin", config.CommandName), nil
}

// InstallSelf copies the running binary to SelfInstallPath, so a scheduled
// run survives a cleaned-up download folder. Running from the target does
// nothing.
func InstallSelf(ctx context.Context) (SelfInstall, error) {
	target, err := SelfInstallPath()
	if err != nil {
		return SelfInstall{}, err
	}
	r := SelfInstall{Path: target, OnPath: dirOnPath(filepath.Dir(target))}
	self, err := selfExecutable()
	if err != nil {
		return r, err
	}
	if resolved, e := filepath.EvalSymlinks(self); e == nil {
		self = resolved
	}
	if resolved, e := filepath.EvalSymlinks(target); e == nil && resolved == self {
		return r, nil
	}
	if sameFile(self, target) {
		return r, nil
	}
	r.Copied = true
	if err := fsutil.CopyExecutable(self, target); err != nil {
		return r, fmt.Errorf("install %s: %w", target, err)
	}
	if goos == "darwin" {
		// A browser download carries the quarantine flag; a background job
		// cannot answer Gatekeeper's prompt. Absent flags are not an error.
		_, _ = runTool(ctx, nil, "xattr", "-d", "com.apple.quarantine", target)
	}
	return r, nil
}

// sameFile reports whether two files have identical contents.
func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	if err != nil || sa.Size() != sb.Size() {
		return false
	}
	da, err := os.ReadFile(a) // #nosec G304 -- the running executable and its installed copy
	if err != nil {
		return false
	}
	db, err := os.ReadFile(b) // #nosec G304 -- the running executable and its installed copy
	return err == nil && bytes.Equal(da, db)
}

func dirOnPath(dir string) bool {
	want := fsutil.Absolute(dir)
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if p != "" && fsutil.Absolute(p) == want {
			return true
		}
		if goos == "windows" && strings.EqualFold(fsutil.Absolute(p), want) {
			return true
		}
	}
	return false
}
