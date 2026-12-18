package cmds

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/registry"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
	"github.com/infracost/dram/packs"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
)

func packCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "pack",
		Short: "Work on packs: the data that names which checks run and what they say",
		Long: "A pack is a directory of YAML and Markdown that names library blocks in this CLI and supplies their parameters and text. It holds no executable code.\n" +
			"Only install, update and registry add reach the network; everything else reads files already on disk.",
	}
	c.AddCommand(
		packListCommand(g), packShowCommand(g), packSearchCommand(g),
		packInstallCommand(g), packUninstallCommand(g), packUpdateCommand(g),
		packRegistryCommand(g), packValidateCommand(), packEvalCommand(), packReplayCommand(g),
		packTrustCommand(g),
	)
	return c
}

func packValidateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "validate DIR",
		Short: "Check a pack directory, or a repository that offers packs",
		Long: "Read a pack and refuse it if a field is unknown, a block is not one this CLI has, a block is given a parameter it does not take, or min_cli is above this build.\n" +
			"Given a directory holding " + pack.IndexName + ", check that index and every pack it names, which is what install will do.\n" +
			"An error names the file and the field at fault.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if b, err := os.ReadFile(filepath.Join(args[0], pack.IndexName)); err == nil {
				return validateIndex(cmd.OutOrStdout(), args[0], b)
			}
			p, err := loadOne(args[0])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "\n%s %s is valid: %s\n", p.Manifest.ID, p.Manifest.Version, text.Plural(len(p.Patterns), "pattern"))
			return err
		},
	}
}

func packShowCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "show",
		Short: "Show the loaded packs and what each pattern looks for",
		Long: "Show what loading produced: every pack, its patterns, and what each one is for.\n" +
			"With no --dir this is what is built into the binary. --blocks adds the library blocks each pattern names, which is what a pack author tunes.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, _ := cmd.Flags().GetString("dir")
			set, err := loadPacks(g.state, dir)
			if err != nil {
				return err
			}
			blocks, _ := cmd.Flags().GetBool("blocks")
			views := packViews(set)
			if dir != "" {
				views = fromDir(views, dir)
			}
			return emitResult(cmd, views, spaced(func(w io.Writer, v []packView) error {
				return writePacks(w, v, blocks)
			}))
		},
	}
	c.Flags().String("dir", "", "Load this pack directory instead of the one built in")
	c.Flags().Bool("blocks", false, "Also show the library blocks each pattern names")
	return c
}

// loadPacks reads the directory asked for, or the packs built in, installed
// and pinned. A directory is read beside the built-in ones, so reuse resolves.
func loadPacks(state, dir string) (*pack.Set, error) {
	pol, err := registry.Policy(state)
	if err != nil {
		return nil, err
	}
	if dir != "" {
		return warnSkipped(pack.LoadAll(packs.FS(), packs.Roots, localSource(dir), pol))
	}
	return loadWithLocal(state, "")
}

// localSource is a directory the person named on the command line, which is
// as trustworthy as they are.
func localSource(dir string) []pack.Source {
	return []pack.Source{{ID: dir, Dir: dir, Kind: pack.KindLocal}}
}

// loadWithLocal reads the packs built in, installed and pinned, then the
// working pack in local, which replaces any of them with the same id. A fault
// in the working pack is an error, not a warning: its author is the reader.
func loadWithLocal(state, local string) (*pack.Set, error) {
	sources, pol, err := addedSources(state)
	if err != nil {
		return nil, err
	}
	if local != "" {
		if err := registry.NoLinks(local, filepath.Base(local)); err != nil {
			return nil, err
		}
		sources = append(sources, localSource(local)...)
	}
	set, err := pack.LoadAll(packs.FS(), packs.Roots, sources, pol)
	if err != nil {
		return nil, err
	}
	if err := set.Refused(local); err != nil {
		return nil, err
	}
	return warnSkipped(set, nil)
}

// addedSources are the installed and pinned packs and the policy they load
// under, so every load of them admits the same set.
func addedSources(state string) ([]pack.Source, pack.Policy, error) {
	pol, err := registry.Policy(state)
	if err != nil {
		return nil, pol, err
	}
	sources, err := registry.Dirs(state, ".")
	return sources, pol, err
}

