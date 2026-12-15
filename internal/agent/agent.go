// Package agent runs and probes the agent CLIs (Claude Code, Codex and
// Copilot) and tracks their plan and rate limits.
package agent

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
)

// Config is how one agent CLI is run for reviews.
type Config struct {
	Binary, ConfigDir, Model string
	Args                     []string
	// StandardConfig runs the agent with its standard config directory,
	// ignoring CLAUDE_CONFIG_DIR, CODEX_HOME or COPILOT_HOME in the
	// environment. Set for history in the standard location (~/.claude).
	StandardConfig bool `json:",omitempty"`
}

// ConfigEnv names the variable each agent reads its config directory from.
var ConfigEnv = map[string]string{config.Claude: "CLAUDE_CONFIG_DIR", config.Codex: "CODEX_HOME", config.Copilot: "COPILOT_HOME"}

// codexHome is dir, else CODEX_HOME, else ~/.codex. It fails only when the
// user's home directory is needed and cannot be found.
func codexHome(dir string) (string, error) {
	dir = cmp.Or(dir, os.Getenv(ConfigEnv[config.Codex]))
	if dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".codex"), err
}

// AccountContext fingerprints the account an agent runs as.
func AccountContext(a Config, agent string) string {
	value := os.Getenv(ConfigEnv[agent])
	if a.StandardConfig {
		value = ""
	}
	if a.ConfigDir != "" {
		value = a.ConfigDir
	}
	// The binary is left out, since an auto-update would change the account
	// and lose its saved plan-limit pause; its arguments are kept, since a
	// wrapper's --as=PROFILE runs it as another user.
	fingerprint := value + "\x00" + os.Getenv("HOME") + "\x00" + strings.Join(a.Args, "\x00")
	for _, name := range []string{"config.toml", "settings.json"} {
		if b, e := os.ReadFile(filepath.Join(value, name)); value != "" && e == nil { // #nosec G304 G703 -- the agent config directory chosen for this account
			fingerprint += collected.Hash(b)
		}
	}
	return collected.Hash([]byte(fingerprint))
}
