package inventory

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

const (
	managedPrefs  = "/Library/Managed Preferences"
	profilePlist  = "com.anthropic.claudecode.plist"
	plutilTimeout = 10 * time.Second
	plutilPath    = "/usr/bin/plutil"
)

// plistJSON converts a property list file to JSON.
var plistJSON = func(ctx context.Context, path string) ([]byte, error) {
	return exec.CommandContext(ctx, plutilPath, "-convert", "json", "-o", "-", path).Output() // #nosec G204 -- fixed tool by absolute path; the file is passed without a shell
}

func osSources() (high, low []source) {
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	return []source{readProfile(managedPrefs, name)}, nil
}

// readProfile reads the configuration profile macOS installs for the user,
// else the one for the machine.
func readProfile(dir, userName string) source {
	paths := []string{filepath.Join(dir, profilePlist)}
	if userName != "" && !strings.ContainsAny(userName, `/\`) && userName != ".." {
		paths = append([]string{filepath.Join(dir, userName, profilePlist)}, paths...)
	}
	for _, p := range paths {
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			continue
		}
		b, err := readPlist(p)
		if err != nil {
			return source{name: managedProfile, err: err}
		}
		return source{name: managedProfile, docs: [][]byte{b}}
	}
	return source{name: managedProfile}
}

func readPlist(path string) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file: " + path)
	}
	if info.Size() >= maxFileBytes {
		return nil, errTooLarge
	}
	ctx, cancel := context.WithTimeout(context.Background(), plutilTimeout)
	defer cancel()
	b, err := plistJSON(ctx, resolved)
	if err != nil {
		return nil, err
	}
	if len(b) >= maxFileBytes {
		return nil, errTooLarge
	}
	return b, nil
}
