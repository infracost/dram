package render

// This file renders reports and command results for the terminal.

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
	"github.com/shopspring/decimal"
	"golang.org/x/term"
)

// View lays out terminal output at a fixed width and writes it with Flush.
type View struct {
	width int
	color bool
	b     strings.Builder
}

func Terminal(w io.Writer) bool { f, ok := w.(*os.File); return ok && term.IsTerminal(int(f.Fd())) }
func NewView(w io.Writer) *View {
	width := 96
	if f, ok := w.(*os.File); ok && Terminal(w) {
		if n, _, e := term.GetSize(int(f.Fd())); e == nil {
			width = n
		}
	}
	return &View{width: max(20, min(width, ui.MaxBoxWidth)), color: Terminal(w) && ui.ColorEnabled()}
}
func Text(v any) string {
	if v == nil {
		return ""
	}
	return text.Printable(fmt.Sprint(v))
}
func money(usd decimal.Decimal) string { return "$" + usd.StringFixed(2) }
func moneyRange(lo, hi decimal.Decimal) string {
	a, b := money(lo), money(hi)
	if a == b {
		return a
	}
	return a + "–" + b
}
func (v *View) paint(s string, style func(string) string) string {
	if v.color {
		return style(s)
	}
	return s
}
func (v *View) line(s string) { v.b.WriteString(ansi.Wrap(s, v.width-2, "") + "\n") }
func (v *View) Paragraph(s string) {
	for _, line := range strings.Split(ansi.Wrap(s, v.width-4, ""), "\n") {
		v.b.WriteString("  " + line + "\n")
	}
}

// hang writes text after prefix, wrapping under the text rather than the prefix.
func (v *View) hang(prefix, text string) {
	if ansi.StringWidth(prefix) > v.width-10 {
		v.Paragraph(strings.TrimSpace(prefix))
		prefix = "    "
	}
	continuation := strings.Repeat(" ", ansi.StringWidth(prefix))
	width := max(8, v.width-2-ansi.StringWidth(prefix))
	for i, line := range strings.Split(ansi.Wrap(text, width, ""), "\n") {
		if i == 0 {
			v.b.WriteString(prefix + line + "\n")
		} else {
			v.b.WriteString(continuation + line + "\n")
		}
	}
}

func (v *View) section(s string) {
	v.b.WriteString("\n")
	v.line("  " + v.paint(s, ui.BoldBrand))
}
func (v *View) Hint(s string) { v.Paragraph(v.paint(ui.GlyphHint+" "+s, ui.Info)) }
func (v *View) Pair(label string, value any) {
	s := cmp.Or(Text(value), "Not available")
	v.Paragraph(v.paint(label+"  ", ui.Muted) + s)
}
func (v *View) Card(title string, lines ...string) { v.card(title, "", lines...) }

// SubtitledCard is a Card with a line directly under its title.
func (v *View) SubtitledCard(title, subtitle string, lines ...string) {
	v.card(title, subtitle, lines...)
}

func (v *View) card(title, subtitle string, lines ...string) {
	v.b.WriteByte('\n')
	content := v.paint(title, ui.BoldBrand)
	if subtitle != "" {
		content += "\n" + subtitle
	}
	content += "\n\n" + strings.Join(lines, "\n")
	// Wrap before applying the border so even paths and wide Unicode fit.
	content = ansi.Wrap(content, v.width-8, "")
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2).Width(v.width - 2).Render(content)
	v.b.WriteString(box + "\n")
}
func (v *View) Flush(w io.Writer) error { _, err := io.WriteString(w, v.b.String()); return err }
func (v *View) scheduleOn(r *collected.ScheduleOnResult) {
	v.Pair("Executable", r.Executable)
	if !r.ExecutableOnPath {
		v.Paragraph(v.paint(ui.GlyphWarn+" "+filepath.Dir(Text(r.Executable))+" is not on PATH; add it to run "+config.CommandName+" by name.", ui.Caution))
	}
	for _, path := range r.Files {
		v.Pair("File", path)
	}
	if r.Task != "" {
		v.Pair("Task", r.Task)
	}
	v.Pair("Log", r.Log)
	if r.Note != "" {
		v.Paragraph(Text(r.Note))
	}
	v.Paragraph("Each run uses your saved settings and agent logins, keeps to the per-run limits, and pauses an agent at its plan limit.")
	v.Hint("Check it with " + config.CommandName + " schedule; remove it with " + config.CommandName + " schedule off.")
}

