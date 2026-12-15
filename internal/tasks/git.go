package tasks

// This file runs read-only git commands against local repositories without
// following inherited repository locations or running repository programs.

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// readOnlyConfig lets a review read repositories owned by another local user
// (git's safe.directory check). Repository config could otherwise name programs
// to run, so the fsmonitor and hooks settings are overridden, and every command
// that prints a diff or blame passes --no-textconv (and --no-ext-diff). A fetch
// can run many more (core.sshCommand, credential helpers, transports), so it
// uses fetchConfig instead, which leaves git's ownership check on.
var readOnlyConfig = append([]string{"-c", "safe.directory=*"}, fetchConfig...)

var fetchConfig = []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}

var locationEnv = map[string]bool{"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_COMMON_DIR": true, "GIT_NAMESPACE": true, "GIT_PREFIX": true, "GIT_CEILING_DIRECTORIES": true, "GIT_DISCOVERY_ACROSS_FILESYSTEM": true}

func GitCommand(ctx context.Context, args ...string) *exec.Cmd {
	return gitCommand(ctx, readOnlyConfig, args...)
}

func gitCommand(ctx context.Context, config []string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "git", append(slices.Clone(config), args...)...) // #nosec G204 -- fixed binary; arguments are passed without a shell
	env := []string{}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); !locationEnv[strings.ToUpper(k)] {
			env = append(env, kv)
		}
	}
	// Never prompt on the tty. credential.interactive covers this from git
	// 2.46; the variable works on every version, Apple's 2.39 included.
	env = append(env, "GIT_TERMINAL_PROMPT=0")
	c.Env = env
	return c
}

func RunGit(ctx context.Context, timeout time.Duration, args ...string) (string, string, error) {
	return runGit(ctx, timeout, readOnlyConfig, args...)
}

func runGit(ctx context.Context, timeout time.Duration, config []string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := gitCommand(ctx, config, args...)
	var stderr strings.Builder
	c.Stderr = &stderr
	b, e := c.Output()
	return string(b), strings.TrimSpace(stderr.String()), e
}

var remoteURL = regexp.MustCompile(`^(?:[a-z+]+://)?(?:[^@/]+@)?([^/:]+\.[^/:]+)(?::\d+)?[:/](.+?)(?:\.git)?/?$`)

func NormalizeRemote(url string) string {
	m := remoteURL.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil || strings.HasPrefix(url, "file:") {
		return ""
	}
	return strings.ToLower(m[1] + "/" + strings.Trim(m[2], "/"))
}
