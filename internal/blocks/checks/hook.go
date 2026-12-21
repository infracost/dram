package checks

import (
	"regexp"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/config"
)

// hookConfigured holds when a Claude Code hook on event covers one of the
// tools (Bash when tool is not set) and its command matches command_matches.
// A command_guard with no command_matches never holds: any shell hook, such
// as a rewrite hook, would count. Hook commands are clipped, so a long one
// can fail to match.
func hookConfigured(params map[string]any, s Scope) (bool, error) {
	re, err := regexParam(params, "command_matches")
	if err != nil || re == nil {
		return false, err
	}
	if kind, _ := params["kind"].(string); kind != "command_guard" || s.Source != config.Claude {
		return false, nil
	}
	event, _ := params["event"].(string)
	tools := toolsOf(params)
	for _, h := range slices.Concat(s.Account.Hooks, s.Project.Hooks) {
		if (event == "" || h.Event == event) && slices.ContainsFunc(tools, func(t string) bool { return covers(h.Matcher, t) }) && re.MatchString(h.Command) {
			return true, nil
		}
	}
	return false, nil
}

// toolsOf reads a mechanism's tool parameter: one tool name or several
// joined by |, and Bash when it is not set.
func toolsOf(params map[string]any) []string {
	tool, _ := params["tool"].(string)
	var out []string
	for t := range strings.SplitSeq(tool, "|") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return []string{"Bash"}
	}
	return out
}

// covers reports whether a hook's matcher includes tool: empty and * match
// every tool, anything else is a regex over the tool name.
func covers(matcher, tool string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	re, err := regexp.Compile("^(?:" + matcher + ")$")
	return err == nil && re.MatchString(tool)
}
