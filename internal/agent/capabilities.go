package agent

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
)

// PreflightError means no inference process was launched.
type PreflightError struct{ Err error }

func (e *PreflightError) Error() string { return e.Err.Error() }
func (e *PreflightError) Unwrap() error { return e.Err }

// BoundedBuffer collects agent output and fails a write past Limit bytes.
// It holds its bytes.Buffer rather than embedding it, so io.Copy can't reach
// the buffer's ReadFrom and skip the limit.
type BoundedBuffer struct {
	buf   bytes.Buffer
	Limit int
}

func (b *BoundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.Limit {
		return 0, fmt.Errorf("agent output exceeded limit")
	}
	return b.buf.Write(p)
}

// Bytes is the output collected so far.
func (b *BoundedBuffer) Bytes() []byte { return b.buf.Bytes() }

// String is the output collected so far.
func (b *BoundedBuffer) String() string { return b.buf.String() }

// requiredFlags are the options reviews depend on; an older agent CLI
// that lacks any of them cannot run reviews safely.
func requiredFlags(agent string) (help, required []string) {
	switch agent {
	case config.Codex:
		return []string{"exec", "--help"}, []string{"--ephemeral", "--json", "--sandbox", "--output-schema"}
	case config.Claude:
		return []string{"--help"}, []string{"--model", "--output-format", "--safe-mode", "--no-session-persistence", "--tools", "--json-schema"}
	case config.Copilot:
		return []string{"--help"}, []string{"--model", "--output-format", "--available-tools", "--deny-tool", "--disable-builtin-mcps", "--no-custom-instructions", "--no-ask-user", "--no-auto-update", "--log-level"}
	}
	return []string{"--help"}, []string{"--model", "--output-format"}
}

// CheckCapabilities runs the agent's --help and checks every required option
// is present. Failures are PreflightError: nothing was sent to a model.
func CheckCapabilities(ctx context.Context, agent string, c Command) error {
	helpArgs, required := requiredFlags(agent)
	helpctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	help := c.Cmd(helpctx, helpArgs...)
	hb := &BoundedBuffer{Limit: 256000}
	help.Stdout = hb
	help.Stderr = hb
	if err := help.Run(); err != nil {
		detail := cmp.Or(sessions.Clip(hb.String(), 1600), "no diagnostic output; check wrapper permissions and noninteractive authentication")
		return &PreflightError{fmt.Errorf("%s capability check failed for %s: %w: %s", agent, c.Program, err, detail)}
	}
	for _, flag := range required {
		if !strings.Contains(hb.String(), flag) {
			return &PreflightError{&MissingCapabilityError{Agent: agent, Flag: flag}}
		}
	}
	return nil
}

// MissingCapabilityError means the installed agent is too old to run reviews.
type MissingCapabilityError struct{ Agent, Flag string }

func (e *MissingCapabilityError) Error() string {
	return fmt.Sprintf("%s executable does not support required %s", e.Agent, e.Flag)
}
