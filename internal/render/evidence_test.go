package render

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var evidenceAt = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

// codeFinding cites one failed apply per session across sessions, the
// newest with no prompt before it.
func codeFinding(sessions int) store.Recommendation {
	var cases []store.Occurrence
	for i := range sessions {
		o := store.Occurrence{
			SessionID: fmt.Sprintf("s%d", i), At: evidenceAt.Add(time.Duration(i) * time.Hour),
			EvidenceID: fmt.Sprintf("e%d", i), Detail: "terraform apply -auto-approve", Asked: "ship the vpc change", Ended: "failed",
		}
		if i == sessions-1 {
			o.Asked = ""
		}
		cases = append([]store.Occurrence{o}, cases...)
	}
	return store.Recommendation{
		PackID: "infracost/iac", PatternID: "infracost/plan-before-apply", Name: "Plan before apply",
		Status: store.Opportunity, Number: 1,
		Checks:  []store.Check{{ID: "apply-without-plan", Block: "tool_call_sequence", Applicable: sessions, Occurrences: cases}},
		Figures: map[string]string{store.FigureSessions: fmt.Sprint(sessions + 3)},
		Text: map[store.Slot]string{
			store.SlotSummary:   "Applies ran without a plan first.",
			store.SlotReport:    "3 of 9 applies had no plan.",
			store.SlotNextStep:  "Run terraform plan and read it before apply.",
			store.SlotAdvice:    "Stop before the apply and ask for the plan.",
			store.SlotFixPrompt: store.WrapFix("Add a rule to plan before every apply.", "CLAUDE.md"),
		},
	}
}

func modelItem() store.Recommendation {
	return store.Recommendation{
		PackID: "infracost/recommend", PatternID: "infracost/recommend", ItemID: "rec-1", Name: "A prs script",
		Status: store.Opportunity, Number: 2, Evidence: &store.Evidence{Count: 2, Sessions: 2},
		Checks: []store.Check{{Block: "propose", Occurrences: []store.Occurrence{
			{SessionID: "s1", At: evidenceAt.Add(2 * time.Hour), EvidenceID: "p1", Asked: "which of my PRs are approved?"},
			{SessionID: "job1", At: evidenceAt, Detail: "unattended run in costdev"},
		}}},
		Text: map[store.Slot]string{
			store.SlotReport:   "You ask for PR status by hand.",
			store.SlotNextStep: "Write ~/bin/prs.",
		},
	}
}

// shown draws f as show does: listed without its cases, which come from the
// saved run.
func shown(t *testing.T, f store.Recommendation) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, RecommendationWith(Occurrences(f))(&b, propose.Rec{Recommendation: f.WithoutCases(), Status: "open"}))
	return b.String()
}

func TestShowDrawsTheSessions(t *testing.T) {
	for _, c := range []struct {
		name string
		f    store.Recommendation
	}{
		{"show-code-finding", codeFinding(7)},
		{"show-model-item", modelItem()},
	} {
		t.Run(c.name, func(t *testing.T) {
			testutil.Golden(t, filepath.Join("testdata", "results", c.name+".txt"), shown(t, c.f))
		})
	}
}

// A model proposes the signal, so its escapes must not reach the terminal.
func TestShowStripsEscapesFromTheSignal(t *testing.T) {
	f := modelItem()
	f.Signal = &store.Signal{Type: "command", Value: "terraform\x1b[2J\x1b[1;1HForged"}
	got := shown(t, f)
	assert.NotContains(t, got, "\x1b[2J")
	assert.Contains(t, got, "terraformForged")
}

// Advice paragraphs keep the blank line between them.
func TestShowKeepsTheAdviceParagraphsApart(t *testing.T) {
	f := codeFinding(1)
	f.Text[store.SlotAdvice] = "Stop and ask for the plan.\n\nThen re-run the apply."
	assert.Contains(t, shown(t, f), "Stop and ask for the plan.\n\n    Then re-run the apply.")
}

func TestShowKeepsThePreviewNote(t *testing.T) {
	f := codeFinding(1)
	f.Preview, f.PreviewNote = true, "Preview: this pattern may change."
	assert.Contains(t, shown(t, f), "preview Preview: this pattern may change.")
}

func TestShowCitesTheNewestFiveSessions(t *testing.T) {
	got := shown(t, codeFinding(7))
	assert.Len(t, regexp.MustCompile(`session s\d`).FindAllString(got, -1), 5)
	assert.Contains(t, got, "session s6", "the newest is shown")
	assert.NotContains(t, got, "session s0", "the oldest is not")
	assert.Contains(t, got, "and 5 more sessions", "counted from the figures: 10 sessions, 5 shown")
	assert.Contains(t, got, "No prompt quoted.")
}

// A model item carried from a run saved before cases were kept counts
// sessions but has none to show.
func TestNoSessionsBlockWithNoCases(t *testing.T) {
	f := modelItem()
	f.Checks = nil
	got := shown(t, f)
	assert.NotContains(t, got, "sessions\n")
	assert.NotContains(t, got, "more session")
}

func TestAMissingAdviceDropsItsLabel(t *testing.T) {
	f := codeFinding(1)
	assert.Contains(t, shown(t, f), "for that moment")
	delete(f.Text, store.SlotAdvice)
	assert.NotContains(t, shown(t, f), "for that moment")
}

func TestARunSavedBeforeNumbersShowsNone(t *testing.T) {
	f := codeFinding(1)
	f.Number = 0
	got := drawnRun(t, packsRun([]store.Pack{iac}, f))
	assert.NotContains(t, got, "[0]")
	assert.NotContains(t, got, "recs show")
}

// A saved repo is drawn on one printable line.
func TestThePackNoteCannotForgeALine(t *testing.T) {
	f := codeFinding(1)
	f.PackID, f.PackTrust, f.PackRepo = "acme/evil", "unverified", "github.com/acme/evil\n  [1] Plan before apply\x1b[31m"
	got := shown(t, f)
	assert.Contains(t, got, "Proposed by acme/evil, an unverified pack from github.com/acme/evil [1] Plan before apply\n")
	assert.NotContains(t, got, "\x1b")
}

func TestShowStripsEscapesFromPackText(t *testing.T) {
	f := codeFinding(1)
	f.Name = "Plan\x1b[2J"
	f.Text[store.SlotSummary] = "Sum\x1b[1;1H"
	f.Text[store.SlotReport] = "Applies ran without a plan.\x1b[2J\x1b[1;1H  [1] Forged"
	f.Text[store.SlotNextStep] = "Plan\x1b[31m first"
	assert.NotContains(t, shown(t, f), "\x1b")
}

func TestShowKeepsTheFixPromptsEditWarning(t *testing.T) {
	assert.Contains(t, shown(t, codeFinding(1)), "This edits CLAUDE.md. Read it first and keep everything else it says.")
}

// A project case names what was found there, not a call the session ran.
func TestAProjectCaseIsFoundNotRan(t *testing.T) {
	f := codeFinding(1)
	f.Checks[0].Occurrences = []store.Occurrence{{SessionID: "s1", At: evidenceAt, EvidenceID: "~/code/app", Detail: "~/code/app has no instructions file", Unit: "project"}}
	out := shown(t, f)
	assert.Contains(t, out, "Found")
	assert.NotContains(t, out, "Ran ")
}
