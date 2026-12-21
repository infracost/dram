package cmds

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/testutil"
	"github.com/stretchr/testify/assert"
)

func TestDoctorCategoriesReportHistoryAgentsAndSchedule(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	w := &pipeline.StateDir{Path: filepath.Join(home, "state")}
	in := doctorInput{
		personal: -1,
		stateDir: w,
		agents: []agent.Presence{
			{Agent: "claude", Installed: true, Compatible: true, Binary: "/bin/claude", Version: "2.1.4"},
			{Agent: "codex", Installed: true, Missing: "--output-schema"},
		},
		locations: []sessions.LocationActivity{
			{Source: "claude", Root: filepath.Join(home, ".claude"), Status: "accessible", Files: 9, Recent: 3, Latest: time.Now().Add(-48 * time.Hour)},
			{Source: "claude", Root: filepath.Join(home, "x"), Status: "accessible", Files: 2, Recent: 2, Latest: time.Now(), EnvOnly: true},
			{Source: "codex", Root: filepath.Join(home, ".codex"), Status: "accessible", Files: 4, Recent: 1, Latest: time.Now()},
		},
	}
	result := doctorReport{Categories: doctorCategories(context.Background(), in)}
	names := []string{}
	for _, c := range result.Categories {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "Your AI coding agents,Git,Background run,Last report,Prices,Infracost Cloud,Telemetry" {
		t.Fatal(names)
	}
	var b bytes.Buffer
	renderDoctor(&b, result)
	out := b.String()
	for _, want := range []string{"Claude Code 2.1.4: 5 sessions in the last 30 days, last used just now", "only set via CLAUDE_CONFIG_DIR", "Codex: too old (missing --output-schema)", "Not set up", "None yet", "Not logged in", "None cached yet", "2 problems and 3 warnings found."} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if _, err := os.Stat(w.Path); err == nil {
		t.Fatal("doctor wrote state")
	}
}

func TestFailedDoctorIsAlreadyReported(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", t.TempDir())
	if _, err := execute(t, filepath.Join(dir, "state"), "doctor"); !errors.Is(err, ErrReported) {
		t.Fatal(err)
	}
}

func TestScheduleResult(t *testing.T) {
	for _, tc := range []struct {
		s    collected.ScheduleStatus
		want doctorStatus
	}{
		{collected.ScheduleStatus{}, statusWarning},
		{collected.ScheduleStatus{Installed: true}, statusFail},
		{collected.ScheduleStatus{Installed: true, SchedulerLoaded: true}, statusPass},
	} {
		if r := scheduleResult(&tc.s); r.Status != tc.want {
			t.Fatalf("%+v: %+v", tc.s, r)
		}
	}
}

func TestScheduleResultWarnsOfAFailedRunAndPausedAgents(t *testing.T) {
	on := collected.ScheduleStatus{Installed: true, SchedulerLoaded: true}
	failed := on
	failed.LastRun = &collected.ScheduledRun{Status: collected.ScheduledRunFailed, Error: "no history found\nmore detail"}
	if r := scheduleResult(&failed); r.Status != statusWarning || r.Hint != "no history found" {
		t.Fatalf("a failed last run warns with its error: %+v", r)
	}
	done := on
	done.LastRun = &collected.ScheduledRun{Status: collected.ScheduledRunComplete}
	if r := scheduleResult(&done); r.Status != statusPass {
		t.Fatalf("%+v", r)
	}
	paused := on
	paused.AgentPauses = []collected.AgentPause{{Agent: "codex", ResetsAt: time.Date(2026, 10, 20, 9, 24, 0, 0, time.UTC)}}
	if r := scheduleResult(&paused); r.Status != statusWarning || !strings.Contains(r.Hint, "Codex paused until") {
		t.Fatalf("a paused agent warns: %+v", r)
	}
}

func TestDoctorSaysHowManySessionsArePersonalOnlyWhenRulesAreSet(t *testing.T) {
	render := func(personal int) string {
		in := doctorInput{stateDir: &pipeline.StateDir{Path: t.TempDir()}, personal: personal, agents: []agent.Presence{{Agent: "claude", Installed: true, Compatible: true, Version: "2.1.4"}}}
		var b bytes.Buffer
		renderDoctor(&b, doctorReport{Categories: doctorCategories(context.Background(), in)})
		return b.String()
	}
	if out := render(-1); strings.Contains(out, "Personal work") {
		t.Fatal(out)
	}
	if out := render(23); !strings.Contains(out, "Personal work: 23 sessions in the last 30 days left out of the review, still counted in cost") {
		t.Fatal(out)
	}
}

func TestRenderDoctor(t *testing.T) {
	tests := []struct {
		name    string
		results []doctorResult
		want    []string
	}{
		{"all pass says everything looks good", []doctorResult{{Status: statusPass, Label: "Check one"}, {Status: statusPass, Label: "Check two"}}, []string{"Check one", "Check two", "Everything looks good."}},
		{"a failure shows its hint and counts one problem", []doctorResult{{Status: statusFail, Label: "No creds", Hint: "fix it"}}, []string{"No creds", "fix it", "1 problem found."}},
		{"warnings alone are counted", []doctorResult{{Status: statusWarning, Label: "Old"}, {Status: statusWarning, Label: "Older"}}, []string{"2 warnings found."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderDoctor(&buf, doctorReport{Categories: []doctorCategory{{Name: "A", Results: tt.results}}})
			for _, w := range tt.want {
				assert.Contains(t, buf.String(), w)
			}
		})
	}
}

func TestLastReportNamesThePacksBehindIt(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	iac := store.Pack{ID: "infracost/iac", Version: "1.4.0", Kind: "builtin"}
	tagging := store.Pack{ID: "acme/aws-tagging", Version: "1.2.0", Kind: "installed"}
	pinnedPack := store.Pack{ID: "acme/pinned", Version: "0.2.0", Kind: "pinned"}
	cases := []struct {
		name string
		run  *store.Run
		want string
	}{
		{
			"only packs with a finding",
			&store.Run{Sessions: 42, Window: store.Window{Start: at, End: at.AddDate(0, 0, 7)},
				Packs: []store.Pack{iac, tagging}, Recommendations: []store.Recommendation{{Status: store.Opportunity, PackID: "infracost/iac"}}},
			"42 sessions, 20 Nov to 27 Nov, 1 recommendation, infracost/iac 1.4.0 built in",
		},
		{
			"a count, not a list, when none matched",
			&store.Run{Sessions: 3, Packs: []store.Pack{iac, tagging}},
			"3 sessions, 0 recommendations, 2 packs ran, none matched",
		},
		{
			"a finding from a pack not loaded is not counted as a match",
			&store.Run{Sessions: 7, Packs: []store.Pack{iac, tagging}, Recommendations: []store.Recommendation{{Status: store.Opportunity, PackID: "gone/pack"}}},
			"7 sessions, 1 recommendation from packs that did not load, 2 packs ran",
		},
		{
			"a third matched pack is counted, not named, so the line stays short",
			&store.Run{Sessions: 9, Packs: []store.Pack{iac, tagging, pinnedPack},
				Recommendations: []store.Recommendation{{Status: store.Opportunity, PackID: "infracost/iac"}, {Status: store.Opportunity, PackID: "acme/aws-tagging"}, {Status: store.Opportunity, PackID: "acme/pinned"}}},
			"9 sessions, 3 recommendations, infracost/iac 1.4.0 built in, acme/aws-tagging 1.2.0 installed, and 1 …",
		},
		{
			"a finding from a pack not loaded is counted apart when another pack matched",
			&store.Run{Sessions: 7, Packs: []store.Pack{iac, tagging},
				Recommendations: []store.Recommendation{{Status: store.Opportunity, PackID: "infracost/iac"}, {Status: store.Opportunity, PackID: "gone/pack"}, {Status: store.Opportunity, PackID: "gone/pack"}}},
			"7 sessions, 1 recommendation, infracost/iac 1.4.0 built in, 2 recommendations from packs that did not…",
		},
		{
			"a met record is not counted, as recs does not list it",
			&store.Run{Sessions: 2, Packs: []store.Pack{iac},
				Recommendations: []store.Recommendation{{Status: store.Opportunity, PackID: "infracost/iac"}, {Status: store.Met, PackID: "infracost/iac"}}},
			"2 sessions, 1 recommendation, infracost/iac 1.4.0 built in",
		},
		{
			"packs with only met records name no pack",
			&store.Run{Sessions: 2, Packs: []store.Pack{iac, tagging}, Recommendations: []store.Recommendation{{Status: store.Met, PackID: "infracost/iac"}}},
			"2 sessions, 0 recommendations, 2 packs ran",
		},
		{
			"a pack with only met records is not named",
			&store.Run{Sessions: 2, Packs: []store.Pack{iac, tagging},
				Recommendations: []store.Recommendation{{Status: store.Opportunity, PackID: "infracost/iac"}, {Status: store.Met, PackID: "acme/aws-tagging"}}},
			"2 sessions, 1 recommendation, infracost/iac 1.4.0 built in",
		},
		{
			"no label on a run saved before kinds",
			&store.Run{Sessions: 1, Packs: []store.Pack{{ID: "infracost/iac", Version: "1.3.0"}}, Recommendations: []store.Recommendation{{Status: store.Opportunity, PackID: "infracost/iac"}}},
			"1 session, 1 recommendation, infracost/iac 1.3.0",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, ansi.Strip(latestResult(c.run).Detail))
		})
	}
}

