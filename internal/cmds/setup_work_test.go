package cmds

import (
	"context"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/tasks"
)

func TestWorkPickerStartsWithEveryOrgThenTheSavedOnes(t *testing.T) {
	found := []orgCount{{"github.com/infracost", 412}, {"github.com/alistair", 23}}
	if got := workTicked(found, nil); strings.Join(got, ",") != "github.com/infracost,github.com/alistair" {
		t.Fatal(got)
	}
	if got := workTicked(found, []string{"infracost"}); strings.Join(got, ",") != "github.com/infracost" {
		t.Fatal(got)
	}
}

func TestWorkOrgsStayUnsetWhenEverythingIsWork(t *testing.T) {
	found := []orgCount{{"github.com/infracost", 412}, {"github.com/alistair", 23}}
	if got := workOrgs(found, []string{"github.com/infracost", "github.com/alistair"}, nil); got != nil {
		t.Fatal(got)
	}
	if got := workOrgs(found, []string{"github.com/infracost"}, nil); strings.Join(got, ",") != "github.com/infracost" {
		t.Fatal(got)
	}
	if got := workOrgs(found, []string{"github.com/infracost"}, []string{"github.com/infracost", "gitlab.example.com/acme"}); strings.Join(got, ",") != "github.com/infracost,gitlab.example.com/acme" {
		t.Fatal("a saved work org with no recent sessions was dropped:", got)
	}
}

func TestWorkPickerRefusesNoOrgs(t *testing.T) {
	if requireWorkOrg(nil) == nil || requireWorkOrg([]string{}) == nil {
		t.Fatal("unticking every org would save work.orgs empty, which makes every org work")
	}
	if err := requireWorkOrg([]string{"github.com/infracost"}); err != nil {
		t.Fatal(err)
	}
}

func TestSetupWithoutATerminalKeepsTheSavedWorkRules(t *testing.T) {
	s, err := config.LoadSettings(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	choice, err := chooseWork(context.Background(), s, nil)
	if err != nil || len(choice.Orgs) != 0 || choice.NoRepoPersonal {
		t.Fatal(choice, err)
	}
	if err := saveWork(s, choice); err != nil {
		t.Fatal(err)
	}
	if s.IsSet("work.orgs") || s.Work.NoRepo != "work" || tasks.WorkRules(s.RunConfig().Work).Active() {
		t.Fatal("default setup made some work personal")
	}
	if err := saveWork(s, tasks.WorkRules{Orgs: []string{"github.com/infracost"}, NoRepoPersonal: true}); err != nil {
		t.Fatal(err)
	}
	if r := tasks.WorkRules(s.RunConfig().Work); len(r.Orgs) != 1 || !r.NoRepoPersonal {
		t.Fatalf("%+v", r)
	}
}

func TestOrgNameSaysWhatTheHostCallsIt(t *testing.T) {
	for org, want := range map[string]string{"github.com/infracost": "infracost GitHub org", "gitlab.com/acme": "acme GitLab group", "bitbucket.org/team": "team Bitbucket workspace", "git.example.com/ops": "git.example.com/ops", "": "no repo"} {
		if got := orgName(org); got != want {
			t.Errorf("%q: got %q, want %q", org, got, want)
		}
	}
}
