package telemetry

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/infracost/dram/internal/testutil"
)

func compareGolden(t *testing.T, name string, value any) {
	t.Helper()
	got, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	testutil.Golden(t, filepath.Join("testdata", name), string(got)+"\n")
}
func fixtureEvents() []Event {
	found, missing := true, false
	return []Event{
		SetupCompleted{ClaudeFound: true, CodexFound: false, CopilotFound: true, ScheduleOn: true},
		RunCompleted{Trigger: TriggerScheduled, DurationSeconds: 95, Packs: []PackUsed{"infracost/recommend@0.1.0"}, SessionCount: SessionsUnder50, StopReason: StopBudgetLimit, ErrorClass: ErrorBudget,
			RecsNew: 3, RecsOpen: 7, CallsSkippedBudget: 1, CallsFailed: 1, AgentTokens: 4_200_000, WindowDays: 7,
			Agents: ByAgent{
				AgentClaude:  {ModelCalls: 2, InputTokens: 180_000, OutputTokens: 9_000, CachedTokens: 60_000, CacheWriteTokens: 4_000, ChargedUSD: 0.91, AgentTokens: 3_900_000},
				AgentCodex:   {AgentTokens: 300_000},
				AgentCopilot: {},
			}},
		ReportViewed{Format: FormatTerminal},
		LoggedIn{Method: LoginDevice},
		EvidenceViewed{Resolved: true},
		RecommendationActioned{Action: RecFix, View: ViewBrowser, FromStatus: RecOpen, PackRef: PackRef{Pack: PackBuiltin, PackID: "infracost/recommend", PackVersion: "0.1.0", PatternID: "infracost/recommend"}, WithNote: true, SinceFirstSetup: SinceUnder1d, FirstImprovement: true, Kind: KindScript, Age: AgeUnder3d, Via: ViaHint, Signal: SignalShell},
		RecommendationCreated{PackRef: PackRef{Pack: PackBuiltin, PackID: "infracost/recommend", PackVersion: "0.1.0", PatternID: "infracost/recommend"}, Kind: KindSkill, SinceFirstSetup: SinceUnder7d, AfterConfirmedFix: true},
		RecommendationChecked{Outcome: CheckConfirmed, PackRef: PackRef{Pack: PackInstalled, PackID: "acme/cost", PackVersion: "1.2.0", PatternID: "acme/cost"}, Kind: KindOther, Signal: SignalShell, DaysSinceFix: AgeUnder7d, SinceFirstSetup: SinceUnder14d, FirstConfirmed: true, RecID: "3f9a1c0be47d2a65"},
		RecommendationMeasured{RecID: "3f9a1c0be47d2a65", Status: RecFixed, Confirmed: true, PackRef: PackRef{Pack: PackBuiltin, PackID: "infracost/recommend", PackVersion: "0.1.0", PatternID: "infracost/recommend"}, Kind: KindSkill, Signal: SignalShell,
			DaysInStatus: 12, OccurrencesSince: 1, SessionsSince: 9, OccurrencesBefore: 8, SessionsBefore: 11, FallsByPercent: 50, AfterSessions: 3, SinceFirstSetup: SinceUnder30d},
		RecommendationsViewed{View: ViewPlugin, OpenedBy: OpenedByHint, OpenCount: 3, Stale: false, SinceFirstSetup: SinceUnder4h},
		HintSeen{Outcome: HintShown, PackRef: PackRef{Pack: PackBuiltin, PackID: "infracost/recommend", PackVersion: "0.1.0", PatternID: "infracost/recommend"}, By: MatchByKeywords},
		SetupFailed{Reason: SetupNoHistory, Step: StepDetect, ClaudeFound: &found, CodexFound: &missing, CopilotFound: &missing},
		ScheduleChanged{On: true, Via: ViaCommand},
		PackChanged{Action: PackInstall, Pack: PackInstalled, Count: 1},
		TurnedOff{},
	}
}

func TestSentPayloadsGolden(t *testing.T) {
	c := &collector{}
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, installIDFile), []byte("00000000000000000000000000000000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := on(state, c.server(t))
	o.Install = func() InstallState {
		return InstallState{SinceFirstSetup: SinceUnder3d, ScheduleOn: true, PacksAdded: 2, PluginInstalled: true, InstallMethod: InstallLocalBin, InstallSource: "docs"}
	}
	Send(context.Background(), o, fixtureEvents())
	if len(c.bodies) != len(fixtureEvents()) {
		t.Fatalf("sent %d of %d events", len(c.bodies), len(fixtureEvents()))
	}
	for _, b := range c.bodies {
		env := b["env"].(map[string]any)
		env["eventId"], env["os"], env["arch"] = "EVENT_ID", "OS", "ARCH"
	}
	slices.SortFunc(c.bodies, func(a, b map[string]any) int { return cmp.Compare(a["event"].(string), b["event"].(string)) })
	compareGolden(t, "payloads.golden.json", c.bodies)
}
