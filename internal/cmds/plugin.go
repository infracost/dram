package cmds

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/infracost/dram/internal/claudeplugin"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/render"
	"github.com/spf13/cobra"
)

func pluginCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "plugin",
		Short: "Install the Claude Code plugin",
		Args:  cobra.NoArgs,
	}
	c.AddCommand(&cobra.Command{
		Use:   "install",
		Short: "Install or update the Claude Code plugin from this release",
		Long: "Add this release's folder as the dram marketplace in Claude Code, then install the plugin,\n" +
			"or update it when it is installed already. A dram marketplace with another source is replaced.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			bundle, err := claudeplugin.FindBundle()
			if errors.Is(err, claudeplugin.ErrNoBundle) {
				msg := fmt.Sprintf("can't find the release folder this %s came from.\n", config.CommandName)
				// A copy on PATH made before an upgrade no longer matches the installed release.
				for _, root := range claudeplugin.Installed() {
					exe := filepath.Join(root, "plugin", "bin", config.CommandName)
					msg += fmt.Sprintf("A release is installed at %s. This %s may be an old copy. Run:\n  %s plugin install\n  %s schedule on   (replaces the old copy)\n", root, config.CommandName, exe, exe)
				}
				return errors.New(msg + "Otherwise name the folder you unpacked the release to, or your clone of the repository:\n" +
					"  claude plugin marketplace add <folder>\n" +
					"  claude plugin install dram@dram")
			}
			if err != nil {
				return err
			}
			r, err := claudeplugin.Install(cmd.Context(), bundle)
			if err != nil {
				return err
			}
			return emitResult(cmd, r, render.PluginInstall)
		},
	})
	return c
}
