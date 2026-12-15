package cmds

import (
	"github.com/spf13/cobra"
)

// evidenceCommand is recs show under its old name, kept for one release.
func evidenceCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:    "evidence NUMBER|ID",
		Short:  "Show one recommendation in full; use recs show",
		Args:   cobra.ExactArgs(1),
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return showRec(g, cmd, args[0])
		},
	}
	c.Flags().String("run", "", "Read this saved run instead of the latest")
	return c
}
