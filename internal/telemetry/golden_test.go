package telemetry

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	a "github.com/infracost/analytics-go"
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
	agents := ByAgent{
		AgentClaude:  {ModelCalls: 2, InputTokens: 180_000, OutputTokens: 9_000, CachedTokens: 60_000, CacheWriteTokens: 4_000, ChargedUSD: 0.91, AgentTokens: 3_900_000},
		AgentCodex:   {AgentTokens: 300_000},
		AgentCopilot: {},
	}
	run := a.DramRunCompletedProperties{Trigger: a.DramRunCompletedTrigger_Scheduled, DurationSeconds: 95, Packs: &[]string{"infracost/recommend@0.1.0"},
		SessionCount: a.DramRunCompletedSessionCount_Under50, StopReason: a.DramRunCompletedStopReason_BudgetLimit, ErrorClass: Ptr(a.DramRunCompletedErrorClass_Budget),
		RecsNew: Ptr(3), RecsNewDropped: Ptr(0), RecsOpen: Ptr(7), CallsSkippedBudget: Ptr(1), CallsSkippedLimit: Ptr(0), CallsFailed: Ptr(1), AgentTokens: Ptr(4_200_000), WindowDays: Ptr(7),
		ModelCalls: Ptr(0), EstimatedCalls: Ptr(0), InputTokens: Ptr(0), OutputTokens: Ptr(0), CachedTokens: Ptr(0), CacheWriteTokens: Ptr(0), ChargedUsd: Ptr(0.0)}
	agents.Fill(&run)
	return []Event{
		Of(a.TrackDramSetupCompleted, a.DramSetupCompletedProperties{ClaudeFound: true, CodexFound: false, CopilotFound: true, ScheduleOn: true}),
		Of(a.TrackDramRunCompleted, run),
		Of(a.TrackDramReportViewed, a.DramReportViewedProperties{Format: a.DramReportViewedFormat_Terminal}),
		Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Device}),
		Of(a.TrackDramEvidenceViewed, a.DramEvidenceViewedProperties{Resolved: true}),
		Of(a.TrackDramRecommendationActioned, a.DramRecommendationActionedProperties{Action: a.DramRecommendationActionedAction_Fix, View: a.DramRecommendationActionedView_Browser,
			FromStatus: a.DramRecommendationActionedFromStatus_Open, Pack: a.DramRecommendationActionedPack_Builtin, PackId: Ptr("infracost/recommend"), PackVersion: Ptr("0.1.0"), PatternId: Ptr("infracost/recommend"),
			WithNote: true, SinceFirstSetup: a.DramRecommendationActionedSinceFirstSetup_Under1D, FirstImprovement: true, Kind: a.DramRecommendationActionedKind_Script,
			Age: a.DramRecommendationActionedAge_Under3D, Via: a.DramRecommendationActionedVia_Hint, Signal: a.DramRecommendationActionedSignal_Shell}),
		Of(a.TrackDramRecommendationCreated, a.DramRecommendationCreatedProperties{Pack: a.DramRecommendationCreatedPack_Builtin, PackId: Ptr("infracost/recommend"), PackVersion: Ptr("0.1.0"),
			PatternId: Ptr("infracost/recommend"), Kind: a.DramRecommendationCreatedKind_Skill, SinceFirstSetup: a.DramRecommendationCreatedSinceFirstSetup_Under7D, AfterConfirmedFix: true}),
		Of(a.TrackDramRecommendationChecked, a.DramRecommendationCheckedProperties{Outcome: a.DramRecommendationCheckedOutcome_Confirmed, Pack: a.DramRecommendationCheckedPack_Installed,
			PackId: Ptr("acme/cost"), PackVersion: Ptr("1.2.0"), PatternId: Ptr("acme/cost"), Kind: a.DramRecommendationCheckedKind_Other, Signal: a.DramRecommendationCheckedSignal_Shell,
			DaysSinceFix: a.DramRecommendationCheckedDaysSinceFix_Under7D, SinceFirstSetup: a.DramRecommendationCheckedSinceFirstSetup_Under14D, FirstConfirmed: true, RecId: Ptr("3f9a1c0be47d2a65")}),
		Of(a.TrackDramRecommendationMeasured, a.DramRecommendationMeasuredProperties{RecId: Ptr("3f9a1c0be47d2a65"), Status: a.DramRecommendationMeasuredStatus_Fixed, Confirmed: true,
			Pack: a.DramRecommendationMeasuredPack_Builtin, PackId: Ptr("infracost/recommend"), PackVersion: Ptr("0.1.0"), PatternId: Ptr("infracost/recommend"),
			Kind: a.DramRecommendationMeasuredKind_Skill, Signal: a.DramRecommendationMeasuredSignal_Shell, DaysInStatus: 12, OccurrencesSince: 1, SessionsSince: 9, OccurrencesBefore: 8,
			SessionsBefore: 11, FallsByPercent: 50, AfterSessions: 3, SinceFirstSetup: a.DramRecommendationMeasuredSinceFirstSetup_Under30D}),
		Of(a.TrackDramRecommendationsViewed, a.DramRecommendationsViewedProperties{View: a.DramRecommendationsViewedView_Plugin, OpenedBy: a.DramRecommendationsViewedOpenedBy_Hint,
			OpenCount: 3, Stale: false, SinceFirstSetup: a.DramRecommendationsViewedSinceFirstSetup_Under4H}),
		Of(a.TrackDramHint, a.DramHintProperties{Outcome: a.DramHintOutcome_Shown, Pack: a.DramHintPack_Builtin, PackId: Ptr("infracost/recommend"), PackVersion: Ptr("0.1.0"),
			PatternId: Ptr("infracost/recommend"), By: a.DramHintBy_Keywords}),
		Of(a.TrackDramSetupFailed, a.DramSetupFailedProperties{Reason: a.DramSetupFailedReason_NoHistory, Step: a.DramSetupFailedStep_Detect, ClaudeFound: Ptr(true), CodexFound: Ptr(false), CopilotFound: Ptr(false)}),
		Of(a.TrackDramScheduleChanged, a.DramScheduleChangedProperties{On: true, Via: a.DramScheduleChangedVia_Command}),
		Of(a.TrackDramPackChanged, a.DramPackChangedProperties{Action: a.DramPackChangedAction_Install, Pack: Ptr(a.DramPackChangedPack_Installed), Count: 1}),
		Of(a.TrackDramTelemetryTurnedOff, a.DramTelemetryTurnedOffProperties{}),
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
