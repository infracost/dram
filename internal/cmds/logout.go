package cmds

import (
	"io"

	"github.com/infracost/dram/internal/auth"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/render"
	"github.com/spf13/cobra"
)

type logoutResult struct {
	LoggedOut bool   `json:"logged_out"`
	Token     string `json:"token_file"`
}

func logoutCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Log out of Infracost Cloud, in the infracost CLI too",
		Long:  "Remove the saved Infracost Cloud token. The infracost CLI shares it, so this logs it out as well.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c := auth.Files()
			removed, err := c.Remove()
			if err != nil {
				return err
			}
			return emitResult(cmd, logoutResult{LoggedOut: removed, Token: c.TokenPath}, renderLogout)
		},
	}
}

func renderLogout(w io.Writer, r logoutResult) error {
	v := render.NewView(w)
	if !r.LoggedOut {
		v.Card("Already logged out", "No Infracost Cloud token was saved")
		return v.Flush(w)
	}
	v.Card("Logged out of Infracost Cloud", "The infracost CLI shares this login, so it is logged out too")
	v.Pair("Removed", fsutil.Tilde(r.Token))
	return v.Flush(w)
}
