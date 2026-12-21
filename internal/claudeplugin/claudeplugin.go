// Package claudeplugin installs the Claude Code plugin from the release
// bundle that holds the running dram, and removes it.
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
	"sync"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/inventory"
)

// Claude is one Claude Code and the folder it keeps its settings in. The zero
// value is the claude on PATH with the folder the environment gives it.
type Claude struct {
	// Binary is the claude executable; empty means the one on PATH.
	Binary string
	// ConfigDir is the Claude Code folder to act on, for a person with more
	// than one profile; empty leaves the environment as it is.
	ConfigDir string
}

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

// ID is the plugin as Claude Code names it: the plugin, then the marketplace
// that lists it.
const ID = "dram@dram"

const (
	marketplaceName = "dram"
	// commandTimeout bounds one claude command, so a Claude Code that hangs
	// can't hold its caller for good.
	commandTimeout = 2 * time.Minute
)

// ErrNoBundle means the running dram is not part of a release bundle.
var ErrNoBundle = errors.New("no release bundle")

var executable = os.Executable

var machineManaged = sync.OnceValue(inventory.ReadManaged)

// Managed reports whether the organization's managed settings for the Claude
// Code at configDir turn the plugin on from a marketplace this machine has.
// An unreadable policy is not managed: Claude Code can't apply it either.
// Tests replace it.
var Managed = func(configDir string) bool {
	inv, _ := machineManaged().For(configDir)
	dir := inv.MarketplaceDir(marketplaceName)
	return inv.TurnsOn(ID) && (dir == "" || isBundle(dir))
}

// brewOpts are Homebrew's stable links to an installed bundle.
var brewOpts = []string{
	"/opt/homebrew/opt/dram/libexec",
	"/usr/local/opt/dram/libexec",
	"/home/linuxbrew/.linuxbrew/opt/dram/libexec",
}

