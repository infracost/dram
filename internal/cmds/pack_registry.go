package cmds

import (
	"fmt"
	"io"
	"sort"
	"strings"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/registry"
	"github.com/infracost/dram/internal/telemetry"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
	"github.com/infracost/dram/packs"

	"github.com/spf13/cobra"
)

// registryView is one added registry, as listed and as JSON.
type registryView struct {
	Repo  string `json:"repo"`
	Name  string `json:"name,omitempty"`
	Ref   string `json:"ref,omitempty"`
	Packs int    `json:"packs"`
}

// offerView is one pack a registry offers, whether or not it is installed.
type offerView struct {
	ID          string `json:"id"`
	Repo        string `json:"repo"`
	Description string `json:"description,omitempty"`
	Installed   bool   `json:"installed"`
}

// installedView is one installed pack and where it came from.
type installedView struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Repo    string `json:"repo"`
	Ref     string `json:"ref,omitempty"`
	SHA     string `json:"sha"`
}

func packRegistryCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "registry",
		Short: "Add and remove the repositories that offer packs",
		Long: "A registry is a repository with " + pack.IndexName + " at its root, listing the packs it offers.\n" +
			"Adding one reads that list and remembers it, so searching and listing afterwards make no network request.",
	}
	c.AddCommand(registryAddCommand(g), registryListCommand(g), registryShowCommand(g), registryRemoveCommand(g))
	return c
}

func registryAddCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "add REPO",
		Short: "Add a repository that offers packs, as owner/name or host/owner/name",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, _ := cmd.Flags().GetString("ref")
			r, err := registry.AddRegistry(cmd.Context(), g.state, args[0], ref)
			g.packChanged(analytics.DramPackChangedAction_RegistryAdd, "", 1, err)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "\nAdded %s: %s on offer\n", r.Repo, text.Plural(len(r.Packs), "pack"))
			return err
		},
	}
	c.Flags().String("ref", "", "Branch, tag or commit to read, instead of the default branch")
	return c
}

func registryListCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Show the repositories that have been added",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := registry.LoadStore(g.state)
			if err != nil {
				return err
			}
			views := make([]registryView, 0, len(s.Registries))
			for _, r := range s.Registries {
				views = append(views, registryView{Repo: r.Repo, Name: r.Name, Ref: r.Ref, Packs: len(r.Packs)})
			}
			return emitResult(cmd, views, spaced(writeRegistries))
		},
	}
}

// registryShow is one added registry with the packs it offers under it.
type registryShow struct {
	registryView
	Offers []offerView `json:"offers"`
}

func registryShowCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show the repositories that have been added, with the packs each one offers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := registry.LoadStore(g.state)
			if err != nil {
				return err
			}
			views := make([]registryShow, 0, len(s.Registries))
			for _, r := range s.Registries {
				one := registryShow{
					registryView: registryView{Repo: r.Repo, Name: r.Name, Ref: r.Ref, Packs: len(r.Packs)},
					Offers:       make([]offerView, 0, len(r.Packs)),
				}
				for _, e := range r.Packs {
					_, installed := s.Pack(e.ID)
					one.Offers = append(one.Offers, offerView{ID: e.ID, Repo: r.Repo, Description: e.Description, Installed: installed})
				}
				views = append(views, one)
			}
			return emitResult(cmd, views, spaced(writeRegistryShow))
		},
	}
}

func registryRemoveCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "remove REPO",
		Short: "Forget a repository and uninstall the packs taken from it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			gone, err := registry.RemoveRegistry(g.state, args[0])
			g.packChanged(analytics.DramPackChangedAction_RegistryRemove, "", 1, err)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(out, "\nRemoved %s\n", args[0]); err != nil {
				return err
			}
			for _, id := range gone {
				if _, err := fmt.Fprintf(out, "Uninstalled %s, which came from it\n", id); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func packSearchCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "search [TEXT]",
		Short: "Show the packs the added registries offer",
		Long:  "Search what the added registries offer, by id or description. Reads the lists already saved, so it makes no network request.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := registry.LoadStore(g.state)
			if err != nil {
				return err
			}
			want := ""
			if len(args) == 1 {
				want = strings.ToLower(args[0])
			}
			var views []offerView
			for _, r := range s.Registries {
				for _, e := range r.Packs {
					if want != "" && !strings.Contains(strings.ToLower(e.ID+" "+e.Description), want) {
						continue
					}
					_, on := s.Pack(e.ID)
					views = append(views, offerView{ID: e.ID, Repo: e.Repo, Description: e.Description, Installed: on})
				}
			}
			sort.Slice(views, func(i, j int) bool {
				if views[i].Repo != views[j].Repo {
					return views[i].Repo < views[j].Repo
				}
				return views[i].ID < views[j].ID
			})
			if views == nil {
				views = []offerView{}
			}
			return emitResult(cmd, views, spaced(writeOffers))
		},
	}
}

