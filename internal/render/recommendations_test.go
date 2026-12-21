package render

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/ui"
)

func TestEvidenceLabelsTheCitedCountApartFromTheSignalsRate(t *testing.T) {
	i := store.Recommendation{
		Evidence: &store.Evidence{Count: 12, Sessions: 3},
		Signal:   &store.Signal{Type: propose.SignalTool, Value: "Edit"},
		Rate:     &store.Rate{Occurrences: 400, Sessions: 31, Since: time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)},
	}
	got := evidence(i)
	if !strings.HasPrefix(got, "Cited 12 times in 3 sessions. Signal: tool Edit; it matched 400 times in 31 sessions since ") {
		t.Fatalf("with a signal: %q", got)
	}
	i.Signal, i.Rate, i.Evidence = nil, nil, &store.Evidence{Count: 1, Sessions: 1}
	if got := evidence(i); got != "Cited 1 time in 1 session. No signal: mark it done by hand once it is fixed." {
		t.Fatalf("without a signal: %q", got)
	}
}

func TestTwoHoursOrMoreOfSavedTimeIsWrittenInHours(t *testing.T) {
	refreshed := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	for minutes, want := range map[int]string{119: "time 119 min per month", 150: "time 3h per month"} {
		var b bytes.Buffer
		item := store.Recommendation{ItemID: "rec-1", Name: "A prs script", Text: map[store.Slot]string{store.SlotReport: "p", store.SlotNextStep: "s"}, Savings: &store.Savings{MinutesPerMonth: &minutes, Basis: "basis"}}
		if err := Recommendations(&b, propose.List{RefreshedAt: &refreshed, Items: []propose.Rec{{Recommendation: item, Tag: "script", Status: status.Open}}}); err != nil || !strings.Contains(b.String(), want) {
			t.Fatalf("%d minutes: %v\n%s", minutes, err, b.String())
		}
	}
}

