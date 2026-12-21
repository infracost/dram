package checks

import (
	"slices"
	"strings"

	"github.com/infracost/dram/internal/config"
)

// permissionRule holds when a Claude Code deny rule on one of the tools (Bash
// when tool is not set) matches the pattern. The pattern runs over the rule's
// argument, so Bash(x:*) is read as x. A rule on all of a tool holds only for
// that tool. Codex rules are not read, so a Codex session is never held.
func permissionRule(params map[string]any, s Scope) (bool, error) {
	re, err := regexParam(params, "matches")
	if err != nil || re == nil {
		return false, err
	}
	if kind, _ := params["kind"].(string); kind != "deny" || s.Source != config.Claude {
		return false, nil
	}
	tools := toolsOf(params)
	for _, rule := range slices.Concat(s.Account.Deny, s.Project.Deny) {
		for _, tool := range tools {
			arg, whole := ToolRule(rule, tool)
			// Bash and Bash(*) deny every shell command, the pattern's included.
			if whole || (arg != "" && re.MatchString(arg)) {
				return true, nil
			}
		}
	}
	return false, nil
}

// ToolRule is the argument a Tool(...) rule names, and whether the rule
// covers all of tool. A Bash rule's trailing wildcard is dropped. A rule on
// another tool names nothing.
func ToolRule(rule, tool string) (string, bool) {
	r := strings.TrimSpace(rule)
	if r == tool {
		return "", true
	}
	inner, ok := strings.CutPrefix(r, tool+"(")
	if !ok || !strings.HasSuffix(inner, ")") {
		return "", false
	}
	inner = strings.TrimSuffix(inner, ")")
	if tool == "Bash" {
		inner = strings.TrimSuffix(inner, ":*")
	}
	if strings.TrimSpace(inner) == "*" {
		return "", true
	}
	if tool == "Bash" {
		inner = strings.TrimSuffix(inner, " *")
	}
	return strings.TrimSpace(inner), false
}
