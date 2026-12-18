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
			by, _ := cmd.Flags().GetString("by")
			if !analytics.DramHintOutcome(outcome).Valid() {
				return fmt.Errorf("--outcome must be shown, opened or hidden")
			}
			v, err := findRec(g, args[0])
			if err != nil {
				return err
			}
			i := v.Recommendation
			g.track(telemetry.Of(analytics.TrackDramHint, analytics.DramHintProperties{
				Outcome: analytics.DramHintOutcome(outcome), By: telemetry.EnumOf(by, analytics.DramHintBy_Unknown),
				Pack:   telemetry.PackKindOf[analytics.DramHintPack](i.PackKind),
				PackId: telemetry.Opt(i.PackID), PackVersion: telemetry.Opt(i.PackVersion), PatternId: telemetry.Opt(i.PatternID),
			}))
			return nil
		},
	}
	c.Flags().String("outcome", "", "What became of the hint: shown, opened or hidden")
	c.Flags().String("by", "", "What matched the prompt, as recommendations match printed it")
	return c
}
