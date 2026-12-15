package config

import (
	"fmt"
	"os"
	"runtime"

	"github.com/infracost/dram/internal/fsutil"
)

// Managed is what an administrator decided for this machine. It is read from
// a file only an administrator can write, never from saved settings.
type Managed struct {
	Packs ManagedPacks `json:"packs"`
	// Path is the file this was read from, named in a skip reason so the
	// person knows the decision was not theirs to change.
	Path string `json:"-"`
}

// ManagedPacks is the packs section of the managed file.
type ManagedPacks struct {
	// BlockAdded skips every pack not built into this CLI. It beats Allow
	// and any opt-in the person has saved.
	BlockAdded bool `json:"block_added"`
	// Allow are repository identities added to the built-in allow-list, so
	// an organization's own packs load without a per-person opt-in.
	Allow []string `json:"allow"`
}

// managedPaths are where the CLI reads the managed file, one per OS. A test
// replaces it.
var managedPaths = map[string]string{
	"darwin":  "/Library/Application Support/Dram/managed-settings.json",
	"linux":   "/etc/dram/managed-settings.json",
	"windows": `C:\Program Files\Dram\managed-settings.json`,
}

// LoadManaged reads the managed file, or the zero value when there is none.
// A file that will not parse is an error, not a fallback to permitting.
func LoadManaged() (Managed, error) {
	var m Managed
	p := managedPaths[runtime.GOOS]
	if p == "" {
		return m, nil
	}
	err := fsutil.ReadJSON(p, &m)
	if os.IsNotExist(err) {
		return Managed{}, nil
	}
	if err != nil {
		return Managed{}, fmt.Errorf("%s: %w", p, err)
	}
	m.Path = p
	return m, nil
}
