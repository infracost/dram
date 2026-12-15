package cmds

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/tasks"
	"github.com/infracost/dram/internal/text"
	"github.com/infracost/dram/internal/ui"
)

type orgCount struct {
	org      string
	sessions int
}

// recentOrgs groups the recent sessions in the chosen locations by the org
// of the repository they ran in, largest first, and counts those outside one.
func recentOrgs(ctx context.Context, locations []sessions.LocationActivity) ([]orgCount, int) {
	var resolver tasks.OrgResolver
	folders := sessions.RecentFolders(locations)
	resolver.Resolve(ctx, slices.Collect(maps.Keys(folders)))
	byOrg, noRepo := map[string]int{}, 0
	for cwd, n := range folders {
		if org := resolver.Org(ctx, cwd); org != "" {
			byOrg[org] += n
		} else {
			noRepo += n
		}
	}
	out := make([]orgCount, 0, len(byOrg))
	for org, n := range byOrg {
		out = append(out, orgCount{org, n})
	}
	slices.SortFunc(out, func(a, b orgCount) int {
		return cmp.Or(cmp.Compare(b.sessions, a.sessions), cmp.Compare(a.org, b.org))
	})
	return out, noRepo
}

// workTicked is which orgs the work picker starts with: every org found on a
// first run, and the saved work orgs after that.
func workTicked(found []orgCount, saved []string) []string {
	out := []string{}
	for _, o := range found {
		if len(saved) == 0 || (tasks.WorkRules{Orgs: saved}).WorkOrg(o.org) {
			out = append(out, o.org)
		}
	}
	return out
}

// workOrgs is the work.orgs setting to save: nil when every org found is
// work and none was saved before, otherwise the ticked orgs plus saved ones
// that had no recent sessions.
func workOrgs(found []orgCount, ticked, saved []string) []string {
	if len(saved) == 0 && len(ticked) == len(found) {
		return nil
	}
	out := slices.Clone(ticked)
	for _, s := range saved {
		seen := false
		for _, o := range found {
			seen = seen || (tasks.WorkRules{Orgs: []string{s}}).WorkOrg(o.org)
		}
		if !seen && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// requireWorkOrg keeps the work picker from saving no orgs, which work.orgs
// would read as every org being work.
func requireWorkOrg(ticked []string) error {
	if len(ticked) == 0 {
		return errors.New("tick at least one org; only work sessions are reviewed")
	}
	return nil
}

// chooseWork asks which orgs count as work and how to treat sessions outside
// a repository. Personal sessions are still counted in cost but never
// reviewed. It asks nothing when there is nothing to tell apart, and
// aborting either question keeps the saved rules.
func chooseWork(ctx context.Context, s *config.Settings, locations []sessions.LocationActivity) (tasks.WorkRules, error) {
	saved := tasks.WorkRules(s.RunConfig().Work)
	choice := saved
	if !ui.IsInteractive() {
		return choice, nil
	}
	found, noRepo := recentOrgs(ctx, locations)
	if ctx.Err() != nil {
		return choice, errSetupCancelled
	}
	if len(found) > 0 || noRepo > 0 {
		ui.Section("Scope")
	}
	if len(found) >= 2 {
		ticked := workTicked(found, saved.Orgs)
		options := []huh.Option[string]{}
		for _, o := range found {
			options = append(options, huh.NewOption(tasks.OrgLabel(o.org)+" ("+text.Plural(o.sessions, "session")+")", o.org))
		}
		err := ui.Prompt(huh.NewMultiSelect[string]().
			Title("Which of these count as work?").
			Description("Personal sessions are still counted in cost but never reviewed. Space to toggle, Enter to confirm").
			Options(options...).
			Validate(requireWorkOrg).
			Value(&ticked))
		if errors.Is(err, huh.ErrUserAborted) {
			return saved, nil
		}
		if err != nil {
			return choice, err
		}
		choice.Orgs = workOrgs(found, ticked, saved.Orgs)
	}
	if noRepo > 0 && (len(found) >= 2 || choice.NoRepoPersonal) {
		answer := "work"
		if choice.NoRepoPersonal {
			answer = "personal"
		}
		err := ui.Prompt(huh.NewSelect[string]().
			Title(fmt.Sprintf("%s ran outside a git repository. Count them as", text.Plural(noRepo, "session"))).
			Options(huh.NewOption("Work", "work"), huh.NewOption("Personal", "personal")).
			Value(&answer))
		if errors.Is(err, huh.ErrUserAborted) {
			return saved, nil
		}
		if err != nil {
			return choice, err
		}
		choice.NoRepoPersonal = answer == "personal"
	}
	for _, o := range found {
		scopeLine(orgName(o.org), choice.Personal("", o.org))
	}
	if noRepo > 0 {
		scopeLine(tasks.NoRepo, choice.NoRepoPersonal)
	}
	return choice, nil
}

// saveWork stores the orgs and no-repo choice, leaving work.orgs empty when
// every org is work.
func saveWork(s *config.Settings, choice tasks.WorkRules) error {
	s.Work.Orgs = append([]string{}, choice.Orgs...)
	s.Work.NoRepo = "work"
	if choice.NoRepoPersonal {
		s.Work.NoRepo = "personal"
	}
	return nil
}

// scopeLine is one org in setup's scope: ticked when it is reviewed, crossed
// when it is left out.
func scopeLine(name string, personal bool) {
	if personal {
		_, _ = fmt.Printf("  %s  %s %s\n", ui.MarkDismissed(), name, ui.Muted("(still counted in overall cost)"))
		return
	}
	ui.Success(name)
}

// orgName names an org with what its host calls it, such as "infracost
// GitHub org".
func orgName(org string) string {
	host, name, ok := strings.Cut(org, "/")
	if !ok {
		return tasks.OrgLabel(org)
	}
	switch host {
	case "github.com":
		return name + " GitHub org"
	case "gitlab.com":
		return name + " GitLab group"
	case "bitbucket.org":
		return name + " Bitbucket workspace"
	}
	return org
}
