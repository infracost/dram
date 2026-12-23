package cmds

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
)

// configRow is one setting as `config list` and `config get` show it.
type configRow struct {
	Key     string `json:"key"`
	Type    string `json:"type"`
	Value   any    `json:"value"`
	Default any    `json:"default"`
	Set     bool   `json:"set"`
	Help    string `json:"help"`
	// main settings are shown by config list without --all.
	main bool
}

func configRowFor(s *config.Settings, k config.Key) configRow {
	return configRow{Key: k.Name, Type: k.Type(), Value: displayValue(k.Value(s)), Default: displayValue(k.Default()), Set: s.IsSet(k.Name), Help: k.Help, main: k.Main}
}

func displayValue(v any) any {
	if _, ok := v.([]string); ok {
		return v
	}
	return config.Format(v)
}

func configCommand(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "config", Short: "Read and change settings", Args: cobra.NoArgs}
	list := &cobra.Command{Use: "list", Short: "Show the main settings and any you have changed", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		s, err := config.LoadSettings(g.state)
		if err != nil {
			return err
		}
		rows := []configRow{}
		for _, k := range config.Keys() {
			rows = append(rows, configRowFor(s, k))
		}
		if asJSON(cmd) {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(rows)
		}
		all, _ := cmd.Flags().GetBool("all")
		return renderConfigList(cmd.OutOrStdout(), rows, all)
	}}
	list.Flags().Bool("all", false, "Show every setting, grouped by section")
	get := &cobra.Command{Use: "get KEY", Short: "Show one setting", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		s, err := config.LoadSettings(g.state)
		if err != nil {
			return err
		}
		k, err := config.Lookup(args[0])
		if err != nil {
			return err
		}
		row := configRowFor(s, k)
		if asJSON(cmd) {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(row)
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), config.Format(k.Value(s)))
		return err
	}}
	set := &cobra.Command{Use: "set KEY VALUE...", Short: "Change a setting (lists take several values)", Long: "Change a setting. Lists take several values, or one JSON array. An empty value returns the default.\nEverything after KEY is a value, so put global flags before it.", Example: "  " + config.CommandName + " config set limits.parallel_calls 2\n  " + config.CommandName + " config set agents.claude.args --as=work", Args: cobra.MinimumNArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		return changeSetting(cmd, g, args[0], func(s *config.Settings) error { return s.Set(args[0], args[1:]...) })
	}}
	unset := &cobra.Command{Use: "unset KEY", Short: "Return a setting to its default", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return changeSetting(cmd, g, args[0], func(s *config.Settings) error { return s.Unset(args[0]) })
	}}
	set.Flags().SetInterspersed(false)
	c.AddCommand(list, get, set, unset)
	return c
}

func changeSetting(cmd *cobra.Command, g *globals, name string, change func(*config.Settings) error) error {
	if name == "telemetry" {
		g.sendIfTurningOff(cmd.Context(), change)
	}
	var row configRow
	err := config.UpdateSettings(g.state, func(s *config.Settings) error {
		if err := change(s); err != nil {
			return err
		}
		if err := validateSettings(s, g.state); err != nil {
			return err
		}
		if k, err := config.Lookup(name); err == nil {
			row = configRowFor(s, k)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if row.Key == "" {
		// config unset removed an unknown setting that stopped the settings
		// from loading.
		if asJSON(cmd) {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"key": name, "removed": true})
		}
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s removed\n", name)
		return err
	}
	if asJSON(cmd) {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(row)
	}
	value := listCell(row.Value)
	if !row.Set {
		value += " (default)"
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s = %s\n", row.Key, value); err != nil {
		return err
	}
	if name == "schedule.every" {
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Run %s schedule on to apply it to the background run.\n", config.CommandName)
	}
	return err
}

func renderConfigList(w io.Writer, rows []configRow, all bool) error {
	shown := []configRow{}
	for _, r := range rows {
		if all || r.Set || r.main {
			shown = append(shown, r)
		}
	}
	keyW, valueW := 0, 0
	for _, r := range shown {
		keyW = max(keyW, len(r.Key))
		valueW = max(valueW, len(listCell(r.Value)))
	}
	valueW = min(valueW, 30)
	section := ""
	for _, r := range shown {
		if s, _, _ := strings.Cut(r.Key, "."); all && s != section {
			if section != "" {
				_, _ = fmt.Fprintln(w)
			}
			section = s
		}
		value := listCell(r.Value)
		cell := value + strings.Repeat(" ", max(0, valueW-len(value)))
		switch {
		case r.Set:
			cell = ui.Bold(cell)
		case value == "-":
			cell = ui.Muted(cell)
		}
		help := r.Help
		if r.Set {
			help += " (default " + listCell(r.Default) + ")"
		}
		_, _ = fmt.Fprintf(w, "  %-*s  %s  %s\n", keyW, r.Key, cell, ui.Muted(help))
	}
	_, _ = fmt.Fprintln(w)
	if !all {
		_, _ = fmt.Fprintf(w, "  Showing %d of %d settings. %s shows every one.\n", len(shown), len(rows), ui.Code(config.CommandName+" config list --all"))
	}
	_, err := fmt.Fprintf(w, "  Change one with %s.\n", ui.Code(config.CommandName+" config set KEY VALUE"))
	return err
}

func listCell(v any) string {
	s := ""
	if list, ok := v.([]string); ok {
		s = strings.Join(list, ",")
	} else {
		s = fmt.Sprint(v)
	}
	if s == "" {
		return "-"
	}
	return s
}

// sendIfTurningOff sends the turned-off event before the change is saved:
// once it is saved, sending stops and the install id is deleted. It sends only
// when telemetry was turned on explicitly, so turning off the default sends
// nothing and makes no install id.
func (g *globals) sendIfTurningOff(ctx context.Context, change func(*config.Settings) error) {
	before, err := config.LoadSettings(g.state)
	if err != nil {
		return
	}
	if s := telemetryConsent(before); s.Mode != telemetry.On || s.Reason == telemetry.ReasonDefault {
		return
	}
	after, err := config.LoadSettings(g.state)
	if err != nil || change(after) != nil || telemetryConsent(after).Mode == telemetry.On {
		return
	}
	on := func() telemetry.Status { return telemetry.Status{Mode: telemetry.On} }
	telemetry.Send(context.WithoutCancel(ctx), g.telemetryOptions(on), []telemetry.Event{telemetry.Of(analytics.TrackDramTelemetryTurnedOff, analytics.DramTelemetryTurnedOffProperties{})})
}