func Duration(seconds int64) string {
	switch {
	case seconds%86400 == 0 && seconds > 0:
		return fmt.Sprintf("%dd", seconds/86400)
	case seconds%3600 == 0 && seconds > 0:
		return fmt.Sprintf("%dh", seconds/3600)
	case seconds%60 == 0 && seconds > 0:
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%ds", seconds)
}

// Setup presents saved settings and any background run setup installed.
func Setup(w io.Writer, r *collected.SetupResult) error {
	return renderView(w, func(v *View) {
		switch {
		case r.ScheduleSkipped != "":
			v.Card("Settings saved", "Background run skipped", Text(r.ScheduleSkipped))
		case r.Schedule == nil:
			v.Card("Settings saved", "The background run is off.")
		default:
			v.Card("Settings saved", "Background run on ("+Text(r.Schedule.Mechanism)+")")
		}
		v.Pair("Name", r.Name)
		v.Pair("State", r.StateDir)
		switch r.Telemetry {
		case "":
		case "on":
			v.Pair("Telemetry", "on; turn off with "+config.CommandName+" config set telemetry off")
		default:
			v.Paragraph("Telemetry is off. Turn it on with " + config.CommandName + " config set telemetry on.")
		}
		switch {
		case r.ScheduleSkipped != "":
			v.Hint("Run " + config.CommandName + " run to build a collected.")
		case r.Schedule != nil:
			v.scheduleOn(r.Schedule)
		default:
			v.Hint("Run " + config.CommandName + " run to build a report, or " + config.CommandName + " schedule on to run in the background.")
		}
	})
}

// renderView draws into a new view and flushes it to w.
func renderView(w io.Writer, draw func(*View)) error {
	v := NewView(w)
	draw(v)
	v.b.WriteByte('\n')
	return v.Flush(w)
}

// ScheduleOn presents schedule on.
func ScheduleOn(w io.Writer, r *collected.ScheduleOnResult) error {
	return renderView(w, func(v *View) {
		v.Card("Background run on", Text(r.Mechanism)+", every "+Duration(r.IntervalSeconds))
		v.scheduleOn(r)
	})
}

// PluginInstall presents plugin install.
func PluginInstall(w io.Writer, r *collected.PluginInstallResult) error {
	return renderView(w, func(v *View) {
		switch r.Action {
		case collected.PluginCurrent:
			v.Card("Claude Code plugin already current", "Version "+r.Version)
		case collected.PluginUpdated:
			v.Card("Claude Code plugin updated", r.PreviousVersion+" → "+r.Version)
		default:
			v.Card("Claude Code plugin installed", "Version "+r.Version)
		}
		v.Pair("Marketplace", r.Bundle)
		if r.ReplacedMarketplace != "" {
			v.Pair("Replaced", r.ReplacedMarketplace)
		}
		if r.Disabled {
			v.Paragraph(v.paint(ui.GlyphWarn+" The plugin is turned off, so /dram does not load. Turn it on with: claude plugin enable dram@dram", ui.Caution))
		}
		if r.Action != collected.PluginCurrent {
			v.Hint("Restart Claude Code to load it, then type /dram for a summary.")
		}
	})
}

// ScheduleOff presents schedule off.
func ScheduleOff(w io.Writer, r *collected.ScheduleOffResult) error {
	return renderView(w, func(v *View) {
		if len(r.Removed) == 0 {
			v.Card("Background run already off", "Nothing to remove")
			return
		}
		v.Card("Background run off", "Saved settings and reports are kept")
		for _, item := range r.Removed {
			v.Pair("Removed", item)
		}
	})
}

// ScheduleStatus presents `schedule` with no argument: whether the
// background run is on, the next and last run, and paused agents.
func ScheduleStatus(w io.Writer, r *collected.ScheduleStatus) error {
	return renderView(w, func(v *View) {
		state := "Off"
		switch {
		case r.Installed && r.SchedulerLoaded:
			state = "On"
		case r.Installed:
			state = v.paint("Installed but not loaded by the scheduler", ui.Caution)
		case r.SchedulerLoaded:
			state = "On, but installed from another state directory"
		}
		v.Card("Background run", state)
		if installation := r.Installation; installation != nil {
			v.Pair("Every", Duration(installation.IntervalSeconds))
			v.Pair("Using", installation.Mechanism)
		}
		if next := text.TimeString(r.NextRun); next != "" {
			v.Pair("Next run", next)
		}
		if last := r.LastRun; last != nil {
			summary := Text(last.Status)
			if last.Findings != nil {
				summary += ", " + text.Plural(*last.Findings, "recommendation")
			}
			v.Pair("Last run", text.Time(last.FinishedAt)+", "+summary)
			if last.Error != "" {
				v.Paragraph(v.paint(ui.GlyphWarn+" "+Text(last.Error), ui.Caution))
			}
		} else {
			v.Pair("Last run", "none yet")
		}
		for _, limit := range r.AgentPauses {
			v.Pair("Paused", AgentName(Text(limit.Agent))+" until "+text.Time(limit.ResetsAt))
		}
		switch {
		case !r.Installed && r.SchedulerLoaded:
			v.Hint("Run " + config.CommandName + " schedule on to run it from this state directory instead.")
		case !r.Installed:
			v.Hint("Run " + config.CommandName + " schedule on to run in the background.")
		}
	})
}

// WorkspaceFilter warns that the review is narrowed to one folder, and how
// to widen it.
func (v *View) WorkspaceFilter(workspace string) {
	if w := Text(workspace); w != "" {
		v.Paragraph(v.paint(WorkspaceFilter(w)+".", ui.Caution))
		v.Paragraph(v.paint("To include every session, run without --workspace", ui.Muted))
	}
}
