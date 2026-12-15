package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
)

func TestAgentRoutingAndEnvelope(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "copilot"} {
		args, err := agentArgs(agent, Request{Model: "explicit-model", Schema: []byte("{}")}, "schema.json", "instructions.txt")
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "explicit-model") || strings.Contains(joined, "--allow-all") || strings.Contains(joined, "--dangerously") {
			t.Fatal(args)
		}
	}
	fixture := validSemantic()
	for agent, envelope := range map[string]string{"codex": `{"type":"item.completed","item":{"type":"agent_message","text":` + collected.Encode(fixture) + `}}` + "\n" + `{"type":"turn.completed","usage":{"input_tokens":12,"output_tokens":3}}`, "claude": `{"type":"result","result":` + collected.Encode(fixture) + `,"modelUsage":{"actual-model":{"inputTokens":12}}}`, "copilot": `{"type":"assistant.message","data":{"content":` + collected.Encode(fixture) + `}}`} {
		r, err := decodeResponse(agent, []byte(envelope))
		if agent == "codex" && r.Tokens.Input != 12 {
			t.Fatal("lost final usage event", r)
		}
		if err != nil || string(r.Output) != fixture {
			t.Fatal(agent, r, err)
		}
	}
	if _, err := decodeResponse("codex", []byte(`{"type":"item.started","item":{"type":"command_execution"}}`)); err == nil {
		t.Fatal("tool execution accepted")
	}
	// Fields of an unexpected type read as unset rather than failing the call.
	r, err := decodeResponse("claude", []byte(`"banner"`+"\n"+`{"type":"result","model":7,"usage":"none","structured_output":{"cases": []}}`))
	if err != nil || string(r.Output) != `{"cases": []}` || r.Tokens.Known {
		t.Fatal(r, err)
	}
}
func TestCapabilityFailureIncludesDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	binary := filepath.Join(t.TempDir(), "wrapper")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho 'cannot access working directory: private parent' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := runOnce(context.Background(), "claude", Config{Binary: binary, Model: "fixture"}, Request{Model: "fixture", Schema: []byte(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)})
	var preflight *PreflightError
	if !errors.As(err, &preflight) || !strings.Contains(err.Error(), "cannot access working directory") {
		t.Fatal(err)
	}
}

func TestCodexFailureEventExplainsAnEmptyStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	binary := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\n[ \"$1\" = mcp ] && { echo '[]'; exit 0; }\n[ \"$2\" = --help ] && { echo '--ephemeral --json --sandbox --output-schema'; exit 0; }\necho '{\"type\":\"thread.started\"}'\necho '{\"type\":\"error\",\"message\":\"stream disconnected\"}'\necho '{\"type\":\"turn.failed\",\"error\":{\"message\":\"{\\\"type\\\":\\\"error\\\",\\\"error\\\":{\\\"message\\\":\\\"unexpected status 401 Unauthorized\\\"}}\"}}'\nexit 1\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := runOnce(context.Background(), "codex", Config{Binary: binary, Model: "fixture"}, Request{Model: "fixture", Prompt: "test", Schema: []byte(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)})
	if err == nil || !strings.HasSuffix(err.Error(), "(exit status 1): unexpected status 401 Unauthorized") {
		t.Fatal(err)
	}
}

func TestEmptySchemaIsRefusedBeforeLaunch(t *testing.T) {
	_, err := (&Session{agent: "claude"}).Run(context.Background(), Request{Model: "fixture", Prompt: "test"})
	if err == nil || !strings.Contains(err.Error(), "no answer schema") {
		t.Fatal(err)
	}
}