// FindBundle returns the release bundle root for the running dram: the
// folder whose plugin/bin holds it, a clone of the repository whose bin holds
// it, else an installed bundle whose copy has the same contents, for a dram
// copied onto PATH by install.sh or schedule on.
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
	// A clone is trusted on its location alone, so it has to be the
	// person's own: a build run from a shared folder must not pick up a
	// plugin someone else put beside it.
	if root := filepath.Dir(bin); filepath.Base(bin) == "bin" && isBundle(root) && ownFolder(root) && ownFolder(filepath.Join(root, "plugin")) {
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
func (c Claude) Install(ctx context.Context, bundle string) (*collected.PluginInstallResult, error) {
	if c.Binary == "" {
		if _, err := exec.LookPath("claude"); err != nil {
			return nil, errors.New("claude is not on PATH; install Claude Code, then run this again")
		}
	}
	r := &collected.PluginInstallResult{Bundle: bundle}
	// Read before the marketplace step: removing a marketplace uninstalls its plugin.
	prev, err := c.userInstall(ctx)
	if err != nil {
		return nil, err
	}
	before := prev.Version
	r.PreviousVersion = before
	var markets []marketplace
	if err := c.claudeJSON(ctx, &markets, "plugin", "marketplace", "list", "--json"); err != nil {
		return nil, err
	}
	switch old := findMarketplace(markets); {
	case old == nil:
		if err := c.claude(ctx, "plugin", "marketplace", "add", bundle); err != nil {
			return nil, err
		}
	case sameDir(old.Path, bundle):
		if err := c.claude(ctx, "plugin", "marketplace", "update", marketplaceName); err != nil {
			return nil, err
		}
	default:
		r.ReplacedMarketplace = cmp.Or(old.Path, old.Repo, old.URL, "another source")
		// Only the user scope: an organization's managed or project marketplace stays.
		if err := c.claude(ctx, "plugin", "marketplace", "remove", marketplaceName, "--scope", "user"); err != nil {
			return nil, err
		}
		// Removing the old marketplace uninstalled the plugin, so a stop
		// between the two commands must not leave the person without one.
		if err := c.claude(context.WithoutCancel(ctx), "plugin", "marketplace", "add", bundle); err != nil {
			restore := "Run dram setup again."
			if src := cmp.Or(old.Path, old.Repo, old.URL); src != "" {
				restore = "Restore it with:\n  claude plugin marketplace add " + src + "\n  claude plugin install " + ID
			}
			return nil, fmt.Errorf("%w\nThe old dram marketplace was removed, which uninstalled the plugin. %s", err, restore)
		}
	}
	now, err := c.userInstall(ctx)
	if err != nil {
		return nil, err
	}
	action := "install"
	if now.Version != "" {
		action = "update"
	}
	if err := c.claude(ctx, "plugin", action, ID, "--scope", "user"); err != nil {
		return nil, err
	}
	after, err := c.userInstall(ctx)
	if err != nil {
		return nil, err
	}
	r.Version, r.Disabled = after.Version, !after.Enabled
	if r.Version == "" {
		return nil, fmt.Errorf("claude plugin %s %s succeeded, but claude plugin list shows no %s at user scope", action, ID, ID)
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

// Remove uninstalls the plugin at user scope. A plugin that isn't installed
// there is no error.
func (c Claude) Remove(ctx context.Context) error {
	p, err := c.userInstall(ctx)
	if err != nil || p.ID == "" {
		return err
	}
	return c.claude(ctx, "plugin", "uninstall", ID, "--scope", "user")
}

// Enabled reports whether the organization's managed settings turn the plugin
// on, or it is installed at user scope and turned on.
func (c Claude) Enabled(ctx context.Context) bool {
	if Managed(c.ConfigDir) {
		return true
	}
	p, err := c.userInstall(ctx)
	return err == nil && p.ID != "" && p.Enabled
}

// UserCopy reports whether the plugin is installed at user scope.
func (c Claude) UserCopy(ctx context.Context) (bool, error) {
	p, err := c.userInstall(ctx)
	return p.ID != "", err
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
func (c Claude) userInstall(ctx context.Context) (installed, error) {
	var plugins []installed
	if err := c.claudeJSON(ctx, &plugins, "plugin", "list", "--json"); err != nil {
		return installed{}, err
	}
	for _, p := range plugins {
		// install and update act at user scope; another scope's row is not ours.
		if p.ID == ID && p.Scope == "user" {
			return p, nil
		}
	}
	return installed{}, nil
}

func (c Claude) claude(ctx context.Context, args ...string) error {
	_, err := c.run(ctx, args...)
	return err
}

func (c Claude) claudeJSON(ctx context.Context, out any, args ...string) error {
	b, err := c.run(ctx, args...)
	if err != nil {
		return err
	}
	b = fromList(b)
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("read claude %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// fromList is out from its first line that begins a JSON list. Claude Code
// may print a notice before the list, and a notice can hold a bracket or
// start with one itself, so the rest has to parse.
func fromList(out []byte) []byte {
	for rest := out; len(rest) > 0; {
		line, after, _ := bytes.Cut(rest, []byte("\n"))
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("[")) && json.Valid(rest) {
			return rest
		}
		rest = after
	}
	return out
}

func (c Claude) run(ctx context.Context, args ...string) ([]byte, error) {
	program := "claude"
	if c.Binary != "" {
		binary, prefix, err := agent.Executable(c.Binary)
		if err != nil {
			return nil, err
		}
		program, args = binary, append(prefix, args...)
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...) // #nosec G204 -- the claude executable and fixed subcommands; arguments are passed without a shell
	cmd.Env = c.env()
	// A child claude leaves behind can hold the output open after claude is
	// stopped, and a stop or the timeout must not wait on it.
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("claude %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()+stdout.String()))
	}
	return stdout.Bytes(), nil
}

// env is the environment that points claude at ConfigDir, or nil to keep this
// process's. Claude Code finds its default folder with the variable unset and
// keeps the login beside that folder, so the default is addressed by leaving
// the variable out, whichever way its path is written.
func (c Claude) env() []string {
	if c.ConfigDir == "" {
		return nil
	}
	name := agent.ConfigEnv[config.Claude]
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
	if !IsDefaultDir(c.ConfigDir) {
		env = append(env, name+"="+c.ConfigDir)
	}
	return env
}

// IsDefaultDir reports whether dir is the folder Claude Code uses when
// nothing names another, however its path is written.
func IsDefaultDir(dir string) bool {
	home, err := os.UserHomeDir()
	return err == nil && fsutil.Absolute(dir) == fsutil.Absolute(filepath.Join(home, ".claude"))
}