func packInstallCommand(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "install [ID]",
		Short: "Install a pack an added registry offers, or what this project pins",
		Long: "With an id, install that pack for every project.\n" +
			"With none, fetch the packs " + pack.ProjectDir + "/" + pack.ProjectName + " pins for the directory you are in.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, _ := cmd.Flags().GetString("ref")
			out := cmd.OutOrStdout()
			if len(args) == 0 {
				got, err := registry.InstallProject(cmd.Context(), g.state, ".")
				if len(got) > 0 || err != nil {
					g.packChanged(analytics.DramPackChangedAction_Install, analytics.DramPackChangedPack_Pinned, max(len(got), 1), err)
				}
				if err != nil {
					return err
				}
				if len(got) == 0 {
					return fmt.Errorf("this project pins no packs; name one to install, or write %s/%s", pack.ProjectDir, pack.ProjectName)
				}
				for _, i := range got {
					if _, err := fmt.Fprintf(out, "\nInstalled %s %s for this project\n", i.ID, i.Version); err != nil {
						return err
					}
				}
				return nil
			}
			if trust, _ := cmd.Flags().GetBool("trust"); trust {
				if err := trustOffered(g.state, args[0]); err != nil {
					g.packChanged(analytics.DramPackChangedAction_Install, analytics.DramPackChangedPack_Installed, 1, err)
					return err
				}
			}
			i, err := registry.InstallPack(cmd.Context(), g.state, args[0], ref)
			g.packChanged(analytics.DramPackChangedAction_Install, analytics.DramPackChangedPack_Installed, 1, err)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(out, "\nInstalled %s %s from %s%s\n", i.ID, i.Version, i.Repo, at(i.Ref, i.SHA))
			return err
		},
	}
	c.Flags().String("ref", "", "Branch, tag or commit to take, instead of the registry's")
	c.Flags().Bool("trust", false, "Opt in to this pack's source as part of installing it")
	return c
}

// trustOffered opts in to the pack a registry offers under this id, before
// the install reads it, so --trust needs no second command.
func trustOffered(state, id string) error {
	entry, err := trustEntry(state, id, false)
	if err != nil {
		return err
	}
	return saveTrust(state, entry)
}

func packUninstallCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall ID",
		Short: "Remove an installed pack",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			err := registry.UninstallPack(g.state, args[0])
			g.packChanged(analytics.DramPackChangedAction_Uninstall, analytics.DramPackChangedPack_Installed, 1, err)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "\nRemoved %s\n", args[0])
			return err
		},
	}
}

func packListCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Show the packs a run loads: the ones built in and any installed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := registry.LoadStore(g.state)
			if err != nil {
				return err
			}
			views := make([]installedView, 0, len(s.Installed))
			for _, i := range s.Installed {
				views = append(views, installedView{ID: i.ID, Version: i.Version, Repo: i.Repo, Ref: i.Ref, SHA: i.SHA})
			}
			in, err := builtIn(views)
			if err != nil {
				return err
			}
			views = append(views, in...)
			return emitResult(cmd, views, spaced(writeInstalled))
		},
	}
}

func packUpdateCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "update",
		Short: "Re-read every registry and take each pack again at its ref",
		Long:  "Re-read what each added registry offers, then take each installed pack again at the ref it was installed at. Says what moved.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// What did move is printed even when something else failed, so a
			// share that is not mounted does not hide the rest.
			moved, failed := registry.Update(cmd.Context(), g.state)
			g.track(telemetry.Of(analytics.TrackDramPackChanged, analytics.DramPackChangedProperties{Action: analytics.DramPackChangedAction_Update, Pack: telemetry.Ptr(analytics.DramPackChangedPack_Installed), Count: len(moved), Failed: errorCount(failed)}))
			if moved == nil {
				moved = []registry.Change{}
			}
			if err := emitResult(cmd, moved, spaced(writeChanges)); err != nil {
				return err
			}
			return failed
		},
	}
}

func writeRegistries(w io.Writer, views []registryView) error {
	if len(views) == 0 {
		_, err := fmt.Fprintln(w, "No registries added.")
		return err
	}
	for _, v := range views {
		at := ""
		if v.Ref != "" {
			at = " at " + v.Ref
		}
		offers := text.Plural(v.Packs, "pack")
		if v.Name != "" {
			offers = v.Name + ", " + offers
		}
		if _, err := fmt.Fprintf(w, "%s", row(v.Repo, offers+at)); err != nil {
			return err
		}
	}
	return nil
}