func TestAgentTimeoutPreservesDiagnosticsAndCause(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	binary := filepath.Join(t.TempDir(), "fake-agent")
	script := "#!/bin/sh\ncase \"$*\" in *--help*) echo '--model --output-format --safe-mode --no-session-persistence --tools --json-schema'; exit 0;; esac\ncat >/dev/null\necho 'upstream connection stalled' >&2\nsleep 10\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	// Run it once so macOS's first-run scan is not charged to the timeout.
	if err := exec.Command(binary, "--help").Run(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := runOnce(ctx, "claude", Config{Binary: binary, Model: "fixture"}, Request{Model: "fixture", Prompt: "test", Schema: []byte(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "upstream connection stalled") {
		t.Fatal(err)
	}
}

// Claude rejects --strict-mcp-config under an enterprise MCP config; analysis
// must still deny MCP tools there.
func TestClaudeArgsUnderManagedMCPConfig(t *testing.T) {
	paths := claudeManagedMCPPaths
	t.Cleanup(func() { claudeManagedMCPPaths = paths })
	managed := filepath.Join(t.TempDir(), "managed-mcp.json")
	for _, tc := range []struct {
		present      bool
		want, reject string
	}{{false, "--strict-mcp-config", "--no-such-flag"}, {true, "--disallowedTools", "--strict-mcp-config"}} {
		if tc.present {
			if err := os.WriteFile(managed, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		claudeManagedMCPPaths = map[string]string{runtime.GOOS: managed}
		args, err := agentArgs("claude", Request{Model: "m"}, "", "")
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, tc.want) || strings.Contains(joined, tc.reject) || !strings.Contains(joined, "--safe-mode") || !strings.Contains(joined, `--tools  `) {
			t.Fatalf("managed=%v: %s", tc.present, joined)
		}
		if !strings.Contains(joined, "--disallowedTools mcp__*") {
			t.Fatalf("mcp tools not denied: %s", joined)
		}
	}
}

func TestCodexRunsInAnEmptyWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	record := filepath.Join(dir, "cwd.txt")
	project := filepath.Join(dir, "project")
	if err := os.MkdirAll(filepath.Join(project, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "codex")
	script := "#!/bin/sh\ncase \"$*\" in *--help*) echo '--ephemeral --json --sandbox --output-schema'; exit 0;; *'mcp list'*) echo '[]'; exit 0;; esac\ncat >/dev/null\n{ pwd; ls -A; } > " + record + "\necho '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"{}\"}}'\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", filepath.Join(dir, "home"))
	if _, err := runOnce(context.Background(), "codex", Config{Binary: binary, Model: "fixture"}, Request{Model: "fixture", Prompt: "test", Schema: []byte(`{"type":"object"}`)}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	// It runs in the run's own directory, which holds only its instructions
	// and schema.
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if lines[0] == project || len(lines) != 3 || lines[1] != "instructions.txt" || !strings.HasPrefix(lines[2], "schema-") {
		t.Fatalf("codex ran in %q", b)
	}
	if _, err := os.Stat(lines[0]); !os.IsNotExist(err) {
		t.Fatalf("working directory %s left behind", lines[0])
	}
}

func TestCodexMCPOverrideQuotesNames(t *testing.T) {
	got := codexMCPOverride([]string{"we\"ird\\name.x", "linear", "quoted.name"})
	want := `mcp_servers={"linear"={enabled=false},"quoted.name"={enabled=false},"we\"ird\\name.x"={enabled=false}}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// fakeCodex writes a codex stand-in: --help lists the flags analysis needs,
// `mcp list` runs listing (counted in calls), `-c ... mcp list` runs probe
// (default: accept), and exec records its arguments.
func fakeCodex(t *testing.T, listing string, probe ...string) (binary, args, calls string) {
	t.Helper()
	dir := t.TempDir()
	binary, args, calls = filepath.Join(dir, "codex"), filepath.Join(dir, "args.txt"), filepath.Join(dir, "calls.txt")
	check := "echo '[]'"
	if len(probe) > 0 {
		check = probe[0]
	}
	script := "#!/bin/sh\ncase \"$*\" in\n*--help*) echo '--ephemeral --json --sandbox --output-schema'; exit 0;;\n'mcp list'*) echo x >> " + calls + "\n" + listing + "\nexit\n;;\n'-c '*' mcp list'*) " + check + "\nexit\n;;\nesac\ncat >/dev/null\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > " + args + "\necho '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"{}\"}}'\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary, args, calls
}

func TestCodexDisablesTheServersCodexLists(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	jsonList := `[{"name":"linear","enabled":true},{"name":"my server","enabled":true},{"name":"we\\"ird\\\\name.x","enabled":true}]`
	for _, tc := range []struct {
		name, listing, want, refusal string
	}{
		{"json", "echo '" + jsonList + "'", `mcp_servers={"linear"={enabled=false},"my server"={enabled=false},"we\"ird\\name.x"={enabled=false}}`, ""},
		{"no json flag", "if [ \"$3\" = --json ]; then echo 'error: unexpected argument' >&2; exit 2; fi; printf 'Name  Command\\nmy server  run\\n'", "", "unexpected argument"},
		{"not json", "echo 'Name  Command'", "", "invalid character"},
		{"no servers", "echo '[]'", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary, argsFile, _ := fakeCodex(t, tc.listing)
			t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), tc.name))
			_, err := runOnce(context.Background(), "codex", Config{Binary: binary, Model: "fixture"}, Request{Model: "fixture", Prompt: "test", Schema: []byte(`{"type":"object"}`)})
			if tc.refusal == "" && err != nil || tc.refusal != "" && (err == nil || !strings.Contains(err.Error(), tc.refusal)) {
				t.Fatalf("a review runs only once Codex's servers are listed, and a refusal says why: %v", err)
			}
			b, err := os.ReadFile(argsFile)
			if tc.refusal != "" && os.IsNotExist(err) {
				b, err = nil, nil
			}
			if err != nil {
				t.Fatal(err)
			}
			overrides := []string{}
			for _, a := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(a, "mcp_servers") {
					overrides = append(overrides, a)
				}
			}
			if tc.want == "" && len(overrides) != 0 || tc.want != "" && (len(overrides) != 1 || overrides[0] != tc.want) {
				t.Fatalf("overrides %q, want %q", overrides, tc.want)
			}
		})
	}
}

func TestCodexRefusesServersItWontTurnOff(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	listing := `echo '[{"name":"linear"},{"name":"from-plugin"},{"name":"notion"}]'`
	probe := `case "$*" in *from-plugin*) echo 'invalid transport' >&2; exit 1;; esac; echo '[]'`
	binary, _, _ := fakeCodex(t, listing, probe)
	names, err := codexMCPServers(context.Background(), Command{Program: binary, Env: []string{"CODEX_HOME=" + t.TempDir()}})
	if err == nil || !strings.Contains(err.Error(), "from-plugin") || strings.Contains(err.Error(), "linear") {
		t.Fatalf("a server Codex won't turn off stops the review, by name: names %v, err %v", names, err)
	}
}

func TestCodexListingHasOneTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	saved := codexListTimeout
	codexListTimeout = 200 * time.Millisecond
	defer func() { codexListTimeout = saved }()
	binary, _, calls := fakeCodex(t, "exec sleep 5")
	// macOS scans a new executable on its first run, which can take longer
	// than the timeout; run it once so the timed listing starts promptly.
	if err := exec.Command(binary, "--help").Run(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := codexMCPServers(context.Background(), Command{Program: binary, Env: []string{"CODEX_HOME=" + t.TempDir()}}); err == nil {
		t.Fatal("a hung listing succeeded")
	}
	listed, _ := os.ReadFile(calls)
	if took := time.Since(start); took > 2*time.Second || strings.Count(string(listed), "x") != 1 {
		t.Fatalf("took %v over %d listings", took, strings.Count(string(listed), "x"))
	}
}

func validSemantic() string {
	return `{"cases":[{"title":"Add command","summary":"Implementation checked locally","limitations":"Acceptance unknown","work_kind":"unknown","references":[],"findings":[{"dimension":"direction","level":2,"rationale":"The person stated the goal and a constraint","citations":[{"id":"u","quote":"keep the flag names stable"}]},{"dimension":"oversight","level":2,"rationale":"The person required recorded test output, which passed","citations":[{"id":"u","quote":"show me the PASS output"},{"id":"t","quote":"PASS all tests"}]}]}]}`
}

// runOnce opens agent for one request, as a run would, and closes it.
func runOnce(ctx context.Context, agent string, c Config, r Request) (Response, error) {
	s, err := Open(ctx, agent, c)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = s.Close() }()
	return s.Run(ctx, r)
}