// warnedSkips are the skips already named in this process. The browser
// reloads the packs on every action, and a warning written then would land
// on its screen.
var warnedSkips sync.Map

// warnSkipped names what the set left out on stderr, once per process, so a
// dropped pack or pattern is not mistaken for one that found nothing.
func warnSkipped(set *pack.Set, err error) (*pack.Set, error) {
	if set != nil {
		for _, s := range set.Skipped() {
			line := "Pack left out: " + text.Printable(fsutil.Tilde(s.Source)) + ": " + text.Printable(s.Reason)
			// Through ui's output, so a spinner draws it above itself.
			if _, seen := warnedSkips.LoadOrStore(line, true); !seen {
				ui.Warn(line)
			}
		}
	}
	return set, err
}

// loadOne reads one pack directory as part of a set, so the checks that only
// a whole set can make — id scoping, reuse, parameter adds — run on it too.
func loadOne(dir string) (*pack.Pack, error) {
	if err := registry.NoLinks(dir, filepath.Base(dir)); err != nil {
		return nil, err
	}
	// No policy: this validates a directory's structure, which an admin's
	// decision about what may run does not change.
	set, err := pack.LoadAll(packs.FS(), packs.Roots, localSource(dir), pack.Policy{})
	if err != nil {
		return nil, err
	}
	// A fault only drops the pack from a loaded set; installing one is where
	// it has to be refused.
	if err := set.Refused(dir); err != nil {
		return nil, err
	}
	for _, p := range set.Packs() {
		if p.Source == dir {
			return p, nil
		}
	}
	return nil, fmt.Errorf("%s holds no pack", dir)
}

// fromDir keeps only the pack that was asked for, since the built-in ones
// were loaded only so reuse could resolve against them.
func fromDir(views []packView, dir string) []packView {
	for _, v := range views {
		if v.Source == fsutil.Tilde(dir) {
			return []packView{v}
		}
	}
	return views
}

// packView is one loaded pack, as shown and as JSON.
type packView struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	Description string        `json:"description,omitempty"`
	Source      string        `json:"source"`
	MinCLI      string        `json:"min_cli,omitempty"`
	Trust       string        `json:"trust,omitempty"`
	Repo        string        `json:"repo,omitempty"`
	Patterns    []patternView `json:"patterns"`
}

type patternView struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Summary string          `json:"summary,omitempty"`
	Group   string          `json:"group,omitempty"`
	Status  string          `json:"status"`
	Enabled bool            `json:"enabled"`
	Reuses  string          `json:"reuses,omitempty"`
	Blocks  []pack.BlockRef `json:"blocks"`
}

// packViews turns a loaded set into what show prints.
func packViews(set *pack.Set) []packView {
	views := make([]packView, 0, len(set.Packs()))
	for _, p := range set.Packs() {
		groups := map[string]string{}
		for _, g := range p.Groups {
			groups[g.ID] = g.Name
		}
		v := packView{
			ID: p.Manifest.ID, Name: p.Manifest.Name, Version: p.Manifest.Version,
			Description: oneLine(p.Manifest.Description), Source: fsutil.Tilde(p.Source), MinCLI: p.Manifest.MinCLI,
			Trust: string(p.Trust), Repo: p.Origin.Repo,
			Patterns: make([]patternView, 0, len(p.Patterns)),
		}
		for _, pat := range p.Patterns {
			status := pat.Manifest.Status
			if status == "" {
				status = "stable"
			}
			refs := pat.Blocks()
			if refs == nil {
				refs = []pack.BlockRef{}
			}
			one := patternView{
				ID: pat.Manifest.ID, Name: patternName(pat), Summary: oneLine(pat.Text.Summary),
				Group: groups[pat.Manifest.Group], Status: status, Enabled: pat.Enabled(), Blocks: refs,
			}
			if pat.Base != nil {
				one.Reuses = pat.Base.Manifest.ID
			}
			v.Patterns = append(v.Patterns, one)
		}
		views = append(views, v)
	}
	return views
}

// patternName is what to call a pattern: its own words, or its directory
// when it has none.
func patternName(pat *pack.Pattern) string {
	if pat.Text.Name != "" {
		return pat.Text.Name
	}
	return pat.Name
}

