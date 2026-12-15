package inventory

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
)

// Setup is what accounts, and the projects their sessions worked in, have set
// up. Accounts are keyed by agent config directory, projects by directory.
type Setup struct {
	Accounts map[string]Inventory
	Projects map[string]Inventory
}

// ciFiles are the CI and pre-commit files a project is searched for tools in,
// by where they are reported, relative to the project.
var ciFiles = []struct{ where, glob string }{
	{collected.CIGitHubActions, filepath.Join(".github", "workflows", "*.yml")},
	{collected.CIGitHubActions, filepath.Join(".github", "workflows", "*.yaml")},
	{collected.CIGitLab, ".gitlab-ci.yml"},
	{collected.CIPreCommit, ".pre-commit-config.yaml"},
}

// ReadSetup reads each account config directory and each project directory.
// The home directory, and the directory holding an account's config, are not
// projects: reading them would list the account's setup again.
func ReadSetup(roots, dirs []string) Setup {
	s := Setup{Accounts: map[string]Inventory{}, Projects: map[string]Inventory{}}
	home, _ := os.UserHomeDir()
	for _, root := range roots {
		if _, read := s.Accounts[root]; root != "" && !read {
			s.Accounts[root] = Read(root)
		}
	}
	for _, dir := range dirs {
		if _, read := s.Projects[dir]; dir == "" || read || same(dir, home) {
			continue
		}
		if slices.ContainsFunc(roots, func(root string) bool { return root != "" && same(filepath.Dir(filepath.Clean(root)), dir) }) {
			continue
		}
		s.Projects[dir] = ReadProject(dir)
	}
	return s
}

// ReadManaged reads Claude Code's managed policy files: managed-settings.json
// and the managed-settings.d/*.json drop-ins beside it. The plist, registry and
// server-managed sources are not read.
func ReadManaged() Inventory { return readManaged(managedDir()) }

func readManaged(dir string) Inventory {
	inv := Inventory{}
	if dir == "" {
		return inv
	}
	r := reader{}
	inv.readClaudeSettings(r, filepath.Join(dir, "managed-settings.json"))
	drops, _ := filepath.Glob(filepath.Join(dir, "managed-settings.d", "*.json"))
	for _, path := range drops {
		if !strings.HasPrefix(filepath.Base(path), ".") {
			inv.readClaudeSettings(r, path)
		}
	}
	inv.sort()
	return inv
}

func managedDir() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/ClaudeCode"
	case "linux":
		return "/etc/claude-code"
	case "windows":
		return `C:\Program Files\ClaudeCode`
	}
	return ""
}

// ProjectRoot is the repository a directory is in: the nearest directory at
// or above it holding .git, below the home directory. Without one it is dir.
func ProjectRoot(dir string) string {
	if dir == "" {
		return ""
	}
	home, _ := os.UserHomeDir()
	for d := filepath.Clean(dir); !same(d, home); {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	return dir
}

// Snapshot is the setup as the mechanism checks read it: deny rules, hooks,
// and which of tools each project's CI and pre-commit files name. A project
// with none is kept, so a session in it is not matched to a parent project.
func (s Setup) Snapshot(tools []string, at time.Time) *collected.Setup {
	out := &collected.Setup{ReadAt: at.UTC(), Accounts: map[string]collected.Config{}, Projects: map[string]collected.Config{}}
	for root, inv := range s.Accounts {
		out.Accounts[root] = configOf(inv, nil)
	}
	for dir, inv := range s.Projects {
		out.Projects[dir] = configOf(inv, ReadCI(dir, tools))
	}
	return out
}

// ReadCI lists which of tools a project's CI and pre-commit files name. Only
// files inside the project are read.
func ReadCI(dir string, tools []string) []collected.CIHit {
	if dir == "" || len(tools) == 0 {
		return nil
	}
	r := reader{root: fsutil.Absolute(dir)}
	var out []collected.CIHit
	for _, f := range ciFiles {
		paths, _ := filepath.Glob(filepath.Join(dir, f.glob))
		for _, path := range paths {
			b, ok := r.read(path)
			if !ok {
				continue
			}
			text := uncommented(string(b))
			for _, tool := range tools {
				if named(tool).MatchString(text) {
					out = append(out, collected.CIHit{Tool: tool, Where: f.where})
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b collected.CIHit) int {
		return cmp.Or(cmp.Compare(a.Where, b.Where), cmp.Compare(a.Tool, b.Tool))
	})
	return slices.Compact(out)
}

// named matches a tool's name between non-alphanumerics, so opa does not
// match inside copa but tfsec matches the terraform_tfsec hook.
func named(tool string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(^|[^a-z0-9])` + regexp.QuoteMeta(strings.ToLower(tool)) + `($|[^a-z0-9])`)
}

// uncommented is a YAML file without its whole-line comments, so a tool that
// was commented out is not counted. A step that never runs still is.
func uncommented(text string) string {
	lines := strings.Split(text, "\n")
	return strings.Join(slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), "#") }), "\n")
}

// configOf keeps the deny rules and the command hooks: a prompt hook asks a
// model, it does not run a guard.
func configOf(inv Inventory, ci []collected.CIHit) collected.Config {
	c := collected.Config{CI: ci, Deny: inv.Permissions.Deny}
	for _, h := range inv.Hooks {
		if h.Type != "" && h.Type != "command" {
			continue
		}
		c.Hooks = append(c.Hooks, collected.Hook{Command: h.Command, Event: h.Event, Matcher: h.Matcher})
	}
	return c
}

func same(a, b string) bool { return a != "" && b != "" && filepath.Clean(a) == filepath.Clean(b) }