func TestNoAnswerNamesAShortListOfEventTypes(t *testing.T) {
	events := strings.Repeat(`{"type":"ab"}`+"\n", 100000) + `{"type":"` + strings.Repeat("x", 5000) + `"}`
	_, err := decodeResponse("codex", []byte(events))
	if err == nil {
		t.Fatal("no answer is an error")
	}
	if len(err.Error()) > 400 {
		t.Fatalf("the error stays short however much the agent printed: %d bytes", len(err.Error()))
	}
}

// Copilot deprecated --config-dir for COPILOT_HOME, so each agent gets its
// directory from the environment, replacing an inherited one.
func TestEachAgentGetsItsDirectoryFromTheEnvironment(t *testing.T) {
	t.Setenv("COPILOT_HOME", "/elsewhere")
	t.Setenv("CODEX_HOME", "/elsewhere")
	for agent, home := range map[string]string{"copilot": "COPILOT_HOME", "codex": "CODEX_HOME"} {
		got := agentEnv(agent, Config{ConfigDir: "/work"})
		if !slices.Contains(got, home+"=/work") || slices.Contains(got, home+"=/elsewhere") {
			t.Fatalf("%s: %s is the configured directory only", agent, home)
		}
	}
	if args, _ := agentArgs("copilot", Request{Model: "m", Schema: []byte("{}")}, "", ""); slices.Contains(args, "--config-dir") || slices.Contains(args, "--no-remote") {
		t.Fatalf("Copilot gets no flag it deprecated or removed: %v", args)
	}
}

func TestARequestCanSetItsEffort(t *testing.T) {
	claude, _ := agentArgs("claude", Request{Model: "m", Effort: "high", Schema: []byte("{}")}, "", "")
	if i := slices.Index(claude, "--effort"); i < 0 || claude[i+1] != "high" {
		t.Fatalf("claude %q", claude)
	}
	codex, _ := agentArgs("codex", Request{Model: "m", Effort: "high", Schema: []byte("{}")}, "s.json", "i.txt")
	if !slices.Contains(codex, `model_reasoning_effort="high"`) {
		t.Fatalf("codex %q", codex)
	}
}