func TestTheListSaysWhenARefreshReadOnlyPartOfTheHistory(t *testing.T) {
	refreshed := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	list := func(read history.Coverage) string {
		var b bytes.Buffer
		calls := map[string]propose.Call{"claude-1": {AccountLabel: "claude", Status: propose.CallDone, Read: &read}}
		if err := Recommendations(&b, propose.List{RefreshedAt: &refreshed, Calls: calls}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	if got := strings.Join(strings.Fields(list(history.Coverage{Sessions: 22, SessionsShown: 18, Prompts: 3380, PromptsShown: 1204, Shortened: true})), " "); !strings.Contains(got, "claude: the last refresh read 18 of 22 sessions and 1,204 of 3,380 prompts, with prompts shortened and replies left out to fit.") {
		t.Fatalf("cut:\n%s", got)
	}
	if got := strings.Join(strings.Fields(list(history.Coverage{Sessions: 22, SessionsShown: 22, Prompts: 3380, PromptsShown: 1204, PromptsSummarised: 2176})), " "); !strings.Contains(got, "claude: the last refresh read 22 of 22 sessions and 1,204 of 3,380 prompts in full and summarized 2,176.") {
		t.Fatalf("summarized:\n%s", got)
	}
	if got := strings.Join(strings.Fields(list(history.Coverage{Sessions: 22, SessionsShown: 18, Prompts: 3380, PromptsShown: 1204, PromptsSummarised: 1900, Shortened: true})), " "); !strings.Contains(got, "read 18 of 22 sessions and 1,204 of 3,380 prompts one by one and summarized 1,900, with prompts shortened and replies left out to fit.") {
		t.Fatalf("summarized and cut:\n%s", got)
	}
	if got := list(history.Coverage{Sessions: 2, SessionsShown: 2, Prompts: 9, PromptsShown: 9}); strings.Contains(got, "the last refresh read") {
		t.Fatalf("complete:\n%s", got)
	}
}

// An item from a working copy is named as local, as one from an unverified
// pack is named as unverified; any other item carries no note.
func TestPackNoteNamesLocalAndUnverifiedPacks(t *testing.T) {
	for _, tc := range []struct {
		name string
		rec  store.Recommendation
		want string
	}{
		{"local", store.Recommendation{PackID: "acme/y", PackKind: "local", PackTrust: "allowed"}, "From acme/y, a local pack read from a working directory"},
		{"unverified", store.Recommendation{PackID: "acme/x", PackKind: "installed", PackTrust: "unverified", PackRepo: "github.com/acme/x"}, "Proposed by acme/x, an unverified pack from github.com/acme/x"},
		{"allowed installed", store.Recommendation{PackID: "infracost/iac", PackKind: "installed", PackTrust: "allowed"}, ""},
		{"path registry", store.Recommendation{PackID: "acme/x", PackKind: "local", PackTrust: "allowed", PackRepo: "/abs/registry"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rec.PackNote(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// The list names a local pack on the item's card, not only in show.
func TestTheListCardNamesALocalPack(t *testing.T) {
	var b bytes.Buffer
	item := propose.Rec{Recommendation: store.Recommendation{ItemID: "x", Name: "Plan first", PackID: "infracost/iac", PackKind: "local"}, Status: status.Open}
	if err := Recommendations(&b, propose.List{Items: []propose.Rec{item}}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(b.String(), "From infracost/iac, a local pack read from a working directory"); got != 1 {
		t.Fatalf("note shown %d times:\n%s", got, b.String())
	}
}

// A snoozed card says when it is back, counted from the now it is given, a
// fixed or dismissed one when it closed, and the change is labeled as the
// browser labels it.
// A pack's tag cannot add a line to the card.
func TestACardKeepsTheTagOnOneLine(t *testing.T) {
	item := propose.Rec{Recommendation: store.Recommendation{ItemID: "x", Name: "Plan first"}, Tag: "skill\n  infracost/iac 2.0.0 built in"}
	var b bytes.Buffer
	if err := renderView(&b, func(v *View) { v.recCard(item, changeLines, time.Now()) }); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.Contains(got, "skill infracost/iac 2.0.0 built in") {
		t.Fatalf("tag split across lines:\n%s", got)
	}
}

func TestASnoozedCardSaysWhenItIsBack(t *testing.T) {
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	until := now.Add(6*24*time.Hour + time.Hour)
	item := propose.Rec{Recommendation: store.Recommendation{ItemID: "x", Name: "Plan first", Text: map[store.Slot]string{store.SlotNextStep: "Plan."}}, Status: status.Snoozed, SnoozedUntil: &until}
	var b bytes.Buffer
	if err := renderView(&b, func(v *View) { v.recCard(item, changeLines, now) }); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.Contains(got, "snoozed, back in 7d") || !strings.Contains(got, "change") || strings.Contains(got, "solution") {
		t.Fatalf("card:\n%s", got)
	}
	at := now.Add(-2 * 24 * time.Hour)
	for _, s := range []string{status.Fixed, status.Dismissed} {
		item.Status, item.SnoozedUntil, item.At = s, nil, &at
		b.Reset()
		if err := renderView(&b, func(v *View) { v.recCard(item, changeLines, now) }); err != nil || !strings.Contains(b.String(), s+" 2d ago") {
			t.Fatalf("a %s card says so:\n%s", s, b.String())
		}
	}
	item.Status, item.SnoozedUntil, item.At = status.Open, nil, nil
	b.Reset()
	if err := renderView(&b, func(v *View) { v.recCard(item, changeLines, now) }); err != nil || strings.Contains(b.String(), "back in") {
		t.Fatalf("an open card says nothing of a snooze:\n%s", b.String())
	}
}

func TestABudgetStateIsOneWarningAndANoteIsMuted(t *testing.T) {
	refreshed := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	calls := map[string]propose.Call{}
	for _, k := range []string{"a", "a/x", "a/y", "b", "b/x", "b/y"} {
		calls[k] = propose.Call{AccountLabel: k[:1], At: refreshed, Status: propose.CallSkipped, Budget: "pace", Action: "act", Problem: k + ": the last refresh didn't propose"}
	}
	problems, notes := propose.Problems(calls)
	var b bytes.Buffer
	if err := Recommendations(&b, propose.List{RefreshedAt: &refreshed, Calls: calls, Problems: problems, Notes: notes}); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.Fields(b.String()), " ")
	if strings.Count(got, ui.GlyphWarn) != 1 || strings.Count(got, "skipped calls for a, b") != 1 || strings.Contains(got, "didn't propose") {
		t.Fatalf("pace:\n%s", b.String())
	}

	for k, c := range calls {
		c.Budget = "off"
		calls[k] = c
	}
	problems, notes = propose.Problems(calls)
	b.Reset()
	if err := Recommendations(&b, propose.List{RefreshedAt: &refreshed, Calls: calls, Problems: problems, Notes: notes}); err != nil {
		t.Fatal(err)
	}
	got = strings.Join(strings.Fields(b.String()), " ")
	if strings.Contains(got, ui.GlyphWarn) || strings.Count(got, "The AI budget was $0") != 1 {
		t.Fatalf("off:\n%s", b.String())
	}
}
