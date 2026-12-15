package checks

import (
	"slices"
	"strings"
)

// ciRuns holds when the project's CI or pre-commit files name one of tools,
// in one of where when the pattern narrows it.
func ciRuns(params map[string]any, s Scope) bool {
	tools, where := strs(params["tools"]), strs(params["where"])
	for _, hit := range s.Project.CI {
		if len(where) > 0 && !slices.Contains(where, hit.Where) {
			continue
		}
		if slices.ContainsFunc(tools, func(t string) bool { return strings.EqualFold(t, hit.Tool) }) {
			return true
		}
	}
	return false
}
