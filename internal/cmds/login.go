package cmds

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/auth"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
)

const loginTimeout = 10 * time.Minute

type loginResult struct {
	Email string    `json:"email,omitempty"`
	Name  string    `json:"name"`
	Org   *auth.Org `json:"org,omitempty"`
	Token string    `json:"token_file"`
}

// openLoginPage opens the Auth0 page without waiting for the browser, which
// some openers run in the foreground; tests replace it.
var openLoginPage = startBrowser

func loginCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "login",
		Short: "Log in to Infracost Cloud; the infracost CLI shares this login",
		Long: "Log in to Infracost Cloud in a browser. The token is saved where the infracost CLI keeps\n" +
			"its own, so logging in with either tool logs in both. Without a local browser, or with\n" +
			"--device, you enter a code on another device instead.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := auth.New()
			if err != nil {
				return err
			}
			device, _ := cmd.Flags().GetBool("device")
			if v, err := strconv.ParseBool(os.Getenv("INFRACOST_CLI_OAUTH_USE_DEVICE_FLOW")); err == nil && v {
				device = true
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), loginTimeout)
			defer cancel()
			token, method, err := login(ctx, cmd.ErrOrStderr(), c, device || !hasBrowser())
			if err != nil {
				return err
			}
			if err := c.Save(token); err != nil {
				return err
			}
			if auth.ForProduction(token) {
				g.track(telemetry.Of(analytics.TrackDramLogin, analytics.DramLoginProperties{Method: method}))
			}
			who, err := c.Who()
			if err != nil {
				return err
			}
			return emitResult(cmd, loginResult{Email: who.Email, Name: who.Name(), Org: who.Org, Token: c.TokenPath}, renderLogin)
		},
	}
	c.Flags().Bool("device", false, "Enter a code on another device instead of opening a local browser")
	return c
}

// login runs the browser flow, or the device flow when asked or when the
// callback port is taken, and says which one logged in. Prompts go to w so
// --json output stays clean.
func login(ctx context.Context, w io.Writer, c auth.Config, device bool) (*oauth2.Token, analytics.DramLoginMethod, error) {
	flow := auth.Flow{Show: func(url, code string) {
		if code == "" {
			_, _ = fmt.Fprintf(w, "Opening your browser to log in. If it does not open, visit:\n  %s\n", ui.Code(url))
			return
		}
		_, _ = fmt.Fprintf(w, "Visit %s and enter the code %s\n", ui.Code(url), ui.Bold(code))
	}}
	if hasBrowser() {
		flow.Open = openLoginPage
	}
	if device {
		token, err := c.Device(ctx, flow)
		return token, analytics.DramLoginMethod_Device, err
	}
	token, err := c.Browser(ctx, flow)
	if errors.Is(err, auth.ErrPortInUse) {
		_, _ = fmt.Fprintf(w, "Port %d is in use, so logging in with a code instead.\n", c.CallbackPort)
		token, err = c.Device(ctx, flow)
		return token, analytics.DramLoginMethod_Device, err
	}
	return token, analytics.DramLoginMethod_Browser, err
}

// hasBrowser reports whether a browser opened here would be in front of the
// user: not over SSH, and on Linux only with a display.
func hasBrowser() bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return false
	}
	switch runtime.GOOS {
	case "darwin", "windows":
		return true
	}
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func renderLogin(w io.Writer, r loginResult) error {
	v := render.NewView(w)
	v.Card("Logged in to Infracost Cloud", "as "+r.Name, "The infracost CLI uses this login too")
	if r.Org != nil {
		name := cmp.Or(r.Org.Name, r.Org.ID)
		v.Pair("Organization", name)
	}
	v.Pair("Token", fsutil.Tilde(r.Token))
	return v.Flush(w)
}
