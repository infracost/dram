package checks

import (
	"regexp"
	"slices"

	"github.com/infracost/dram/internal/config"
)

// hookConfigured holds when a Claude Code hook on event covers the shell tool
// and its command matches command_matches. A command_guard with no
// command_matches never holds: any shell hook, such as a rewrite hook, would
// count. Hook commands are clipped, so a long one can fail to match.
func hookConfigured(params map[string]any, s Scope) (bool, error) {
	re, err := regexParam(params, "command_matches")
	if err != nil || re == nil {
		return false, err
	}
	if kind, _ := params["kind"].(string); kind != "command_guard" || s.Source != config.Claude {
		return false, nil
	}
	event, _ := params["event"].(string)
	for _, h := range slices.Concat(s.Account.Hooks, s.Project.Hooks) {
		if (event == "" || h.Event == event) && coversShell(h.Matcher) && re.MatchString(h.Command) {
			return true, nil
		}
	}
	return false, nil
}

// coversShell reports whether a hook's matcher includes the Bash tool: empty
// and * match every tool, anything else is a regex over the tool name.
func coversShell(matcher string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	re, err := regexp.Compile("^(?:" + matcher + ")$")
	return err == nil && re.MatchString("Bash")
}
