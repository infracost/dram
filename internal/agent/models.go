package agent

import (
	"path/filepath"
	"slices"

	"github.com/infracost/dram/internal/fsutil"
)

// CodexModel is the Codex model reviews use: gpt-6-luna when Codex's local
// model cache lists it, else gpt-5.6-luna.
func CodexModel(configDir string) string {
	configDir, _ = codexHome(configDir)
	type model struct {
		Slug string `json:"slug"`
	}
	var cache struct{ Models []model }
	// An unreadable cache lists nothing, which selects the default.
	_ = fsutil.ReadJSON(filepath.Join(configDir, "models_cache.json"), &cache)
	if slices.Contains(cache.Models, model{"gpt-6-luna"}) {
		return "gpt-6-luna"
	}
	return "gpt-5.6-luna"
}
