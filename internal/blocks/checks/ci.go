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

// ciRunsCheck is ci_runs in detection.code: supporting evidence, never a
// miss. Each session with a call the gate admits is one case, met when its
// project's CI names a tool, and not counted otherwise.
func ciRunsCheck(in *Input, gate Gate, params map[string]any) Result {
	var out Result
	seen := map[string]bool{}
	for _, t := range in.Turns {
		for _, c := range t.Calls {
			if seen[t.SessionID] || gate != nil && !gate(t, c) {
				continue
			}
			seen[t.SessionID] = true
			if ciRuns(params, Scope{Project: in.projects[t.SessionID].config}) {
				out.Counted = append(out.Counted, occurrenceOf(t, c))
			}
		}
	}
	return out
}
