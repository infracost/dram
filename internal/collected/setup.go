package collected

import "time"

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
// hooks include.
type Config struct {
	CI      []CIHit  `json:"ci,omitzero"`
	Deny    []string `json:"deny,omitzero"`
	Hooks   []Hook   `json:"hooks,omitzero"`
	Managed string   `json:"managed,omitempty"`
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
