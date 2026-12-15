package cmds

import (
	"cmp"
	"slices"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/review"
	"github.com/infracost/dram/internal/ui"
)

// reviewOptions are the accounts and models the settings describe.
func reviewOptions(s *config.Settings) review.Options {
	o := review.Options{Agents: review.DefaultAgents(), Headroom: s.Budget.HeadroomPercent}
	for _, name := range config.Agents {
		a, saved := o.Agents[name], s.Agents.Of(name)
		a.Binary = cmp.Or(saved.Binary, a.Binary)
		a.Args = slices.Clone(saved.Args)
		a.ConfigDir = saved.AccountDir
		if name == config.Codex {
			a.Model = agent.CodexModel(a.ConfigDir)
		}
		a.Model = cmp.Or(saved.Model, a.Model)
		o.Agents[name] = a
	}
	return o
}

// runOptions are one run's configuration and the packs it runs.
func runOptions(cfg config.RunConfig, set *pack.Set) pipeline.RunOptions {
	return pipeline.RunOptions{Config: cfg, Packs: set}
}

// validateSettings checks the run configuration s describes, so a bad value
// is refused when it is set rather than at the next run.
func validateSettings(s *config.Settings, state string) error {
	return s.RunConfig().Validate(state)
}

// spinnerProgress updates a running spinner in place, or prints a line.
func spinnerProgress(write func(string)) func(string) {
	return func(line string) {
		if !ui.SetSpinnerTitle(line + "…") {
			write(line)
		}
	}
}
