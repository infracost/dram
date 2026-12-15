package propose

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/inventory"
	"github.com/infracost/dram/internal/text"
)

// agentSetup is what an account has set up: its config directory, and the
// projects its sessions worked in by working directory.
type agentSetup struct {
	account  inventory.Inventory
	projects map[string]inventory.Inventory
}

// has reports whether a skill, command, subagent or instruction file of this
// name exists in the account or any of its projects.
func (s agentSetup) has(name string) bool {
	if s.account.Has(name) {
		return true
	}
	for _, p := range s.projects {
		if p.Has(name) {
			return true
		}
	}
	return false
}

// render lists the setup for the prompt: everything by name, and the text
// of instruction files and of the skills the history used, up to
// maxSetupText in all. Projects come most used first.
func (s agentSetup) render(d *history.Digest) string {
	used := map[string]int{}
	prompts := map[string]int{}
	for _, sess := range d.Sessions {
		prompts[sess.Dir] += len(sess.Turns)
		for _, t := range sess.Turns {
			for _, inv := range t.Skills() {
				used[inv]++
			}
		}
	}
	w := setupWriter{uses: used, budget: maxSetupText}
	w.inventory("Account config "+d.Account.Label, s.account)
	dirs := slices.SortedFunc(maps.Keys(s.projects), func(a, b string) int { return cmp.Or(cmp.Compare(prompts[b], prompts[a]), cmp.Compare(a, b)) })
	for _, dir := range dirs {
		w.inventory("Project "+history.Project(dir), s.projects[dir])
	}
	return w.b.String()
}

// setupWriter writes inventories while text remains in its budget.
type setupWriter struct {
	b      strings.Builder
	uses   map[string]int
	budget int
}

// usedIn counts the prompts in the history that ran a skill or command of
// this name.
func (w *setupWriter) usedIn(name string) int {
	n := 0
	for inv, count := range w.uses {
		if sameSkill(inv, name) || sameSkill(name, inv) {
			n += count
		}
	}
	return n
}

// used reports whether the history used a skill or command of this name.
func (w *setupWriter) used(name string) bool { return w.usedIn(name) > 0 }

// text writes a file's text under a heading, in a fence longer than any
// run of backticks inside it so the file can't close it, or says it was
// left out when it would go past the budget.
func (w *setupWriter) text(heading, body string) {
	n := utf8.RuneCountInString(body)
	if n > w.budget {
		fmt.Fprintf(&w.b, "\n### %s (text left out for size)\n", heading)
		return
	}
	w.budget -= n
	fence := strings.Repeat("`", max(3, longestRun(body, '`')+1))
	fmt.Fprintf(&w.b, "\n### %s\n%s\n%s\n%s\n", heading, fence, body, fence)
}

// longestRun is the length of the longest run of c in s.
func longestRun(s string, c rune) int {
	longest, run := 0, 0
	for _, r := range s {
		if r == c {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

func (w *setupWriter) inventory(title string, inv inventory.Inventory) {
	b := &w.b
	fmt.Fprintf(b, "\n## %s\n", title)
	if inv.Model != "" || inv.Effort != "" {
		fmt.Fprintf(b, "Model: %s, effort: %s\n", cmp.Or(inv.Model, "-"), cmp.Or(inv.Effort, "-"))
	}
	p := inv.Permissions
	if p.DefaultMode != "" || len(p.Allow)+len(p.Ask)+len(p.Deny) > 0 {
		fmt.Fprintf(b, "Permissions: mode %s; allow %s; ask %s; deny %s\n", cmp.Or(p.DefaultMode, "-"), rules(p.Allow), rules(p.Ask), rules(p.Deny))
	}
	if len(inv.Plugins) > 0 {
		fmt.Fprintf(b, "Plugins: %s\n", strings.Join(inv.Plugins, ", "))
	}
	if len(inv.MCPServers) > 0 {
		fmt.Fprintf(b, "MCP servers: %s\n", strings.Join(inv.MCPServers, ", "))
	}
	if len(inv.Compaction) > 0 {
		parts := make([]string, 0, len(inv.Compaction))
		for _, k := range slices.Sorted(maps.Keys(inv.Compaction)) {
			parts = append(parts, k+"="+inv.Compaction[k])
		}
		fmt.Fprintf(b, "Compaction: %s\n", strings.Join(parts, "; "))
	}
	for _, h := range inv.Hooks[:min(maxEntries, len(inv.Hooks))] {
		fmt.Fprintf(b, "Hook %s %s %s: %s\n", h.Event, cmp.Or(h.Matcher, "-"), cmp.Or(h.Type, "-"), cmp.Or(h.Command, "-"))
	}
	for _, l := range []struct {
		name    string
		entries []inventory.Entry
	}{{"Skills", inv.Skills}, {"Commands", inv.Commands}, {"Subagents", inv.Agents}} {
		if len(l.entries) == 0 {
			continue
		}
		fmt.Fprintf(b, "%s:\n", l.name)
		if len(l.entries) > maxEntries {
			fmt.Fprintf(b, "(%d more not listed)\n", len(l.entries)-maxEntries)
		}
		for _, e := range l.entries[:min(maxEntries, len(l.entries))] {
			runs := []string{}
			for _, f := range [][2]string{{"model", e.Model}, {"effort", e.Effort}, {"context", e.Context}} {
				if f[1] != "" {
					runs = append(runs, f[0]+" "+f[1])
				}
			}
			if l.name != "Subagents" {
				if n := w.usedIn(e.Name); n > 0 {
					runs = append(runs, "run in "+text.Plural(n, "prompt"))
				} else {
					runs = append(runs, "not run in the window")
				}
			}
			if len(runs) > 0 {
				fmt.Fprintf(b, "- %s [%s]: %s\n", e.Name, strings.Join(runs, ", "), e.Description)
			} else {
				fmt.Fprintf(b, "- %s: %s\n", e.Name, e.Description)
			}
		}
	}
	for _, f := range inv.Instructions {
		w.text("Instruction file "+f.Path, f.Body)
	}
	for _, l := range [][]inventory.Entry{inv.Skills, inv.Commands} {
		for _, e := range l {
			if w.used(e.Name) && e.Body != "" {
				w.text(fmt.Sprintf("Skill %s (%s)", e.Name, e.Path), e.Body)
			}
		}
	}
}

// rules lists permission rules, at most maxRules of them.
func rules(l []string) string {
	if len(l) > maxRules {
		return fmt.Sprintf("%s and %d more", strings.Join(l[:maxRules], ", "), len(l)-maxRules)
	}
	return cmp.Or(strings.Join(l, ", "), "-")
}

// setupOf reads what an account has set up, and each project its digest's
// sessions and jobs worked in.
func setupOf(root string, d *history.Digest) agentSetup {
	dirs := make([]string, 0, len(d.Sessions)+len(d.JobList))
	for _, sess := range d.Sessions {
		dirs = append(dirs, sess.Dir)
	}
	for _, j := range d.JobList {
		dirs = append(dirs, j.Dir)
	}
	s := inventory.ReadSetup([]string{root}, dirs)
	return agentSetup{account: s.Accounts[root], projects: s.Projects}
}
