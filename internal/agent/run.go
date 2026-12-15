package agent

// This file runs review prompts through an agent CLI: one Session per account
// per run, checked once, with one working directory.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
)

// Kind is what a model call is for.
type Kind string

const (
	KindReview    Kind = "review"
	KindRetry     Kind = "retry"
	KindRecommend Kind = "recommend"
)

// Request is one model call. Schema is the JSON schema of the answer; the
// same text is also in Prompt. Effort is the reasoning effort; empty is
// medium for Claude and low for Codex. Copilot ignores it.
type Request struct {
	Kind   Kind
	Model  string
	Effort string
	Prompt string
	Schema []byte
}

// Response is a call's answer, the model that gave it and its token use.
type Response struct {
	Output []byte
	Model  string
	Tokens collected.CallTokens
}

// Runner sends one Request to a model.
type Runner interface {
	Run(ctx context.Context, r Request) (Response, error)
}

// ErrUnavailable means the agent could not be started for a run: nothing
// was sent to a model.
var ErrUnavailable = errors.New("agent unavailable")

// Session runs Requests for one account. Open resolves its executable,
// checks its capabilities and lists Codex's MCP servers once.
type Session struct {
	agent string
	cfg   Config
	cmd   Command
	dir   string
	mcp   []string

	mu      sync.Mutex
	schemas map[string]string
}

// Open prepares agent's CLI for a run. The caller closes the Session.
func Open(ctx context.Context, agent string, c Config) (*Session, error) {
	unavailable := func(err error) error {
		return &PreflightError{Err: fmt.Errorf("%w: %s: %w", ErrUnavailable, agent, err)}
	}
	if c.Binary == "" {
		return nil, unavailable(errors.New("no executable configured"))
	}
	binary, err := exec.LookPath(c.Binary)
	if err != nil {
		return nil, unavailable(err)
	}
	if binary, err = filepath.Abs(binary); err != nil {
		return nil, unavailable(err)
	}
	binary, prefix, err := Executable(binary)
	if err != nil {
		return nil, unavailable(err)
	}
	dir, err := workDir("dram-run-")
	if err != nil {
		return nil, err
	}
	s := &Session{agent: agent, cfg: c, dir: dir, schemas: map[string]string{}, cmd: Command{Program: binary, Prefix: append(prefix, c.Args...), Env: agentEnv(agent, c), Dir: dir}}
	if agent == config.Codex {
		if err := os.WriteFile(s.instructions(), []byte(codexInstructions()), 0644); err != nil { // #nosec G306 -- public instructions a sandbox-user wrapper must read
			_ = s.Close()
			return nil, err
		}
	}
	if err := CheckCapabilities(ctx, agent, s.cmd); err != nil {
		_ = s.Close()
		return nil, err
	}
	if agent == config.Codex {
		// Reviews read untrusted transcripts, so Codex runs only with every
		// MCP server it has turned off.
		if s.mcp, err = codexMCPServers(ctx, s.cmd); err != nil {
			_ = s.Close()
			return nil, &PreflightError{Err: fmt.Errorf("codex's MCP servers have to be off for a call that reads your history: %w", err)}
		}
	}
	return s, nil
}

// Close removes the Session's working directory.
func (s *Session) Close() error { return os.RemoveAll(s.dir) }

// Run sends r to the agent and decodes its answer. A refusal for a plan or
// rate limit is a *LimitError.
func (s *Session) Run(ctx context.Context, r Request) (Response, error) {
	if r.Model == "" {
		return Response{}, fmt.Errorf("%s: no model configured", s.agent)
	}
	if len(r.Schema) == 0 {
		return Response{}, fmt.Errorf("%s: request has no answer schema", s.agent)
	}
	schema, err := s.schemaPath(r.Schema)
	if err != nil {
		return Response{}, err
	}
	args, err := agentArgs(s.agent, r, schema, s.instructions())
	if err != nil {
		return Response{}, err
	}
	if s.agent == config.Codex && len(s.mcp) > 0 {
		args = append(args[:len(args)-1], "-c", codexMCPOverride(s.mcp), "-")
	}
	c := s.cmd.Cmd(ctx, args...)
	c.Stdin = strings.NewReader(r.Prompt)
	stdout, stderr := &BoundedBuffer{Limit: 2 << 20}, &tailBuffer{limit: 64000}
	c.Stdout, c.Stderr = stdout, stderr
	runErr := c.Run()
	resp, decodeErr := decodeResponse(s.agent, stdout.Bytes())
	if runErr == nil && decodeErr == nil {
		return resp, nil
	}
	if limit := ClassifyLimit(s.agent, stdout.Bytes(), stderr.String(), runErr != nil); limit != nil && ctx.Err() == nil {
		return resp, limit
	}
	detail := strings.TrimSpace(redactTail(stderr.String()))
	if ctx.Err() != nil {
		return resp, fmt.Errorf("%s call interrupted: %w: %s", s.agent, ctx.Err(), detail)
	}
	if runErr == nil {
		return resp, fmt.Errorf("%w: %s", decodeErr, detail)
	}
	detail = cmp.Or(detail, redactTail(agentFailureMessage(stdout.Bytes())))
	return resp, fmt.Errorf("%s call failed (%w): %s", s.agent, runErr, detail)
}

