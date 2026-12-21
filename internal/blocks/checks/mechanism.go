package checks

import (
	"fmt"
	"regexp"

	"github.com/infracost/dram/internal/collected"
)

// Scope is the configuration one session ran under: its agent's account
// config, and the project it worked in.
type Scope struct {
	Source  string
	Account collected.Config
	Project collected.Config
}

// Mechanism block names this package implements.
const (
	blockPermissionRule = "permission_rule"
	blockHookConfigured = "hook_configured"
	blockCIRuns         = "ci_runs"
)

// MechanismImplemented reports whether this build runs the named block as a
// continuous.mechanisms entry.
func MechanismImplemented(block string) bool {
	switch block {
	case blockPermissionRule, blockHookConfigured, blockCIRuns, blockRepoFileMatches:
		return true
	}
	return false
}

// mechanismVersions version each mechanism block's matching and its reading of
// setup. Bump one when either changes, so saved history earns no credit.
var mechanismVersions = map[string]int{
	blockPermissionRule:  1,
	blockHookConfigured:  1,
	blockCIRuns:          1,
	blockRepoFileMatches: 1,
}

// MechanismVersion is the check logic version of a mechanism block, or 0 for
// a block this build does not run.
func MechanismVersion(block string) int { return mechanismVersions[block] }

// Holds reports whether one continuous.mechanisms entry is in place for a
// session run under s. It reports false for ok for a block this build does
// not run.
func Holds(block string, params map[string]any, s Scope) (held, ok bool, err error) {
	switch block {
	case blockPermissionRule:
		held, err = permissionRule(params, s)
	case blockHookConfigured:
		held, err = hookConfigured(params, s)
	case blockCIRuns:
		held = ciRuns(params, s)
	case blockRepoFileMatches:
		held, err = fileHits(params, s)
	default:
		return false, false, nil
	}
	return held, true, err
}

// regexParam compiles a regex parameter, or returns nil when it is absent.
func regexParam(params map[string]any, key string) (*regexp.Regexp, error) {
	s, _ := params[key].(string)
	if s == "" {
		return nil, nil
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return nil, fmt.Errorf("%s %q: %w", key, s, err)
	}
	return re, nil
}

// strs reads a list parameter of strings, whichever list type the decoder
// gave it.
func strs(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		out := make([]string, 0, len(l))
		for _, one := range l {
			if s, ok := one.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
