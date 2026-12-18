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

// ReadSetup reads, as it is now, the configuration the enabled patterns'
// mechanisms check into r.Setup. It reads nothing when none names one.
func ReadSetup(r *collected.Report, sets ...*pack.Set) {
	if r == nil || r.Activity == nil {
		return
	}
	needed, tools := mechanismsIn(sets)
	if !needed {
		return
	}
	var roots, dirs []string
	seen, claude := map[string]bool{}, map[string]bool{}
	for _, s := range r.Activity.Sessions {
		roots = append(roots, s.Meta.Root)
		claude[s.Meta.Root] = claude[s.Meta.Root] || s.Meta.Source == config.Claude
		if !seen[s.Meta.Cwd] {
			seen[s.Meta.Cwd] = true
			dirs = append(dirs, inventory.ProjectRoot(s.Meta.Cwd))
		}
	}
	setup := inventory.ReadSetup(roots, dirs)
	withManaged(setup, claude, inventory.ReadManaged().For)
	r.Setup = setup.Snapshot(tools, time.Now())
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

// mechanismsIn reports whether any enabled pattern names a mechanism this
// build runs, and the tools its ci_runs entries look for.
func mechanismsIn(sets []*pack.Set) (bool, []string) {
	needed := false
	var tools []string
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
					if !checks.MechanismImplemented(block) {
						continue
					}
					needed = true
					if block != "ci_runs" {
						continue
					}
					list, _ := one["tools"].([]any)
					for _, t := range list {
						if s, ok := t.(string); ok {
							tools = append(tools, s)
						}
					}
				}
			}
		}
	}
	return needed, slices.Compact(slices.Sorted(slices.Values(tools)))
}
