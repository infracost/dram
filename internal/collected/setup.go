package collected

import (
	"cmp"
	"time"
)

// Setup is the agent and repository configuration the mechanism checks read,
// as it was when read at ReadAt, not when the sessions ran. Accounts are keyed
// by agent config directory (SessionMeta.Root), projects by directory.
type Setup struct {
	Accounts map[string]Config `json:"accounts,omitzero"`
	Projects map[string]Config `json:"projects,omitzero"`
	ReadAt   time.Time         `json:"read_at"`
}

// Config is what one account or project sets up that a mechanism can be.
// Managed names the managed policy source a Claude account's deny rules and
// hooks include. Instructions says an instructions file is there, and
// UnscopedAllow that an allow rule names all of Bash; the rules themselves
// are not kept, because they can hold hosts, paths and tokens.
type Config struct {
	CI            []CIHit   `json:"ci,omitzero"`
	Deny          []string  `json:"deny,omitzero"`
	Hooks         []Hook    `json:"hooks,omitzero"`
	Managed       string    `json:"managed,omitempty"`
	Files         []FileHit `json:"files,omitzero"`
	Instructions  bool      `json:"instructions,omitempty"`
	UnscopedAllow bool      `json:"unscoped_allow,omitempty"`
}

// FileHit is a glob, and optionally a line regex, that at least one of the
// project's files matched. Which file, and what it holds, is not kept.
type FileHit struct {
	Glob     string `json:"glob"`
	Contains string `json:"contains,omitempty"`
}

// Compare orders hits by glob, then by contains.
func (h FileHit) Compare(o FileHit) int {
	return cmp.Or(cmp.Compare(h.Glob, o.Glob), cmp.Compare(h.Contains, o.Contains))
}

// Hook is one configured hook. Command is clipped and redacted.
type Hook struct {
	Command string `json:"command"`
	Event   string `json:"event"`
	Matcher string `json:"matcher,omitempty"`
}

// CIHit is a tool named in a CI or pre-commit file. The file itself is not
// kept.
type CIHit struct {
	Tool  string `json:"tool"`
	Where string `json:"where"`
}

// Where a CIHit was found.
const (
	CIGitHubActions = "github_actions"
	CIGitLab        = "gitlab_ci"
	CIPreCommit     = "pre_commit"
)
