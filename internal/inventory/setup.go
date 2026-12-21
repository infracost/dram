package inventory

import (
	"cmp"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
)

// Setup is what accounts, and the projects their sessions worked in, have set
// up. Accounts are keyed by agent config directory, projects by directory.
// Managed names the managed policy source each Claude account's rules came
// from.
type Setup struct {
	Accounts map[string]Inventory
	Projects map[string]Inventory
	Managed  map[string]string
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
	s := Setup{Accounts: map[string]Inventory{}, Projects: map[string]Inventory{}, Managed: map[string]string{}}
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

// ReadNested adds the instruction files in the directories from dir up to,
// not including, its project root, which an agent started in dir also reads.
func (s Setup) ReadNested(dir, root string) {
	inv, ok := s.Projects[root]
	top := filepath.Clean(root)
	if !ok || !fsutil.Inside(dir, top) {
		return
	}
	r := reader{root: fsutil.Absolute(top), base: top}
	for d := filepath.Clean(dir); d != top && fsutil.Inside(d, top); d = filepath.Dir(d) {
		inv.readInstructions(r, d, "CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", filepath.Join(".claude", "CLAUDE.md"))
	}
	s.Projects[root] = inv
}

// ProjectRoot is the repository a directory is in: the nearest directory at
// or above it holding .git, below the home directory. Without one it is "":
// a directory outside any repository, or one removed since, is no project.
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
	return ""
}

// Snapshot is the setup as the checks read it. A project with nothing found
// is kept, so a session in it is not matched to a parent project.
func (s Setup) Snapshot(tools []string, files []collected.FileHit, at time.Time) *collected.Setup {
	out := &collected.Setup{ReadAt: at.UTC(), Accounts: map[string]collected.Config{}, Projects: map[string]collected.Config{}}
	for root, inv := range s.Accounts {
		c := configOf(inv, nil)
		c.Managed = s.Managed[root]
		out.Accounts[root] = c
	}
	for dir, inv := range s.Projects {
		c := configOf(inv, ReadCI(dir, tools))
		c.Files = ReadFiles(dir, files)
		out.Projects[dir] = c
	}
	return out
}

// skippedDirs are not searched for files: tool caches and vendored code,
// which hold copies of modules the project does not own.
var skippedDirs = map[string]bool{".git": true, ".terraform": true, ".terragrunt-cache": true, "node_modules": true, "vendor": true}

// maxWalked is how many entries ReadFiles visits in one project, so a huge
// tree costs a bounded time and reads as no match past it.
const maxWalked = 50_000

// ReadFiles lists which queries a file in the project matches; the files are
// not kept. Only a git repository is read, so a parent of many repos is not.
func ReadFiles(dir string, queries []collected.FileHit) []collected.FileHit {
	if dir == "" || len(queries) == 0 {
		return nil
	}
	// A project directory that is a symlink is read through its target.
	root := fsutil.Absolute(dir)
	if _, err := os.Lstat(filepath.Join(root, ".git")); err != nil {
		return nil
	}
	type query struct {
		hit      collected.FileHit
		contains *regexp.Regexp
	}
	var open []query
	for _, q := range queries {
		var re *regexp.Regexp
		if q.Contains != "" {
			var err error
			if re, err = regexp.Compile(q.Contains); err != nil {
				continue
			}
		}
		open = append(open, query{hit: q, contains: re})
	}
	r := reader{root: root}
	var out []collected.FileHit
	walked := 0
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		walked++
		if len(open) == 0 {
			return filepath.SkipAll
		}
		if walked > maxWalked {
			slog.Warn("project too large to read whole; files past the limit read as no match", "dir", fsutil.Tilde(dir), "limit", maxWalked)
			return filepath.SkipAll
		}
		if err != nil {
			// An unreadable directory is skipped, not the rest of the project.
			return nil
		}
		if d.IsDir() {
			if path != root && skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		var body []byte
		read := false
		// A symlink is read only when it resolves to a file inside the project.
		if d.Type()&fs.ModeSymlink != 0 {
			if body, read = r.read(path); !read {
				return nil
			}
		} else if !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		open = slices.DeleteFunc(open, func(q query) bool {
			if !fsutil.MatchGlob(q.hit.Glob, rel) {
				return false
			}
			if q.contains != nil {
				if !read {
					body, _ = r.read(path)
					read = true
				}
				if !anyLine(body, q.contains) {
					return false
				}
			}
			out = append(out, q.hit)
			return true
		})
		return nil
	})
	slices.SortFunc(out, collected.FileHit.Compare)
	return out
}

// anyLine reports a line of b, without its indentation, that re matches.
// Comments are skipped, so a commented-out line does not match.
func anyLine(b []byte, re *regexp.Regexp) bool {
	var c fsutil.Comments
	for l := range strings.SplitSeq(string(b), "\n") {
		if t := c.Code(l); t != "" && re.MatchString(t) {
			return true
		}
	}
	return false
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
// model, it does not run a guard. Of the allow rules it keeps only whether
// one names all of Bash.
func configOf(inv Inventory, ci []collected.CIHit) collected.Config {
	c := collected.Config{CI: ci, Deny: inv.Permissions.Deny, Instructions: len(inv.Instructions) > 0}
	c.UnscopedAllow = slices.ContainsFunc(inv.Permissions.Allow, func(rule string) bool {
		_, whole := checks.ToolRule(rule, "Bash")
		return whole
	})
	for _, h := range inv.Hooks {
		if h.Type != "" && h.Type != "command" {
			continue
		}
		c.Hooks = append(c.Hooks, collected.Hook{Command: h.Command, Event: h.Event, Matcher: h.Matcher})
	}
	return c
}

func same(a, b string) bool { return a != "" && b != "" && filepath.Clean(a) == filepath.Clean(b) }
