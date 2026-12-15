// Package claudeplugin installs the Claude Code plugin from the release
// bundle that holds the running dram.
package claudeplugin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
)

type marketplace struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Repo string `json:"repo"`
	URL  string `json:"url"`
}

type installed struct {
	Enabled bool   `json:"enabled"`
	ID      string `json:"id"`
	Scope   string `json:"scope"`
	Version string `json:"version"`
}

const (
	marketplaceName = "dram"
	pluginID        = "dram@dram"
)

// ErrNoBundle means the running dram is not part of a release bundle.
var ErrNoBundle = errors.New("no release bundle")

var executable = os.Executable

// brewOpts are Homebrew's stable links to an installed bundle.
var brewOpts = []string{
	"/opt/homebrew/opt/dram/libexec",
	"/usr/local/opt/dram/libexec",
	"/home/linuxbrew/.linuxbrew/opt/dram/libexec",
}

// FindBundle returns the release bundle root for the running dram: the
// folder whose plugin/bin holds it, else an installed bundle whose copy has
// the same contents, for a dram copied onto PATH by install.sh or schedule on.
func FindBundle() (string, error) {
	self, err := executable()
	if err != nil {
		return "", fmt.Errorf("find the running dram: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	bin := filepath.Dir(self)
	plugin := filepath.Dir(bin)
	if root := filepath.Dir(plugin); filepath.Base(bin) == "bin" && filepath.Base(plugin) == "plugin" && isBundle(root) {
		// Homebrew's versioned Cellar folder goes on cleanup; its opt link stays.
		for _, opt := range brewOpts {
			if resolved, err := filepath.EvalSymlinks(opt); err == nil && resolved == root {
				return opt, nil
			}
		}
		return root, nil
	}
	for _, root := range Installed() {
		if sameFile(self, filepath.Join(root, "plugin", "bin", filepath.Base(self))) {
			return root, nil
		}
	}
	return "", ErrNoBundle
}

// Installed lists the release bundles in the places install.sh and Homebrew
// put them.
func Installed() []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".local", "share", "dram"))
	}
	out = append(out, brewOpts...)
	return slices.DeleteFunc(out, func(root string) bool { return !isBundle(root) })
}

// Install adds bundle as the dram marketplace, replacing one with another
// source, then installs the plugin or updates it.
func Install(ctx context.Context, bundle string) (*collected.PluginInstallResult, error) {
	if _, err := exec.LookPath("claude"); err != nil {
		return nil, errors.New("claude is not on PATH; install Claude Code, then run this again")
	}
	r := &collected.PluginInstallResult{Bundle: bundle}
	// Read before the marketplace step: removing a marketplace uninstalls its plugin.
	prev, err := userInstall(ctx)
	if err != nil {
		return nil, err
	}
	before := prev.Version
	r.PreviousVersion = before
	var markets []marketplace
	if err := claudeJSON(ctx, &markets, "plugin", "marketplace", "list", "--json"); err != nil {
		return nil, err
	}
	switch old := findMarketplace(markets); {
	case old == nil:
		if err := claude(ctx, "plugin", "marketplace", "add", bundle); err != nil {
			return nil, err
		}
	case sameDir(old.Path, bundle):
		if err := claude(ctx, "plugin", "marketplace", "update", marketplaceName); err != nil {
			return nil, err
		}
	default:
		r.ReplacedMarketplace = cmp.Or(old.Path, old.Repo, old.URL, "another source")
		// Only the user scope: an organization's managed or project marketplace stays.
		if err := claude(ctx, "plugin", "marketplace", "remove", marketplaceName, "--scope", "user"); err != nil {
			return nil, err
		}
		if err := claude(ctx, "plugin", "marketplace", "add", bundle); err != nil {
			restore := "Run dram plugin install again."
			if src := cmp.Or(old.Path, old.Repo, old.URL); src != "" {
				restore = "Restore it with:\n  claude plugin marketplace add " + src + "\n  claude plugin install " + pluginID
			}
			return nil, fmt.Errorf("%w\nThe old dram marketplace was removed, which uninstalled the plugin. %s", err, restore)
		}
	}
	now, err := userInstall(ctx)
	if err != nil {
		return nil, err
	}
	action := "install"
	if now.Version != "" {
		action = "update"
	}
	if err := claude(ctx, "plugin", action, pluginID, "--scope", "user"); err != nil {
		return nil, err
	}
	after, err := userInstall(ctx)
	if err != nil {
		return nil, err
	}
	r.Version, r.Disabled = after.Version, !after.Enabled
	if r.Version == "" {
		return nil, fmt.Errorf("claude plugin %s %s succeeded, but claude plugin list shows no %s at user scope", action, pluginID, pluginID)
	}
	switch {
	case before == "":
		r.Action = collected.PluginInstalled
	// A new marketplace folder at the same version still needs a restart.
	case before == r.Version && r.ReplacedMarketplace == "":
		r.Action = collected.PluginCurrent
	default:
		r.Action = collected.PluginUpdated
	}
	return r, nil
}

func isBundle(root string) bool {
	for _, f := range []string{filepath.Join(root, ".claude-plugin", "marketplace.json"), filepath.Join(root, "plugin", ".claude-plugin", "plugin.json")} {
		if info, err := os.Stat(f); err != nil || info.IsDir() {
			return false
		}
	}
	return true
}

func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	if err != nil || sa.Size() != sb.Size() {
		return false
	}
	da, err := os.ReadFile(a) // #nosec G304 -- the running executable
	if err != nil {
		return false
	}
	db, err := os.ReadFile(b) // #nosec G304 -- an installed bundle's copy of it
	return err == nil && bytes.Equal(da, db)
}

func sameDir(a, b string) bool {
	if a == "" {
		return false
	}
	resolve := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return fsutil.Absolute(p)
	}
	return resolve(a) == resolve(b)
}

func findMarketplace(markets []marketplace) *marketplace {
	for i := range markets {
		if markets[i].Name == marketplaceName {
			return &markets[i]
		}
	}
	return nil
}

// userInstall is the user-scope dram@dram row, or a zero row when there is none.
func userInstall(ctx context.Context) (installed, error) {
	var plugins []installed
	if err := claudeJSON(ctx, &plugins, "plugin", "list", "--json"); err != nil {
		return installed{}, err
	}
	for _, p := range plugins {
		// install and update act at user scope; another scope's row is not ours.
		if p.ID == pluginID && p.Scope == "user" {
			return p, nil
		}
	}
	return installed{}, nil
}

func claude(ctx context.Context, args ...string) error {
	_, err := run(ctx, args...)
	return err
}

func claudeJSON(ctx context.Context, out any, args ...string) error {
	b, err := run(ctx, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("read claude %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func run(ctx context.Context, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, "claude", args...) // #nosec G204 -- fixed claude subcommands; arguments are passed without a shell
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("claude %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()+stdout.String()))
	}
	return stdout.Bytes(), nil
}
