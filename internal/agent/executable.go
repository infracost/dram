package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Command runs an agent CLI: the program, the arguments that precede every
// call, its environment (nil inherits this process's) and working directory.
type Command struct {
	Program     string
	Prefix, Env []string
	Dir         string
}

// Cmd builds the agent process for args, ready for its streams to be set.
func (c Command) Cmd(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Program, append(append([]string{}, c.Prefix...), args...)...) // #nosec G204 -- the agent executable the user chose; arguments are passed without a shell
	cmd.Dir, cmd.Env = c.Dir, c.Env
	ConfigureProcess(cmd)
	return cmd
}

// Output runs args within timeout and returns up to limit bytes of stdout.
func (c Command) Output(ctx context.Context, timeout time.Duration, limit int, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := c.Cmd(ctx, args...)
	out := &BoundedBuffer{Limit: limit}
	cmd.Stdout = out
	err := cmd.Run()
	return out.String(), err
}

// npm installs agent CLIs on Windows as .cmd shims. Running those means
// cmd.exe re-parses every argument, and its quoting rules do not match the
// escaping Go uses, so JSON schemas and prompts could be split or interpreted
// as commands. Resolve the shim to the program it launches and run that
// directly instead.
var shimTarget = regexp.MustCompile(`"%~?dp0%?\\([^"%]+)"\s+%\*`)

// Executable returns the program to run for binary and any arguments that
// must come before the caller's.
func Executable(binary string) (string, []string, error) {
	ext := strings.ToLower(filepath.Ext(binary))
	if ext != ".cmd" && ext != ".bat" {
		return binary, nil, nil
	}
	data, err := os.ReadFile(binary) // #nosec G304 -- the agent executable the user chose
	if err != nil {
		return "", nil, err
	}
	match := shimTarget.FindSubmatch(data)
	if match == nil {
		return "", nil, fmt.Errorf("%s is a batch wrapper that cannot be run safely with structured arguments; pass --agent-binary with the agent's .exe or node script", binary)
	}
	dir := filepath.Dir(binary)
	target := filepath.Join(dir, filepath.FromSlash(strings.ReplaceAll(string(match[1]), `\`, "/")))
	switch strings.ToLower(filepath.Ext(target)) {
	case ".js", ".cjs", ".mjs":
		node := filepath.Join(dir, "node.exe")
		if _, err := os.Stat(node); err != nil {
			if node, err = exec.LookPath("node"); err != nil {
				return "", nil, fmt.Errorf("%s needs node, which is not on PATH: %w", binary, err)
			}
		}
		return node, []string{target}, nil
	case ".exe":
		return target, nil, nil
	}
	return "", nil, fmt.Errorf("%s launches %s, which is not a node script or executable", binary, target)
}