// oneLine folds wrapped YAML prose back into a single line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// writePacks prints each pack and what its patterns are for, grouped the way
// the pack groups them.
func writePacks(w io.Writer, views []packView, blocks bool) error {
	var err error
	line := func(format string, a ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format, a...)
		}
	}
	paint := painter(w)
	for i, v := range views {
		if i > 0 {
			line("\n")
		}
		line("%s", row(paint(ui.BoldBrand, v.ID), v.Version, v.Source))
		if v.Trust == string(pack.TrustUnverified) {
			line("  %s\n", paint(ui.Caution, packBadge(v)))
		}
		if v.Description != "" {
			line("%s", indent(v.Description, "  ", 76))
		}
		if v.MinCLI != "" {
			line("  needs CLI %s or later\n", v.MinCLI)
		}
		group := ""
		for _, pat := range v.Patterns {
			if pat.Group != group {
				group = pat.Group
				line("\n  %s\n", paint(ui.Bold, orElse(group, "Ungrouped")))
			}
			line("    %s%s\n", pat.Name, badge(pat))
			if pat.Summary != "" {
				line("%s", indent(pat.Summary, "      ", 72))
			}
			if pat.Reuses != "" {
				line("      reuses %s\n", pat.Reuses)
			}
			if !blocks {
				continue
			}
			for _, b := range pat.Blocks {
				line("      %-34s %s\n", b.Field, b.Name)
			}
		}
	}
	return err
}

// packBadge marks a pack whose prompt text came from a source that is
// neither built in nor allowed, and says where it came from.
func packBadge(v packView) string {
	if v.Repo == "" {
		return "[unverified]"
	}
	return "[unverified] from " + v.Repo
}

// badge says what is not the ordinary case: a pattern that is off, or one
// not yet stable.
func badge(pat patternView) string {
	var out []string
	if pat.Status != "stable" {
		out = append(out, pat.Status)
	}
	if !pat.Enabled {
		out = append(out, "off")
	}
	if len(out) == 0 {
		return ""
	}
	return "  [" + strings.Join(out, ", ") + "]"
}

func orElse(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// indent wraps prose to width and puts prefix on every line.
// packColumn is the width the id or repo column is padded to. Every pack
// listing uses it, so two of them read as one set of columns rather than
// each lining up only with itself.
const packColumn = 34

// packDetail is how much room the line after that column has, so a long
// description is clipped rather than wrapping out of the column.
const packDetail = 44

// row is one listing line: a name in the shared column, then its detail. A
// name wider than the column keeps two spaces after it rather than running
// into what follows.
func row(name string, detail ...string) string {
	out := name
	for _, d := range detail {
		if d == "" {
			continue
		}
		// Measured as it is seen, so a painted name still lines up.
		if pad := packColumn - ansi.StringWidth(out); pad > 0 {
			out += strings.Repeat(" ", pad)
		} else {
			out += "  "
		}
		out += d
	}
	return strings.TrimRight(out, " ") + "\n"
}

// clip keeps a description to one column's worth, with an ellipsis when it
// did not fit.
func clip(s string) string {
	s = strings.Join(strings.Fields(text.Printable(s)), " ")
	if len([]rune(s)) <= packDetail {
		return s
	}
	return string([]rune(s)[:packDetail-1]) + "\u2026"
}

func indent(s, prefix string, width int) string {
	var out, line strings.Builder
	for _, word := range strings.Fields(s) {
		if line.Len() > 0 && line.Len()+1+len(word) > width {
			out.WriteString(prefix + line.String() + "\n")
			line.Reset()
		}
		if line.Len() > 0 {
			line.WriteString(" ")
		}
		line.WriteString(word)
	}
	if line.Len() > 0 {
		out.WriteString(prefix + line.String() + "\n")
	}
	return out.String()
}

// validateIndex checks a repository that offers packs: the index itself, then
// every pack it names, the way install will.
func validateIndex(w io.Writer, dir string, b []byte) error {
	idx, err := pack.ParseIndex(b, "")
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "\n%s is valid: %s offered\n", pack.IndexName, text.Plural(len(idx.Packs), "pack")); err != nil {
		return err
	}
	for _, e := range idx.Packs {
		if e.Repo != "" {
			if _, err := fmt.Fprintf(w, "  %s", row(e.ID, "", "in "+e.Repo+", not checked from here")); err != nil {
				return err
			}
			continue
		}
		p, err := loadOne(filepath.Join(dir, filepath.FromSlash(e.Path)))
		if err != nil {
			return err
		}
		if p.Manifest.ID != e.ID {
			return fmt.Errorf("%s offers %s, but that pack calls itself %s", pack.IndexName, e.ID, p.Manifest.ID)
		}
		if _, err := fmt.Fprintf(w, "  %s", row(p.Manifest.ID, p.Manifest.Version, text.Plural(len(p.Patterns), "pattern"))); err != nil {
			return err
		}
	}
	return nil
}