func (s *Session) instructions() string { return filepath.Join(s.dir, "instructions.txt") }

// schemaPath writes schema to the working directory once and returns its
// path. Codex reads the schema from a file; the others take it inline.
func (s *Session) schemaPath(schema []byte) (string, error) {
	if s.agent != config.Codex {
		return "", nil
	}
	key := collected.Hash(schema)[:16]
	s.mu.Lock()
	defer s.mu.Unlock()
	if path, ok := s.schemas[key]; ok {
		return path, nil
	}
	path := filepath.Join(s.dir, "schema-"+key+".json")
	if err := os.WriteFile(path, schema, 0644); err != nil { // #nosec G306 -- a public schema a sandbox-user wrapper must read
		return "", err
	}
	s.schemas[key] = path
	return path, nil
}

// tailBuffer keeps the last limit bytes written to it and never fails a
// write, so an agent's diagnostics can't fail a call that answered, and their
// end, where the error is, is what's kept.
type tailBuffer struct {
	b     []byte
	limit int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2*t.limit {
		t.b = append([]byte(nil), t.b[len(t.b)-t.limit:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.b[max(0, len(t.b)-t.limit):]) }

// redactTail is the last 1200 characters of s, redacted.
func redactTail(s string) string {
	r := []rune(sessions.Redact(s))
	return string(r[max(0, len(r)-1200):])
}

// tokensOf reads a call's token counts from the usage its agent reported.
// Claude reports cache reads and writes beside input, the others inside it.
// Missing or inconsistent counts are unknown.
func tokensOf(agent string, raw []byte) collected.CallTokens {
	var u struct {
		Input        *int64 `json:"input_tokens"`
		Output       *int64 `json:"output_tokens"`
		Cached       int64  `json:"cached_input_tokens"`
		CacheWrite   int64  `json:"cache_write_input_tokens"`
		CacheRead    int64  `json:"cache_read_input_tokens"`
		CacheCreated int64  `json:"cache_creation_input_tokens"`
		Details      struct {
			Cached     int64 `json:"cached_tokens"`
			CacheWrite int64 `json:"cache_write_tokens"`
		} `json:"input_tokens_details"`
	}
	if json.Unmarshal(raw, &u) != nil || u.Input == nil || u.Output == nil {
		return collected.CallTokens{}
	}
	t := collected.CallTokens{Input: *u.Input, Output: *u.Output, CachedInput: max(u.Cached, u.Details.Cached), CacheWrite: max(u.CacheWrite, u.Details.CacheWrite)}
	if agent == config.Claude {
		t.CachedInput, t.CacheWrite = u.CacheRead, u.CacheCreated
		t.Input += u.CacheRead + u.CacheCreated
	}
	if t.Input < 0 || t.Output < 0 || t.CachedInput < 0 || t.CacheWrite < 0 || t.CachedInput+t.CacheWrite > t.Input {
		return collected.CallTokens{}
	}
	t.Known = true
	return t
}

// workDir makes an agent's working directory. An agent wrapper may run it as
// another local user (agents.<name>.args --as=PROFILE), so the directory is
// traverse-only for others and its files are readable; on macOS it is under
// /private/tmp, since the default TMPDIR has private per-user ancestors.
func workDir(prefix string) (string, error) {
	base := ""
	if runtime.GOOS == "darwin" {
		base = "/private/tmp"
	}
	dir, err := os.MkdirTemp(base, prefix)
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0711); err != nil { // #nosec G302 -- traverse-only for a sandbox-user wrapper
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}
