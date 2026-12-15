// Package config reads and writes the saved settings and resolves where agent
// history is collected from.
package config

import (
	"os"
	"path/filepath"
)

// CommandName is how user-facing hints refer to this command.
const CommandName = "dram"

// DefaultStateDir is infracost/dram under the user config directory. When
// there is none it returns infracost/dram relative to the working directory,
// with the error.
func DefaultStateDir() (string, error) {
	base, err := os.UserConfigDir()
	return filepath.Join(base, "infracost", "dram"), err
}

func ServiceDir(state string) string { return filepath.Join(state, "service") }
