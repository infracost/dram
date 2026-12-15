package cmds

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
)

func TestPlanSetup(t *testing.T) {
	claude := agent.Presence{Agent: "claude", Installed: true, Compatible: true, Binary: "/bin/sh"}
	codex := agent.Presence{Agent: "codex", Installed: true, Compatible: true}
	missing := agent.Presence{Agent: "copilot"}

	t.Run("one active location is selected without asking", func(t *testing.T) {
		plan := planSetup([]agent.Presence{claude}, []sessions.LocationActivity{
			{Source: "claude", Root: "/a", Files: 3, Recent: 2},
			{Source: "claude", Root: "/old", Files: 1},
		}, nil, nil)
		a := plan.Agents[0]
		if a.Ask || !a.Selected["/a"] || a.Selected["/old"] {
			t.Fatalf("got ask=%v selected=%v", a.Ask, a.Selected)
		}
	})

	t.Run("several active locations ask", func(t *testing.T) {
		plan := planSetup([]agent.Presence{claude}, []sessions.LocationActivity{
			{Source: "claude", Root: "/a", Recent: 1},
			{Source: "claude", Root: "/b", Recent: 5},
		}, nil, nil)
		a := plan.Agents[0]
		if !a.Ask {
			t.Fatal("expected a question")
		}
		if got := a.SelectedLocations(); got[0].Root != "/b" {
			t.Fatalf("most recent first, got %v", got)
		}
	})

	t.Run("env-only active location asks", func(t *testing.T) {
		plan := planSetup([]agent.Presence{claude}, []sessions.LocationActivity{
			{Source: "claude", Root: "/env", Recent: 1, EnvOnly: true},
		}, nil, nil)
		if !plan.Agents[0].Ask {
			t.Fatal("expected a question for an env-only root")
		}
	})

	t.Run("saved selection decides what starts ticked", func(t *testing.T) {
		locations := []sessions.LocationActivity{
			{Source: "claude", Root: "/a", Recent: 1},
			{Source: "claude", Root: "/b", Recent: 1},
		}
		offered := map[string]bool{"/a": true, "/b": true}
		plan := planSetup([]agent.Presence{claude}, locations, map[string][]string{"claude": {"/b"}}, offered)
		a := plan.Agents[0]
		if !a.Ask || a.Selected["/a"] || !a.Selected["/b"] {
			t.Fatalf("a re-run asks, starting from the saved choice: ask=%v selected=%v", a.Ask, a.Selected)
		}
		plan = planSetup([]agent.Presence{claude}, append(locations, sessions.LocationActivity{Source: "claude", Root: "/new", Recent: 4}), map[string][]string{"claude": {"/b"}}, offered)
		if a := plan.Agents[0]; !a.Ask || !a.Selected["/new"] || a.Selected["/a"] {
			t.Fatalf("a new active location starts ticked: ask=%v selected=%v", a.Ask, a.Selected)
		}
		plan = planSetup([]agent.Presence{claude}, locations, map[string][]string{"claude": {"/gone"}}, nil)
		if !plan.Agents[0].Ask {
			t.Fatal("a stale saved selection should ask again")
		}
	})

	t.Run("unusable agents select nothing", func(t *testing.T) {
		plan := planSetup([]agent.Presence{missing}, []sessions.LocationActivity{
			{Source: "copilot", Root: "/c", Recent: 4},
		}, nil, nil)
		if len(plan.Selected()) != 0 || plan.Agents[0].Ask {
			t.Fatalf("got %+v", plan.Agents[0])
		}
	})

	t.Run("installed but unusable agents with history are blocked", func(t *testing.T) {
		broken := agent.Presence{Agent: "codex", Installed: true, Error: "capability check failed"}
		plan := planSetup([]agent.Presence{broken, missing}, []sessions.LocationActivity{
			{Source: "codex", Root: "/x", Recent: 3},
			{Source: "copilot", Root: "/c", Recent: 4},
		}, nil, nil)
		blocked := plan.Blocked()
		if len(blocked) != 1 || blocked[0].Presence.Agent != "codex" {
			t.Fatalf("blocked = %+v", blocked)
		}
	})

	t.Run("save names selected roots, sources and binaries", func(t *testing.T) {
		plan := planSetup([]agent.Presence{claude, codex}, []sessions.LocationActivity{
			{Source: "claude", Root: "/a", Recent: 1},
			{Source: "codex", Root: "/x", Files: 2},
		}, nil, nil)
		s, err := config.LoadSettings(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Set("agents.codex.locations", "/old"); err != nil {
			t.Fatal(err)
		}
		if err := plan.Save(s); err != nil {
			t.Fatal(err)
		}
		cfg := s.RunConfig()
		if !reflect.DeepEqual(cfg.Locations, map[string][]string{"claude": {"/a"}}) || !reflect.DeepEqual(cfg.Sources, []string{"claude"}) || !reflect.DeepEqual(s.Offered, []string{"/a", "/x"}) {
			t.Fatalf("saved %+v, offered %v", cfg, s.Offered)
		}
		if got := s.Agents.Claude.Binary; !strings.HasSuffix(got, "sh") {
			t.Fatalf("binary = %q", got)
		}
	})
}

func TestSetupOutcomeNextSteps(t *testing.T) {
	got := setupOutcome{Scheduled: true, Reviewed: true, Problems: true}.nextSteps()
	if len(got) != 3 || got[0] != (nextStep{config.CommandName + " recs", "for what it found"}) {
		t.Fatalf("got %v", got)
	}
	got = setupOutcome{}.nextSteps()
	if len(got) != 1 || got[0] != (nextStep{config.CommandName + " run", "to build your first report"}) {
		t.Fatalf("got %v", got)
	}
}

// Several histories, plus a local one, must
// all be offered with a question rather than silently picked.
func TestPlanAsksAcrossLocalAndOtherUserHistories(t *testing.T) {
	claude := agent.Presence{Agent: "claude", Installed: true, Compatible: true}
	locations := mergeLocations(
		[]sessions.LocationActivity{{Source: "claude", Root: "/me/.claude", Recent: 3}},
		[]sessions.LocationActivity{
			{Source: "claude", Root: "/agent/.claude", Recent: 105},
			{Source: "claude", Root: "/agent/.claude-infracost", Recent: 184},
		})
	a := planSetup([]agent.Presence{claude}, locations, nil, nil).Agents[0]
	if !a.Ask || len(a.Locations) != 3 || len(a.SelectedLocations()) != 3 {
		t.Fatalf("ask=%v locations=%d selected=%d", a.Ask, len(a.Locations), len(a.SelectedLocations()))
	}
	if a.Locations[0].Root != "/agent/.claude-infracost" {
		t.Fatalf("most active first, got %s", a.Locations[0].Root)
	}
}

func TestPlanDoesNotAskWithOneActiveLocation(t *testing.T) {
	claude := agent.Presence{Agent: "claude", Installed: true, Compatible: true}
	locations := []sessions.LocationActivity{{Source: "claude", Root: "/a", Recent: 2}, {Source: "claude", Root: "/old", Files: 1}}
	a := planSetup([]agent.Presence{claude}, locations, map[string][]string{"claude": {"/a"}}, map[string]bool{"/a": true}).Agents[0]
	if a.Ask || !a.Selected["/a"] {
		t.Fatalf("ask=%v selected=%v", a.Ask, a.Selected)
	}
}

func TestPartialFirstRunDoesNotPromiseAFinishedReview(t *testing.T) {
	got := setupOutcome{Scheduled: true, Reviewed: true, Partial: true}.nextSteps()
	if !strings.Contains(got[0].text, "background runs finish") || slices.ContainsFunc(got, func(s nextStep) bool { return strings.HasSuffix(s.command, "report --open") }) {
		t.Fatal(got)
	}
	got = setupOutcome{Reviewed: true, Partial: true}.nextSteps()
	if got[0].command != config.CommandName+" run" {
		t.Fatal(got)
	}
}
