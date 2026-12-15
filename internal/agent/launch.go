package agent

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/config"
)

// Launch is an interactive session a recommendation's fix is sent to: the
// agent, the account it runs as and the directory it starts in.
type Launch struct {
	Agent, Label string
	Config       Config
	Dir          string
}

// sendFlags are the saved arguments a fix may be sent with, and whether each
// takes a value: a wrapper's --as, the model, effort and display. Any other
// flag, including one a later release adds, is refused.
var sendFlags = map[string]map[string]bool{
	config.Claude:  {"--as": true, "--model": true, "--effort": true, "--verbose": false},
	config.Codex:   {"--as": true, "-m": true, "--model": true, "-c": true, "--config": true, "--no-alt-screen": false},
	config.Copilot: {"--as": true, "--model": true, "--no-alt-screen": false, "--no-color": false},
}

// sendConfigKeys are the Codex -c keys a fix may be sent with.
var sendConfigKeys = []string{"model", "model_reasoning_effort", "model_reasoning_summary", "model_verbosity"}

// bypassEnv pre-approves Copilot's tools from the environment.
const bypassEnv = "COPILOT_ALLOW_ALL"

// SentPrompt is the prompt a fix is sent as. No agent can end its own
// interactive session, so it is asked to say when to leave.
func SentPrompt(fix string) string {
	return fix + "\n\nWhen the change is saved, tell me it is done and that I can exit this session to go back to " + config.CommandName + "."
}

// InteractiveArgs are the arguments that open agent on prompt in its own
// approval mode: the settings' arguments, the pinned mode, then the prompt.
// Saved arguments outside sendFlags are refused.
func InteractiveArgs(agent string, a Config, prompt string) ([]string, error) {
	if flag := refusedArg(agent, a.Args); flag != "" {
		return nil, fmt.Errorf("%s's saved arguments include %s; a fix is sent only with --as, the model, effort or display flags, so remove it from agents.%s.args or copy the prompt with %s recs fix", agent, flag, agent, config.CommandName)
	}
	args := slices.Clone(a.Args)
	switch agent {
	case config.Claude:
		return append(args, "--permission-mode", "manual", "--", prompt), nil
	case config.Codex:
		// A read-only sandbox, so no write under the home directory it starts
		// in is approved without asking.
		return append(args, "--ask-for-approval", "on-request", "--sandbox", "read-only", "--", prompt), nil
	case config.Copilot:
		// Copilot reads the prompt as -i's value, so one starting with a dash
		// could be taken for a flag.
		if strings.HasPrefix(prompt, "-") {
			return nil, fmt.Errorf("the fix prompt starts with a dash, which copilot would read as a flag")
		}
		return append(args, "--interactive", prompt), nil
	}
	return nil, fmt.Errorf("unsupported agent %s", agent)
}

// Interactive is the process that opens l's agent on fix, as SentPrompt
// words it, in this terminal. Unlike Command.Cmd it stays in the
// terminal's process group, so the agent can read the keyboard, and nothing
// kills it on a deadline.
func (l Launch) Interactive(fix string) (*exec.Cmd, error) {
	args, err := InteractiveArgs(l.Agent, l.Config, SentPrompt(fix))
	if err != nil {
		return nil, err
	}
	program, prefix, err := Executable(l.Config.Binary)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(program, append(prefix, args...)...) // #nosec G204 -- the agent executable the user chose; arguments are passed without a shell
	cmd.Dir = l.Dir
	cmd.Env = slices.DeleteFunc(agentEnv(l.Agent, l.Config), func(e string) bool { return strings.HasPrefix(e, bypassEnv+"=") })
	return cmd, nil
}

// refusedArg is the first of args a fix may not be sent with, or empty. A
// flag's value must follow it and not look like a flag.
func refusedArg(agent string, args []string) string {
	for i := 0; i < len(args); i++ {
		name, value, hasValue := strings.Cut(args[i], "=")
		takesValue, ok := sendFlags[agent][name]
		if !ok || hasValue && !takesValue {
			return name
		}
		if !takesValue {
			continue
		}
		if !hasValue {
			if i++; i == len(args) || strings.HasPrefix(args[i], "-") {
				return name
			}
			value = args[i]
		}
		if name != "-c" && name != "--config" {
			continue
		}
		if key, _, _ := strings.Cut(value, "="); !slices.Contains(sendConfigKeys, strings.TrimSpace(key)) {
			return name + " " + strings.TrimSpace(key)
		}
	}
	return ""
}