func TestLastReportStaysOnOneLineWhateverThePacksCarry(t *testing.T) {
	long := store.Pack{ID: "acme/aws-tagging", Version: "1.2.0", Kind: "local", Trust: "unverified",
		Repo: "/Users/someone/work/a-rather-deeply-nested/private-packs-checkout/registry"}
	run := &store.Run{Sessions: 7, Packs: []store.Pack{long, {ID: "acme/other", Version: "2.0.0", Kind: "local", Trust: "unverified", Repo: long.Repo}},
		Recommendations: []store.Recommendation{{Status: store.Opportunity, PackID: "acme/aws-tagging"}, {Status: store.Opportunity, PackID: "acme/other"}}}
	got := ansi.Strip(latestResult(run).Detail)
	assert.LessOrEqual(t, ansi.StringWidth(got), detailWidth)
	assert.True(t, strings.HasSuffix(got, "…"), got)
}

func TestPricesResult(t *testing.T) {
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	unknown := &catalog.Catalog{TakenAt: now.Add(-time.Hour), Models: []catalog.Model{{ID: "openai:gpt-9", TiersUnknown: true}}}
	for _, tc := range []struct {
		name       string
		c          *catalog.Catalog
		networkOff bool
		golden     string
	}{
		{"fresh prices pass", &catalog.Catalog{TakenAt: now.Add(-48 * time.Hour)}, false, "doctor-prices-pass.txt"},
		{"stale prices warn", &catalog.Catalog{TakenAt: now.Add(-96 * time.Hour)}, false, "doctor-prices-stale.txt"},
		{"no prices warn, not fail", nil, false, "doctor-prices-none.txt"},
		{"prices with no date warn", &catalog.Catalog{}, false, "doctor-prices-undated.txt"},
		{"unknown tiers warn", unknown, false, "doctor-prices-tiers.txt"},
		{"with fetching off, the hint says so", &catalog.Catalog{TakenAt: now.Add(-96 * time.Hour)}, true, "doctor-prices-off.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			report := doctorReport{Categories: []doctorCategory{{Name: "Prices", Results: []doctorResult{pricesResult(tc.c, now, tc.networkOff)}}}}
			renderDoctor(&b, report)
			testutil.Golden(t, filepath.Join("testdata", tc.golden), ansi.Strip(b.String()))
			// No state of the Prices line makes doctor exit non-zero.
			if err := report.exitErr(); err != nil {
				t.Fatalf("exit: %v", err)
			}
		})
	}
}