// spaced renders after a blank line, so output does not sit flush against the
// command that was typed. --json is untouched.
func spaced[T any](render func(io.Writer, T) error) func(io.Writer, T) error {
	return func(w io.Writer, v T) error {
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
		return render(w, v)
	}
}

// painter styles text only for a terminal, so piped output carries no escape
// codes. --no-color is already handled by the ui helpers themselves.
func painter(w io.Writer) func(func(string) string, string) string {
	if render.Terminal(w) {
		return func(style func(string) string, s string) string { return style(s) }
	}
	return func(_ func(string) string, s string) string { return s }
}

// packTrustCommand opts in to a source the allow-list does not cover. It is
// saved here, never read from a project, so a clone cannot opt anyone in.
func packTrustCommand(g *globals) *cobra.Command {
	var all bool
	c := &cobra.Command{
		Use:   "trust ID|REPO",
		Short: "Opt in to loading packs from a source that is not on the allow-list",
		Long: "Packs from outside the allow-list do not load until you say so here.\n" +
			"Given a pack id, this trusts that one pack from the repository it was installed from.\n" +
			"Given a repository, or --all, it trusts every pack that repository ships, now and later.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			entry, err := trustEntry(g.state, args[0], all)
			if err == nil {
				err = saveTrust(g.state, entry)
			}
			g.packChanged(analytics.DramPackChangedAction_Trust, "", 1, err)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "\nTrusted %s\n", entry)
			return err
		},
	}
	c.Flags().BoolVar(&all, "all", false, "Trust every pack the repository ships, not just this one")
	return c
}

// trustEntry is what gets saved: repo@id for one installed pack, or a bare
// repo for every pack a repository ships.
func trustEntry(state, arg string, all bool) (string, error) {
	s, err := registry.LoadStore(state)
	if err != nil {
		return "", err
	}
	// repo@id names both halves, for a pack no added registry offers: one a
	// project pins from a repository this machine has never added.
	if repo, id, found := strings.Cut(arg, "@"); found && repo != "" && id != "" {
		return scoped(registry.Qualify(repo), id, all), nil
	}
	if i, ok := s.Pack(arg); ok {
		return scoped(i.Repo, i.ID, all), nil
	}
	// The refusals name an id that is usually not installed yet, which is
	// the whole reason the person is running this.
	if _, e, err := s.Offered(arg); err == nil {
		return scoped(e.Repo, e.ID, all), nil
	}
	if registry.IsPath(arg) || strings.Contains(arg, ".") {
		return registry.Qualify(arg), nil
	}
	return "", fmt.Errorf("%s is not a pack an added registry offers, an installed pack, or a repository; name it as <repo>@%s to trust it anyway", arg, arg)
}

// saveTrust adds an opt-in to the saved settings, which is where opt-ins
// live; a project must never be able to grant one.
func saveTrust(state, entry string) error {
	return config.UpdateSettings(state, func(s *config.Settings) error {
		if !slices.Contains(s.Packs.AllowUnverified, entry) {
			s.Packs.AllowUnverified = append(s.Packs.AllowUnverified, entry)
		}
		return nil
	})
}

// scoped is the saved entry: repo@id for one pack, or a bare repo for every
// pack that repository ships.
func scoped(repo, id string, all bool) string {
	if all {
		return repo
	}
	return repo + "@" + id
}
