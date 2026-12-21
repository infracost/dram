package pipeline

import (
	"slices"
	"time"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/inventory"
	"github.com/infracost/dram/internal/pack"
)

// needs is what the enabled patterns read from setup: whether any do, the
// ci_runs tools and the repo_file_matches files they look for.
type needs struct {
	any   bool
	tools []string
	files []collected.FileHit
}

// ReadSetup reads, as it is now, the configuration the enabled patterns'
// checks and mechanisms read into r.Setup. It reads nothing when none names
// one.
func ReadSetup(r *collected.Report, sets ...*pack.Set) {
	if r == nil || r.Activity == nil {
		return
	}
	n := needsOf(sets)
	if !n.any {
		return
	}
	var roots, dirs []string
	seen, claude, rootOf := map[string]bool{}, map[string]bool{}, map[string]string{}
	for _, s := range r.Activity.Sessions {
		roots = append(roots, s.Meta.Root)
		claude[s.Meta.Root] = claude[s.Meta.Root] || s.Meta.Source == config.Claude
		if !seen[s.Meta.Cwd] {
			seen[s.Meta.Cwd] = true
			rootOf[s.Meta.Cwd] = inventory.ProjectRoot(s.Meta.Cwd)
			dirs = append(dirs, rootOf[s.Meta.Cwd])
		}
	}
	setup := inventory.ReadSetup(roots, dirs)
	for cwd, root := range rootOf {
		setup.ReadNested(cwd, root)
	}
	withManaged(setup, claude, inventory.ReadManaged().For)
	r.Setup = setup.Snapshot(n.tools, n.files, time.Now())
}

// withManaged adds the managed policy that applies to each Claude account, on
// top of whatever the account's own settings say, and records its source.
// policy gives an account's policy and source by its config directory.
func withManaged(s inventory.Setup, claude map[string]bool, policy func(root string) (inventory.Inventory, string)) {
	for root, inv := range s.Accounts {
		if !claude[root] {
			continue
		}
		managed, from := policy(root)
		inv.Permissions.Deny = slices.Concat(inv.Permissions.Deny, managed.Permissions.Deny)
		inv.Hooks = slices.Concat(inv.Hooks, managed.Hooks)
		s.Accounts[root] = inv
		if from != "" {
			s.Managed[root] = from
		}
	}
}

// needsOf reads what the enabled patterns' mechanisms, gates and checks
// take from setup. A project check reads only what every read keeps.
func needsOf(sets []*pack.Set) needs {
	var n needs
	for _, set := range sets {
		if set == nil {
			continue
		}
		for _, p := range set.Packs() {
			for _, pat := range p.Patterns {
				if !pat.Enabled() {
					continue
				}
				entries, _ := pat.Section("continuous")["mechanisms"].([]any)
				for _, e := range entries {
					one, _ := e.(map[string]any)
					block, _ := one["block"].(string)
					if checks.MechanismImplemented(block) {
						n.any = true
						n.add(block, one)
					}
				}
				if one := pat.AppliesTo(); one != nil {
					block, _ := one["block"].(string)
					n.add(block, one)
				}
				for _, one := range pat.CodeChecks() {
					block, _ := one["block"].(string)
					n.add(block, one)
				}
			}
		}
	}
	slices.SortFunc(n.files, collected.FileHit.Compare)
	n.files = slices.Compact(n.files)
	n.tools = slices.Compact(slices.Sorted(slices.Values(n.tools)))
	return n
}

// add notes what one block entry reads from setup.
func (n *needs) add(block string, one map[string]any) {
	switch block {
	case "instructions_file", "unscoped_allow":
		n.any = true
	case "ci_runs":
		n.any = true
		list, _ := one["tools"].([]any)
		for _, t := range list {
			if s, ok := t.(string); ok {
				n.tools = append(n.tools, s)
			}
		}
	case "repo_file_matches":
		// Setup is read for every entry, so a glob is always relative to the
		// project root and not to the session's working directory.
		n.any = true
		glob, _ := one["glob"].(string)
		if present, _ := one["present"].(bool); present && glob != "" {
			contains, _ := one["contains"].(string)
			n.files = append(n.files, collected.FileHit{Glob: glob, Contains: contains})
		}
	}
}
