package cmds

import (
	"context"
	"fmt"
	"io"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
	"github.com/spf13/cobra"
)

// preview is what `run --preview` shows: the packs and patterns that would
// run, and the sessions they would run over.
type preview struct {
	Window    collected.Window `json:"window"`
	Workspace string           `json:"workspace,omitempty"`
	Sessions  int              `json:"sessions"`
	Turns     int              `json:"turns"`
	Packs     []previewPack    `json:"packs"`
}

type previewPack struct {
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	Trust    string   `json:"trust,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	Patterns []string `json:"patterns"`
	// Skipped are the patterns that name a check this build does not run.
	Skipped []string `json:"skipped,omitempty"`
}

// runPreview reads the logs and lists what would run. It calls no model and
// writes nothing.
func runPreview(cmd *cobra.Command, w *pipeline.StateDir, cfg config.RunConfig, set *pack.Set) error {
	var p *preview
	err := runAIProgress(cmd.Context(), cmd, "Reading local AI histories…", func(ctx context.Context) error {
		input, err := w.Preview(ctx, cfg)
		if err != nil {
			return err
		}
		p = buildPreview(input, set)
		return nil
	})
	if err != nil {
		return err
	}
	return emitResult(cmd, p, renderPreview)
}

func buildPreview(r *collected.Report, set *pack.Set) *preview {
	p := &preview{Packs: []previewPack{}}
	if r.Activity != nil {
		p.Window, p.Workspace = r.Activity.Window, r.Activity.Workspace
		p.Sessions = len(r.Activity.Sessions)
	}
	p.Turns = len(checks.NewInput(r).Turns)
	if set == nil {
		return p
	}
	for _, one := range set.Packs() {
		view := previewPack{ID: one.Manifest.ID, Version: one.Manifest.Version, Trust: string(one.Trust), Kind: string(one.Origin.Kind), Patterns: []string{}}
		for _, pat := range one.Patterns {
			if !pat.Enabled() {
				continue
			}
			entries := pat.CodeChecks()
			ran := len(entries) > 0
			for _, entry := range entries {
				block, _ := entry["block"].(string)
				ran = ran && checks.Implemented(block)
			}
			if ran && gateRuns(pat) {
				view.Patterns = append(view.Patterns, pat.Manifest.ID)
			} else {
				view.Skipped = append(view.Skipped, pat.Manifest.ID)
			}
		}
		p.Packs = append(p.Packs, view)
	}
	return p
}

// gateRuns reports whether this build runs the pattern's applies_to block. A
// pattern narrowed by a gate it cannot run is counted against nothing.
func gateRuns(pat *pack.Pattern) bool {
	one := pat.AppliesTo()
	if one == nil {
		return true
	}
	block, _ := one["block"].(string)
	return checks.GateImplemented(block)
}

func renderPreview(w io.Writer, p *preview) error {
	v := render.NewView(w)
	window := "no activity"
	if !p.Window.Start.IsZero() {
		window = text.Range(p.Window.Start, p.Window.End)
	}
	v.Card("Run preview", "Nothing was sent to a model", window)
	v.WorkspaceFilter(p.Workspace)
	v.Pair("Sessions to read", text.Grouped(p.Sessions))
	v.Pair("Turns to check", text.Grouped(p.Turns))
	for _, one := range p.Packs {
		label := one.ID + " " + one.Version
		if one.Kind == string(pack.KindLocal) {
			label += " (local)"
		}
		if one.Trust == string(pack.TrustUnverified) {
			label += " (unverified)"
		}
		v.Pair(label, fmt.Sprintf("%s would run", text.Plural(len(one.Patterns), "pattern")))
		for _, id := range one.Patterns {
			v.Paragraph("  " + ui.GlyphSeparator + " " + id)
		}
		if n := len(one.Skipped); n > 0 {
			v.Pair("Waiting on a check", text.Plural(n, "pattern")+" this build does not run yet")
		}
	}
	v.Paragraph("- No pattern calls a model, so this run uses none of your agent plan.")
	v.Hint("Run " + config.CommandName + " run to check these sessions.")
	return v.Flush(w)
}
