package cmds

import (
	"encoding/json"
	"fmt"
	"os"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/spf13/cobra"
)

// errNoReport is what report says before any run has saved one. The Claude
// Code plugin matches "no saved report" on stderr, so keep that text.
var errNoReport = fmt.Errorf("no saved report yet; run %s run to build one", config.CommandName)

// reportCommand prints the report run prints at its end. It is hidden and
// kept for one release.
func reportCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:    "report",
		Short:  "Show the report the last run saved; run prints it too",
		Long:   "Show the run the last run saved. Reads no sessions, runs no checks and needs no pack installed.",
		Args:   cobra.NoArgs,
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if summary, _ := cmd.Flags().GetBool("summary"); summary {
				return summaryCommand(g, cmd)
			}
			if cmd.Flags().Changed("opened") {
				return fmt.Errorf("--opened needs --summary")
			}
			result, err := store.LoadLatest(g.stateDir().Path)
			if os.IsNotExist(err) {
				return errNoReport
			}
			if err != nil {
				return err
			}
			viewed := analytics.DramReportViewedProperties{Format: analytics.DramReportViewedFormat_Terminal}
			if asJSON(cmd) {
				viewed.Format = analytics.DramReportViewedFormat_Json
			}
			g.track(telemetry.Of(analytics.TrackDramReportViewed, viewed))
			out := cmd.OutOrStdout()
			if asJSON(cmd) {
				encoder := json.NewEncoder(out)
				encoder.SetIndent("", "  ")
				return encoder.Encode(result)
			}
			return render.TerminalRenderer{}.Draw(out, result)
		},
	}
	summaryFlags(c)
	return c
}
