package checks

import (
	"slices"
	"strings"

	"github.com/infracost/dram/internal/config"
)

// permissionRule holds when a Claude Code deny rule on the shell tool matches
// the pattern. The pattern runs over the rule's command, so Bash(x:*) is read
// as x. Codex rules are not read, so a Codex session is never held.
func permissionRule(params map[string]any, s Scope) (bool, error) {
	re, err := regexParam(params, "matches")
	if err != nil || re == nil {
		return false, err
	}
	if kind, _ := params["kind"].(string); kind != "deny" || s.Source != config.Claude {
		return false, nil
	}
	for _, rule := range slices.Concat(s.Account.Deny, s.Project.Deny) {
		cmd, ok := shellRule(rule)
		// Bash and Bash(*) deny every shell command, the pattern's included.
		if r := strings.TrimSpace(rule); r == "Bash" || cmd == "*" {
			return true, nil
		}
		if ok && re.MatchString(cmd) {
			return true, nil
		}
	}
	return false, nil
}

// shellRule is the command a Bash(...) rule names, without its trailing
// wildcard. A rule on another tool, or on all of Bash, names none.
func shellRule(rule string) (string, bool) {
	inner, ok := strings.CutPrefix(strings.TrimSpace(rule), "Bash(")
	if !ok || !strings.HasSuffix(inner, ")") {
		return "", false
	}
	inner = strings.TrimSuffix(inner, ")")
	inner = strings.TrimSuffix(inner, ":*")
	inner = strings.TrimSpace(strings.TrimSuffix(inner, " *"))
	return inner, inner != ""
}