// writeRegistryShow prints a heading per registry with its packs under it, so
// a pack is read with the repository it would be taken from.
func writeRegistryShow(w io.Writer, views []registryShow) error {
	if len(views) == 0 {
		_, err := fmt.Fprintln(w, "No registries added.")
		return err
	}
	paint := painter(w)
	for i, v := range views {
		if i > 0 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "%s\n", paint(ui.Bold, v.heading())); err != nil {
			return err
		}
		if len(v.Offers) == 0 {
			if _, err := fmt.Fprintln(w, "  nothing on offer"); err != nil {
				return err
			}
		}
		for _, o := range v.Offers {
			mark := ""
			if o.Installed {
				mark = "[installed]"
			}
			if _, err := fmt.Fprintf(w, "  %s", row(paint(ui.Brand, text.Printable(o.ID)), clip(o.Description), mark)); err != nil {
				return err
			}
		}
	}
	return nil
}

// heading is the registry's line: the repository, then its name, how many
// packs it offers and the ref it is read at.
func (v registryShow) heading() string {
	offers := text.Plural(v.Packs, "pack")
	if v.Name != "" {
		offers = v.Name + ", " + offers
	}
	if v.Ref != "" {
		offers += " at " + v.Ref
	}
	return text.Printable(v.Repo + "  " + offers)
}

func writeOffers(w io.Writer, views []offerView) error {
	if len(views) == 0 {
		_, err := fmt.Fprintln(w, "Nothing on offer. Add a registry first.")
		return err
	}
	// Grouped under the registry, so a pack is read with the repository it
	// would be taken from rather than beside an unrelated one.
	paint := painter(w)
	repo := ""
	for _, v := range views {
		if v.Repo != repo {
			repo = v.Repo
			if _, err := fmt.Fprintf(w, "%s\n", paint(ui.Bold, text.Printable(repo))); err != nil {
				return err
			}
		}
		mark := ""
		if v.Installed {
			mark = "[installed]"
		}
		if _, err := fmt.Fprintf(w, "  %s", row(paint(ui.Brand, text.Printable(v.ID)), clip(v.Description), mark)); err != nil {
			return err
		}
	}
	return nil
}

func writeInstalled(w io.Writer, views []installedView) error {
	if len(views) == 0 {
		_, err := fmt.Fprintln(w, "No packs loaded.")
		return err
	}
	paint := painter(w)
	for _, v := range views {
		from := v.Repo + at(v.Ref, v.SHA)
		if from == "" {
			from = "built in"
		}
		if _, err := fmt.Fprintf(w, "%s", row(paint(ui.BoldBrand, text.Printable(v.ID)), text.Printable(v.Version), text.Printable(from))); err != nil {
			return err
		}
	}
	return nil
}

// at says which commit a pack came from. A share has none, so it says
// nothing rather than inventing a branch.
func at(ref, sha string) string {
	switch {
	case sha == "":
		return ""
	case ref == "":
		return fmt.Sprintf(" at %s", short(sha))
	default:
		return fmt.Sprintf(" at %s (%s)", ref, short(sha))
	}
}

func writeChanges(w io.Writer, moved []registry.Change) error {
	if len(moved) == 0 {
		_, err := fmt.Fprintln(w, "Everything is already up to date.")
		return err
	}
	for _, c := range moved {
		if _, err := fmt.Fprintf(w, "%s", row(c.ID, short(c.From)+" -> "+short(c.To))); err != nil {
			return err
		}
	}
	return nil
}

// short is a commit as people quote it.
func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// builtIn is the packs in the binary, less any an installed pack of the same
// id shadows, so a run's whole set is listed rather than only what was added.
func builtIn(installed []installedView) ([]installedView, error) {
	set, err := pack.LoadAll(packs.FS(), packs.Roots, nil, pack.Policy{})
	if err != nil {
		return nil, err
	}
	on := map[string]bool{}
	for _, v := range installed {
		on[v.ID] = true
	}
	var views []installedView
	for _, p := range set.Packs() {
		if !on[p.Manifest.ID] {
			views = append(views, installedView{ID: p.Manifest.ID, Version: p.Manifest.Version})
		}
	}
	return views, nil
}

// packChanged records tried packs or registries as changed, or as failed when
// err is set.
func (g *globals) packChanged(action analytics.DramPackChangedAction, kind analytics.DramPackChangedPack, tried int, err error) {
	e := analytics.DramPackChangedProperties{Action: action, Pack: telemetry.Opt(kind), Count: tried}
	if err != nil {
		e.Count, e.Failed = 0, tried
	}
	g.track(telemetry.Of(analytics.TrackDramPackChanged, e))
}

func errorCount(err error) int {
	if err == nil {
		return 0
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return len(joined.Unwrap())
	}
	return 1
}
