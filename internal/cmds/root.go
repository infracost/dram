// Package cmds implements the dram commands.
package cmds

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/infracost/dram/internal/auth"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/ui"
	"github.com/infracost/dram/version"
	"github.com/spf13/cobra"
)

// globals are the flags every command takes and the usage events it records.
type globals struct {
	state  string
	events []telemetry.Event
}

func (g *globals) stateDir() *pipeline.StateDir { return pipeline.New(g.state) }

func (g *globals) track(events ...telemetry.Event) { g.events = append(g.events, events...) }

// finishTelemetry sends the events a command recorded, with consent read from
// the saved settings and the environment. Telemetry sends the login only to
// Infracost's own endpoint.
func (g *globals) finishTelemetry(ctx context.Context) {
	events := g.events
	g.events = nil
	state := g.state
	consent := func() telemetry.Status {
		s, err := config.LoadSettings(state)
		if err != nil {
			return telemetry.Status{Mode: telemetry.Unanswered}
		}
		return telemetryConsent(s)
	}
	telemetry.Send(ctx, g.telemetryOptions(consent), events)
}

func (g *globals) telemetryOptions(consent func() telemetry.Status) telemetry.Options {
	state := g.state
	return telemetry.Options{
		State: state, Version: version.Version, Client: telemetry.ClientOf(os.Getenv(telemetry.EnvClient)),
		Endpoint: os.Getenv(telemetry.EnvEndpoint), Consent: consent, Identity: telemetryIdentity,
		Install: func() telemetry.InstallState { return installState(state, time.Now()) },
	}
}

// telemetryIdentity is the saved Infracost Cloud login, read without a
// refresh so telemetry's short deadline cannot spend the refresh token. An
// expired login sends events without one until the next run refreshes it,
// since the API would only log it as invalid. A login for another API is left out.
func telemetryIdentity() telemetry.Identity {
	c := auth.Files()
	token, err := c.Saved()
	if err != nil || !token.Valid() || !auth.ForProduction(token) {
		return telemetry.Identity{}
	}
	id := telemetry.Identity{Token: token.AccessToken}
	if who, err := c.Who(); err == nil && who.Org != nil {
		id.OrgID = who.Org.ID
	}
	return id
}

// telemetryConsent is whether usage data is sent, from the saved settings
// and the environment.
func telemetryConsent(s *config.Settings) telemetry.Status {
	return telemetry.Resolve(s.Telemetry, os.Getenv)
}

// instrument runs finishTelemetry after every command, whether it failed or not.
func instrument(c *cobra.Command, g *globals) {
	if run := c.RunE; run != nil {
		c.RunE = func(cmd *cobra.Command, args []string) error {
			err := run(cmd, args)
			g.finishTelemetry(context.WithoutCancel(cmd.Context()))
			return err
		}
	}
	for _, sub := range c.Commands() {
		instrument(sub, g)
	}
}

// Root returns the dram command tree.
func Root() *cobra.Command {
	g := &globals{}
	root := &cobra.Command{
		Use:   config.CommandName,
		Short: "Dram reviews how you work with AI coding agents, on this machine",
		Long: "Dram reads your local Claude Code, Codex and Copilot logs and reviews how you work with them.\n" +
			"Only setup, run and schedule spend agent quota or change your system.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.CompletionOptions.HiddenDefaultCmd = true
	f := root.PersistentFlags()
	stateDir, stateErr := config.DefaultStateDir()
	f.StringVar(&g.state, "state-dir", stateDir, "Where settings, cache and reports are kept")
	f.Bool("json", false, "Print JSON")
	f.Bool("no-color", false, "Turn off color")
	f.Bool("debug", false, "Print debug logs to stderr")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if noColor, _ := cmd.Flags().GetBool("no-color"); noColor {
			ui.DisableColor()
		}
		if debug, _ := cmd.Flags().GetBool("debug"); debug {
			slog.SetDefault(slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: slog.LevelDebug})))
		}
		if stateErr != nil && !cmd.Flags().Changed("state-dir") {
			return fmt.Errorf("find the state directory (set --state-dir): %w", stateErr)
		}
		state, err := filepath.Abs(g.state)
		if err != nil {
			return err
		}
		g.state = state
		return nil
	}
	cobra.EnableCommandSorting = false
	root.AddCommand(setupCommand(g), runCommand(g), reportCommand(g), evidenceCommand(g), recommendationsCommand(g), statsCommand(g), scheduleCommand(g), doctorCommand(g), configCommand(g), packCommand(g), loginCommand(g), logoutCommand(), versionCommand())
	instrument(root, g)
	return root
}

func asJSON(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool("json")
	return v
}

// emitResult prints a command result as JSON with --json, otherwise as text.
func emitResult[T any](cmd *cobra.Command, result T, render func(io.Writer, T) error) error {
	if asJSON(cmd) {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
	}
	return render(cmd.OutOrStdout(), result)
}

// runAIProgress runs action with a spinner on stderr when stdout and stderr
// are terminals and --json is off.
func runAIProgress(ctx context.Context, cmd *cobra.Command, title string, action func(context.Context) error) error {
	if !asJSON(cmd) && render.Terminal(cmd.OutOrStdout()) && cmd.ErrOrStderr() == os.Stderr && render.Terminal(os.Stderr) {
		return ui.RunWithSpinnerErr(ctx, title, action)
	}
	return action(ctx)
}

// startBrowser opens url and returns without waiting for the opener to exit.
func startBrowser(url string) error {
	c := browserCommand(context.Background(), url)
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}

// browserCommand is the platform's opener for a page path or URL.
func browserCommand(ctx context.Context, path string) *exec.Cmd {
	switch runtime.GOOS {
	case "darwin":
		return exec.CommandContext(ctx, "open", path) // #nosec G204 -- the platform opener, given a page path or URL
	case "windows":
		return exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", path) // #nosec G204 -- the platform opener, given a page path or URL
	}
	return exec.CommandContext(ctx, "xdg-open", path) // #nosec G204 -- the platform opener, given a page path or URL
}
