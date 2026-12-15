package agent

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/infracost/dram/internal/config"
)

var agentLookPath = exec.LookPath

// Presence describes one installed (or missing) agent CLI.
type Presence struct {
	Agent     string `json:"agent"`
	Binary    string `json:"binary,omitempty"`
	Version   string `json:"version,omitempty"`
	Installed bool   `json:"installed"`
	// Compatible is false when the CLI lacks an option reviews need;
	// Missing names it.
	Compatible bool   `json:"compatible"`
	Missing    string `json:"missing,omitempty"`
	Error      string `json:"error,omitempty"`
}

// Detect reports each supported agent: where it is, its version and
// whether it supports the options reviews need. binaries overrides the
// executable per agent (saved --agent-binary values).
func Detect(ctx context.Context, binaries map[string]string) []Presence {
	out := make([]Presence, 0, len(config.Agents))
	for _, agent := range config.Agents {
		out = append(out, detectAgent(ctx, agent, binaries[agent]))
	}
	return out
}

func detectAgent(ctx context.Context, agent, binary string) Presence {
	r := Presence{Agent: agent}
	binary = cmp.Or(binary, agent)
	path, err := agentLookPath(binary)
	if err != nil {
		return r
	}
	if path, err = filepath.Abs(path); err != nil {
		return r
	}
	r.Binary, r.Installed = path, true
	program, prefix, err := Executable(path)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	// Probe from a directory like a run's, which a wrapper running the agent
	// as another user can enter.
	dir, err := workDir("dram-probe-")
	if err != nil {
		r.Error = err.Error()
		return r
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if out, err := (Command{Program: program, Prefix: prefix, Dir: dir}).Output(ctx, 5*time.Second, 4096, "--version"); err == nil {
		r.Version = agentVersion(out)
	}
	err = CheckCapabilities(ctx, agent, Command{Program: program, Prefix: prefix, Env: os.Environ(), Dir: dir})
	var missing *MissingCapabilityError
	switch {
	case errors.As(err, &missing):
		r.Missing = missing.Flag
	case err != nil:
		r.Error = err.Error()
	default:
		r.Compatible = true
	}
	return r
}

// agentVersion picks the first version-looking token from --version output.
func agentVersion(s string) string {
	for _, field := range strings.Fields(s) {
		field = strings.TrimPrefix(strings.Trim(field, "(),."), "v")
		if len(field) > 0 && field[0] >= '0' && field[0] <= '9' && strings.Contains(field, ".") {
			return field
		}
	}
	return ""
}
