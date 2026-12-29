package cmds

import (
	"fmt"
	"time"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/registry"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/packs"

	"github.com/spf13/cobra"
)

// unverifiedPacks names the loaded packs a run would take prompt text from
// that is neither built in nor allowed. A load that fails names none.
func unverifiedPacks(state string) []string {
	// Loaded quietly: stats runs in the background from the plugin, where a
	// skip warning on every read would be noise.
	pol, err := registry.Policy(state)
	if err != nil {
		return nil
	}
	sources, err := registry.Dirs(state, ".")
	if err != nil {
		return nil
	}
	set, err := pack.LoadAll(packs.FS(), packs.Roots, sources, pol)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range set.Packs() {
		if p.Trust == pack.TrustUnverified {
			out = append(out, p.Manifest.ID)
		}
	}
	return out
}

func statsCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:    "stats",
		Hidden: true,
		Short:  "Show live figures from your sessions, such as spend at API price since a date",
		Long: "Show figures read straight from the histories: what the usage recorded from --since to --until would cost at published API prices, for every source and project.\n" +
			"Personal sessions are counted, as in the report's cost. Reads session files and runs no agent. It saves the usage it read, so the next call reads only what was added since. When the cached prices are missing or a day old, it fetches new ones from the catalog (5s at most with cached prices, 20s with none) and saves them.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := cmd.Flags()
			value, _ := f.GetString("since")
			since, err := runDate(value, false)
			if err != nil {
				return fmt.Errorf("--since: %w", err)
			}
			if since.After(time.Now()) {
				return fmt.Errorf("--since is in the future")
			}
			var until time.Time
			if value, _ := f.GetString("until"); value != "" {
				if until, err = runDate(value, true); err != nil {
					return fmt.Errorf("--until: %w", err)
				}
				if until.Before(since) {
					return fmt.Errorf("--until is before --since")
				}
			}
			w := g.stateDir()
			s, err := config.LoadSettings(w.Path)
			if err != nil {
				return err
			}
			cfg := s.RunConfig()
			if err := cfg.Validate(w.Path); err != nil {
				return err
			}
			result, err := w.Stats(cmd.Context(), cfg, since, until)
			if err != nil {
				return err
			}
			result.UnverifiedPacks = unverifiedPacks(w.Path)
			return emitResult(cmd, result, render.Stats)
		},
	}
	f := c.Flags()
	f.String("since", "", "Start of the period: YYYY-MM-DD in local time, or a full timestamp")
	f.String("until", "", "End of the period, now when unset: YYYY-MM-DD in local time (to the end of that day), or a full timestamp")
	_ = c.MarkFlagRequired("since")
	return c
}
