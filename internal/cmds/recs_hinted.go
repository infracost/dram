package cmds

import (
	"fmt"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/spf13/cobra"
)

// recsHintedCommand records what became of the plugin's hint for a
// recommendation.
func recsHintedCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:    "hinted ID",
		Short:  "Record what became of the Claude Code plugin's hint for a recommendation",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			outcome, _ := cmd.Flags().GetString("outcome")
			e := analytics.DramHintProperties{Outcome: analytics.DramHintOutcome(outcome)}
			if !e.Outcome.Valid() {
				return fmt.Errorf("--outcome must be shown, opened or hidden")
			}
			v, err := findRec(g, args[0])
			if err != nil {
				return err
			}
			by, _ := cmd.Flags().GetString("by")
			i := v.Recommendation
			e.Pack = telemetry.PackKindOf[analytics.DramHintPack](i.PackKind)
			e.PackId, e.PackVersion, e.PatternId = telemetry.Opt(i.PackID), telemetry.Opt(i.PackVersion), telemetry.Opt(i.PatternID)
			e.By = telemetry.EnumOf(by, analytics.DramHintBy_Unknown)
			g.track(telemetry.Of(analytics.TrackDramHint, e))
			return nil
		},
	}
	c.Flags().String("outcome", "", "What became of the hint: shown, opened or hidden")
	c.Flags().String("by", "", "What matched the prompt, as recommendations match printed it")
	return c
}
