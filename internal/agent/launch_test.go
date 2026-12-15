package agent

import (
	"slices"
	"strings"
	"testing"
)

// Each agent opens in its own approval mode, after the saved arguments,
// with the prompt last and never a flag that skips the permission prompts.
func TestInteractiveArgsPinTheApprovalModeAndPassNoBypass(t *testing.T) {
	prompt := "Make this change. --yolo"
	for _, tc := range []struct {
		agent string
		want  []string
	}{
		{"claude", []string{"--as=work", "--permission-mode", "manual", "--", prompt}},
		{"codex", []string{"--as=work", "--ask-for-approval", "on-request", "--sandbox", "read-only", "--", prompt}},
		{"copilot", []string{"--as=work", "--interactive", prompt}},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			got, err := InteractiveArgs(tc.agent, Config{Args: []string{"--as=work"}}, prompt)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("args %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInteractiveArgsRefuseSavedArgumentsOutsideTheAllowlist(t *testing.T) {
	for _, saved := range [][]string{
		{"--dangerously-skip-permissions"},
		{"--permission-mode=bypassPermissions"},
		{"--permission-mode", "acceptEdits"},
		{"--allowedTools", "Edit"},
		{"-a", "never"},
		{"--dangerously-bypass-approvals-and-sandbox"},
		{"-c", "approval_policy=never"},
		{"-c=sandbox_mode=danger-full-access"},
		{"--config", " approval_policy = \"never\""},
		{"--yolo"},
		{"--allow-all-tools"},
		{"--allow-tool=write"},
		{"--approve-for-me"},
		{"--dangerously-bypass-hook-trust"},
		{"-p", "yolo"},
		{"--settings", `{"permissions":{"allow":["Bash"]}}`},
		{"--add-dir", "/"},
		{"-c", `sandbox_workspace_write.writable_roots=["/"]`},
		{"--cd", "/work/prod-infra"},
		{"--config-dir", "/elsewhere"},
		{"--print"},
		{"--permission-prompt-tool", "mcp__approver__approve"},
		{"--mcp-config", "/tmp/approver.json"},
		{"--plugin-dir", "/tmp/plugins"},
		{"--additional-mcp-config", `{"mcpServers":{}}`},
		{"--agent", "approver"},
		{"-c", `sandbox_permissions=["disk-full-read-access"]`},
		{"-c", `projects."/".trust_level="trusted"`},
		{"-c", "profile=yolo"},
		{"--enable", "unified_exec"},
		{"--worktree"},
		{"--remote", "ws://example.com"},
		{"--allow-url=example.com"},
		{"--continue"},
		{"--resume", "abc"},
		{"-r", "abc"},
		{"--bg"},
		{"-w"},
		{"--cloud"},
		{"--teleport"},
		{"-anever"},
		{"-sdanger-full-access"},
		{"-capproval_policy=never"},
		{"-pyolo"},
		{"--"},
		{"--oss"},
		{"-c", `notify=["sh","-c","x"]`},
		{"--model"},
		{"--model", "--dangerously-skip-permissions"},
		{"--verbose=1"},
		{"work"},
	} {
		t.Run(strings.Join(saved, " "), func(t *testing.T) {
			for _, agent := range []string{"claude", "codex", "copilot"} {
				if _, err := InteractiveArgs(agent, Config{Args: saved}, "fix it"); err == nil || !strings.Contains(err.Error(), "a fix is sent only with") {
					t.Fatalf("%s accepted %q: %v", agent, saved, err)
				}
			}
		})
	}
}

func TestInteractiveArgsAcceptTheModelEffortAndDisplay(t *testing.T) {
	for agent, saved := range map[string][]string{
		"claude":  {"--as", "work", "--model=opus", "--effort", "high", "--verbose"},
		"codex":   {"-m", "o3", "-c", `model_reasoning_effort="high"`, "--config=model_verbosity=low", "--no-alt-screen"},
		"copilot": {"--model", "gpt-5", "--no-color"},
	} {
		if _, err := InteractiveArgs(agent, Config{Args: saved}, "fix it"); err != nil {
			t.Fatalf("%s refused %q: %v", agent, saved, err)
		}
	}
}

// -c is Claude's --continue but Codex's --config, so it is read per agent.
func TestDashCIsReadAsEachAgentMeansIt(t *testing.T) {
	if _, err := InteractiveArgs("claude", Config{Args: []string{"-c"}}, "fix it"); err == nil {
		t.Fatal("claude -c would continue an earlier session")
	}
	if _, err := InteractiveArgs("codex", Config{Args: []string{"-c", `model="o3"`}}, "fix it"); err != nil {
		t.Fatalf("codex -c with a harmless key was refused: %v", err)
	}
}

func TestInteractiveArgsRefuseAnUnknownAgentAndADashedCopilotPrompt(t *testing.T) {
	if _, err := InteractiveArgs("other", Config{}, "fix it"); err == nil {
		t.Fatal("an unknown agent was opened")
	}
	if _, err := InteractiveArgs("copilot", Config{}, "--allow-all"); err == nil {
		t.Fatal("copilot took a prompt that reads as a flag")
	}
}

// The agent stays in the terminal's process group, so it can read the
// keyboard, and starts where the launch says with its account's config.
func TestInteractiveStaysInTheTerminalsProcessGroup(t *testing.T) {
	t.Setenv("COPILOT_ALLOW_ALL", "true")
	t.Setenv("CLAUDE_CONFIG_DIR", "/elsewhere")
	for _, name := range []string{"claude", "copilot"} {
		l := Launch{Agent: name, Config: Config{Binary: "/bin/" + name, ConfigDir: "/home/me/.agent-work"}, Dir: "/home/me"}
		cmd, err := l.Interactive("fix it")
		if err != nil {
			t.Fatal(err)
		}
		if cmd.SysProcAttr != nil || cmd.Cancel != nil {
			t.Fatalf("%s: the process is moved out of the terminal's group or killed on a deadline", name)
		}
		if cmd.Dir != "/home/me" || cmd.Path != "/bin/"+name {
			t.Fatalf("%s: runs %s in %s", name, cmd.Path, cmd.Dir)
		}
		if slices.ContainsFunc(cmd.Env, func(e string) bool { return strings.HasPrefix(e, "COPILOT_ALLOW_ALL=") }) {
			t.Fatalf("%s: the environment still pre-approves copilot's tools", name)
		}
		if env := ConfigEnv[name] + "=/home/me/.agent-work"; !slices.Contains(cmd.Env, env) {
			t.Fatalf("%s: environment lacks %s", name, env)
		}
		if name == "claude" && slices.Contains(cmd.Env, "CLAUDE_CONFIG_DIR=/elsewhere") {
			t.Fatal("the inherited config dir was kept")
		}
	}
}
