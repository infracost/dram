package cmds

import (
	"cmp"
	"slices"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
)

// setupPlan is setup's decisions: which prompts to show, what starts ticked
// and which settings to save.
type setupPlan struct {
	Agents []setupAgent
}

// setupAgent is one supported agent and its history locations.
type setupAgent struct {
	Presence  agent.Presence
	Locations []sessions.LocationActivity
	// Selected roots, in Locations order.
	Selected map[string]bool
	// Ask is true when the user must choose: several locations, a problem
	// with one, or a saved selection that no longer matches.
	Ask bool
}

// Usable reports whether this agent can run reviews at all.
func (a setupAgent) Usable() bool { return a.Presence.Compatible }

// SelectedLocations returns the chosen locations in display order.
func (a setupAgent) SelectedLocations() []sessions.LocationActivity {
	out := []sessions.LocationActivity{}
	for _, l := range a.Locations {
		if a.Selected[l.Root] {
			out = append(out, l)
		}
	}
	return out
}

// planSetup decides each agent's selection. saved holds roots from the saved
// profile (nil before the first setup); offered holds the roots setup showed
// last time, and an active root outside it starts ticked.
func planSetup(agents []agent.Presence, locations []sessions.LocationActivity, saved map[string][]string, offered map[string]bool) setupPlan {
	bySource := map[string][]sessions.LocationActivity{}
	for _, l := range locations {
		if l.Status == collected.InventoryMissing && l.Files == 0 {
			continue
		}
		bySource[l.Source] = append(bySource[l.Source], l)
	}
	plan := setupPlan{}
	for _, presence := range agents {
		a := setupAgent{Presence: presence, Locations: bySource[presence.Agent], Selected: map[string]bool{}}
		slices.SortStableFunc(a.Locations, func(x, y sessions.LocationActivity) int { return cmp.Compare(y.Recent, x.Recent) })
		active, problems := 0, false
		for _, l := range a.Locations {
			if l.Active() {
				active++
			}
			problems = problems || l.Status == collected.InventoryPermissionError || (l.EnvOnly && l.Active())
		}
		if roots, ok := saved[presence.Agent]; ok && allPresent(roots, a.Locations) {
			// The saved choice is the starting point; a location new since
			// the last setup starts ticked like on a first run.
			for _, r := range roots {
				a.Selected[r] = true
			}
			for _, l := range a.Locations {
				if l.Active() && !offered[l.Root] {
					a.Selected[l.Root] = true
				}
			}
		} else {
			for _, l := range a.Locations {
				a.Selected[l.Root] = l.Active()
			}
		}
		// Whenever there is a real choice, setup asks, so a re-run is how
		// the selection is changed.
		a.Ask = a.Usable() && (active > 1 || problems || (active == 0 && len(a.Locations) > 1))
		if !a.Usable() {
			a.Selected = map[string]bool{}
		}
		plan.Agents = append(plan.Agents, a)
	}
	return plan
}

// askAgain asks about every usable agent's history, for settings from an
// earlier version whose history settings could not be converted. An agent
// the earlier sources left out starts with nothing ticked.
func (p setupPlan) askAgain(sources []string) {
	for i := range p.Agents {
		a := &p.Agents[i]
		a.Ask = a.Usable() && len(a.Locations) > 0
		if len(sources) > 0 && !slices.Contains(sources, a.Presence.Agent) {
			a.Selected = map[string]bool{}
		}
	}
}

func allPresent(roots []string, locations []sessions.LocationActivity) bool {
	if len(roots) == 0 {
		return false
	}
	have := map[string]bool{}
	for _, l := range locations {
		have[l.Root] = true
	}
	for _, r := range roots {
		if !have[r] {
			return false
		}
	}
	return true
}

// Blocked lists installed agents that have recent history but cannot run
// review, so setup can say why nothing was selected.
func (p setupPlan) Blocked() []setupAgent {
	out := []setupAgent{}
	for _, a := range p.Agents {
		if a.Usable() || !a.Presence.Installed {
			continue
		}
		for _, l := range a.Locations {
			if l.Active() {
				out = append(out, a)
				break
			}
		}
	}
	return out
}

func (p setupPlan) Selected() []sessions.LocationActivity {
	out := []sessions.LocationActivity{}
	for _, a := range p.Agents {
		out = append(out, a.SelectedLocations()...)
	}
	return out
}

// Save stores the chosen locations, the agents they belong to, the
// locations shown and the agent executables found. Roots are saved as exact
// locations so roots named only by the environment survive in the scheduler.
func (p setupPlan) Save(s *config.Settings) error {
	sources, offered, locations := []string{}, []string{}, map[string][]string{}
	for _, a := range p.Agents {
		for _, l := range a.Locations {
			offered = append(offered, l.Root)
		}
		selected := a.SelectedLocations()
		if len(selected) == 0 {
			continue
		}
		name := a.Presence.Agent
		sources = append(sources, name)
		for _, l := range selected {
			locations[name] = append(locations[name], l.Root)
		}
		if a.Presence.Binary != "" {
			if err := s.Set("agents."+name+".binary", a.Presence.Binary); err != nil {
				return err
			}
		}
	}
	for _, name := range config.Agents {
		s.Agents.Of(name).Locations = append([]string{}, locations[name]...)
	}
	s.Sources, s.Offered = sources, offered
	return nil
}

// savedOffered reads the roots setup showed last time.
func savedOffered(s *config.Settings) map[string]bool {
	out := map[string]bool{}
	for _, r := range s.Offered {
		out[r] = true
	}
	return out
}

// savedSelection reads the saved history locations per source, none before
// settings are saved.
func savedSelection(s *config.Settings, saved bool) map[string][]string {
	if !saved {
		return nil
	}
	out := map[string][]string{}
	limited := map[string]bool{}
	for _, source := range s.Sources {
		limited[source] = true
	}
	for _, name := range config.Agents {
		if len(limited) > 0 && !limited[name] {
			continue
		}
		if dirs := s.Agents.Of(name).Locations; len(dirs) > 0 {
			out[name] = dirs
		}
	}
	return out
}

// setupOutcome records what the wizard did, for the completion card.
type setupOutcome struct {
	Scheduled, Reviewed, Problems bool
	// Partial means the first pass reviewed some chunks but not all.
	Partial bool
}

// nextStep is one "What's next?" line: a command and what it is for.
type nextStep struct{ command, text string }

// nextSteps picks the completion card's "What's next?" lines.
func (o setupOutcome) nextSteps() []nextStep {
	cmd := config.CommandName
	steps := []nextStep{}
	switch {
	case o.Reviewed && o.Partial && o.Scheduled:
		steps = append(steps, nextStep{cmd + " recs", "for recommendations so far; background runs finish the review"})
	case o.Reviewed && o.Partial:
		steps = append(steps, nextStep{cmd + " run", "to continue the review"})
	case o.Reviewed:
		steps = append(steps, nextStep{cmd + " recs", "for what it found"})
	case o.Scheduled:
		steps = append(steps, nextStep{cmd + " recs", "after the first background run, for what it found"})
	default:
		steps = append(steps, nextStep{cmd + " run", "to build your first report"})
	}
	if o.Scheduled {
		steps = append(steps, nextStep{cmd + " schedule", "to check the background run"})
	}
	if o.Problems {
		steps = append(steps, nextStep{cmd + " doctor", "when you have fixed the problems above"})
	}
	return steps
}
