package cmds

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/registry"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/spf13/cobra"
)

// pluginSummary is the part of a saved run the Claude Code plugin reads: when
// it ran and what it covered.
type pluginSummary struct {
	SchemaVersion int          `json:"schema_version"`
	FinishedAt    string       `json:"finished_at"`
	Window        store.Window `json:"window"`
	Sessions      int          `json:"sessions"`
	Packs         []store.Pack `json:"packs"`
	// Findings is always empty: no plugin code reads it, and the plugin saves
	// this to disk. It stays so the plugin still reads the JSON as a summary.
	Findings []store.Recommendation `json:"findings"`
}

// summaryCommand prints the summary the Claude Code plugin reads, for recs
// --summary and report --summary. It needs no pack installed.
func summaryCommand(g *globals, cmd *cobra.Command) error {
	if !asJSON(cmd) {
		return fmt.Errorf("--summary needs --json")
	}
	opened, _ := cmd.Flags().GetString("opened")
	if opened != "" && opened != "command" && opened != "agent" {
		return fmt.Errorf("--opened must be command or agent")
	}
	result, err := store.LoadLatest(g.stateDir().Path)
	if os.IsNotExist(err) {
		return errNoReport
	}
	if err != nil {
		return err
	}
	// The plugin also reads the summary in the background, which is not
	// someone viewing it; it passes --opened when the developer opens it.
	if opened != "" {
		g.track(telemetry.Of(analytics.TrackDramReportViewed, analytics.DramReportViewedProperties{Format: analytics.DramReportViewedFormat_Plugin, FromAgent: opened == "agent"}))
	}
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	return encoder.Encode(summarize(result))
}

// summaryFlags adds --summary and the hidden --opened to c.
func summaryFlags(c *cobra.Command) {
	f := c.Flags()
	f.Bool("summary", false, "With --json, keep only what the Claude Code plugin reads")
	f.String("opened", "", "What opened the Claude Code plugin's view: command or agent, or hint for the list")
	_ = f.MarkHidden("opened")
}

// summarize keeps what the Claude Code plugin reads of a saved run. No pack
// free text goes out, as packsOf says.
func summarize(r *store.Run) pluginSummary {
	return pluginSummary{
		SchemaVersion: r.SchemaVersion,
		FinishedAt:    r.FinishedAt.Format(time.RFC3339),
		Window:        r.Window,
		Sessions:      r.Sessions,
		Packs:         packsOf(r.Packs),
		Findings:      []store.Recommendation{},
	}
}

// packsOf keeps only the fields the plugin labels with. The plugin hands what
// it reads to a model, so no free text from a pack and no local path goes out.
func packsOf(packs []store.Pack) []store.Pack {
	out := make([]store.Pack, 0, len(packs))
	for _, p := range packs {
		out = append(out, store.Pack{ID: p.ID, Version: p.Version, Trust: p.Trust, Repo: publicRepo(p.Repo), Kind: p.Kind})
	}
	return out
}

// publicRepo is a pack's repository, or nothing when it is a path registry's
// directory on this machine, which names the person and their files.
func publicRepo(repo string) string {
	if registry.IsPath(repo) {
		return ""
	}
	return repo
}
