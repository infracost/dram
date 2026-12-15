package cmds

import (
	"fmt"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/version"
	"github.com/spf13/cobra"
)

func versionCommand() *cobra.Command {
	return &cobra.Command{Use: "version", Short: "Print the version", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), config.CommandName+" "+version.Version)
		return err
	}}
}
