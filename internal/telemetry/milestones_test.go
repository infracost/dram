package telemetry

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	a "github.com/infracost/analytics-go"
)

func TestFirstSetupIsRecordedOnceAndNeverMoved(t *testing.T) {
	state := t.TempDir()
	first := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if err := MarkSetup(state, first, time.Time{}); err != nil {
		t.Fatal(err)
	}
	for _, again := range []time.Time{first.Add(time.Hour), first.Add(-time.Hour), first.Add(30 * 24 * time.Hour)} {
		if err := MarkSetup(state, again, again.Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if got := ReadMilestones(state).FirstSetupAt; got == nil || !got.Equal(first) {
		t.Fatalf("setting up again moved the first setup to %v", got)
	}
}

func TestSourceIsRecordedOnce(t *testing.T) {
	state := t.TempDir()
	for _, s := range []InstallSource{"", "docs", "site"} {
		if err := MarkSource(state, s); err != nil {
			t.Fatal(err)
		}
	}
	if got := ReadMilestones(state).Source; got != "docs" {
		t.Fatalf("source %q, want docs", got)
	}
}

func TestOnlyTheFirstImprovementIsFirst(t *testing.T) {
	state := t.TempDir()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	for i, want := range []bool{true, false, false} {
		first, err := MarkImprovement(state, now.Add(time.Duration(i)*time.Hour))
		if err != nil || first != want {
			t.Fatalf("improvement %d: first %v %v, want %v", i, first, err, want)
		}
	}
	if got := ReadMilestones(state).FirstImprovementAt; got == nil || !got.Equal(now) {
		t.Fatalf("first improvement %v, want %v", got, now)
	}
}

func TestUnreadableMilestonesAreLeftAlone(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, milestonesFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MarkSetup(state, time.Now(), time.Time{}); err == nil {
		t.Fatal("an unreadable file was started again")
	}
	if first, err := MarkImprovement(state, time.Now()); err == nil || first {
		t.Fatalf("an unreadable file made this the first improvement: %v %v", first, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{not json" {
		t.Fatalf("the file was rewritten: %s", b)
	}
}

func TestSinceSetupOf(t *testing.T) {
	setup := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cases := []struct {
		after time.Duration
		want  SinceSetup
	}{
		{0, SinceUnder1h}, {time.Hour - time.Second, SinceUnder1h}, {time.Hour, SinceUnder4h},
		{4 * time.Hour, SinceUnder1d}, {day - time.Second, SinceUnder1d}, {day, SinceUnder3d},
		{3 * day, SinceUnder7d}, {7*day - time.Second, SinceUnder7d}, {7 * day, SinceUnder14d},
		{14 * day, SinceUnder30d}, {30 * day, SinceAtLeast30d},
	}
	for _, c := range cases {
		if got := SinceSetupOf(&setup, setup.Add(c.after)); got != c.want {
			t.Errorf("%v after setup: %s, want %s", c.after, got, c.want)
		}
	}
	if got := SinceSetupOf(nil, setup); got != SinceUnknown {
		t.Errorf("no setup recorded: %s", got)
	}
}

func TestAgeOf(t *testing.T) {
	type age = a.DramRecommendationActionedAge
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	if got := AgeOf[age](nil, now); got != a.DramRecommendationActionedAge_Unknown {
		t.Fatalf("no time: %s", got)
	}
	for _, c := range []struct {
		ago  time.Duration
		want age
	}{
		{0, "under-1d"}, {day - time.Second, "under-1d"}, {day, "under-3d"}, {3 * day, "under-7d"},
		{7 * day, "under-14d"}, {14 * day, "under-30d"}, {30 * day, "at-least-30d"}, {400 * day, "at-least-30d"},
	} {
		at := now.Add(-c.ago)
		if got := AgeOf[age](&at, now); got != c.want || !got.Valid() {
			t.Errorf("%s ago: %s, want %s", c.ago, got, c.want)
		}
	}
}

func TestAKindOrSignalThisVersionDoesNotNameIsOther(t *testing.T) {
	for in, want := range map[string]a.DramRecommendationCreatedKind{"script": "script", "model": "model", "": "none", "runbook": "other"} {
		if got := RecKindOf[a.DramRecommendationCreatedKind](in); got != want {
			t.Errorf("RecKindOf(%q) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]a.DramRecommendationCheckedSignal{"shell": "shell", "followup-changes-files": "followup-changes-files", "": "none", "gh pr view": "other"} {
		if got := RecSignalOf[a.DramRecommendationCheckedSignal](in); got != want {
			t.Errorf("RecSignalOf(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestARecommendationKeepsTheTimeItWasFirstSeen(t *testing.T) {
	state := t.TempDir()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	none := func(string) bool { return false }
	if err := RecordSeen(state, now, []string{"a", "b"}, none); err != nil {
		t.Fatal(err)
	}
	if err := RecordSeen(state, now.Add(time.Hour), []string{"a", "c"}, none); err != nil {
		t.Fatal(err)
	}
	if got := SeenAt(state, "a"); got == nil || !got.Equal(now) {
		t.Fatalf("a was first seen at %v, want %v", got, now)
	}
	if got := SeenAt(state, "c"); got == nil || !got.Equal(now.Add(time.Hour)) {
		t.Fatalf("c %v", got)
	}
	if SeenAt(state, "zzz") != nil {
		t.Fatal("a key never seen has a time")
	}
	// Past seenKeep, an entry goes unless its recommendation is still live.
	later := now.Add(seenKeep + 2*time.Hour)
	if err := RecordSeen(state, later, nil, func(k string) bool { return k == "b" }); err != nil {
		t.Fatal(err)
	}
	if SeenAt(state, "a") != nil || SeenAt(state, "c") != nil || SeenAt(state, "b") == nil {
		t.Fatal("pruning kept a gone entry or dropped a live one")
	}
	b, _ := os.ReadFile(filepath.Join(state, seenFile))
	if want := `{"b":"2026-12-10T09:00:00Z"}`; strings.Join(strings.Fields(string(b)), "") != want {
		t.Fatalf("the file holds more than keys and times: %s", b)
	}
}

func TestRecIDIsSaltedByALocalSecretThatIsNeverSent(t *testing.T) {
	state, other := t.TempDir(), t.TempDir()
	a, b := RecIDOf(state, "k/a"), RecIDOf(state, "k/b")
	if _, err := os.Stat(filepath.Join(state, recIDSaltFile)); err != nil {
		t.Fatalf("no salt saved: %v", err)
	}
	id, _ := installID(state)
	unsalted := sha256.Sum256([]byte(id + "\x00" + "k/a"))
	if len(a) != 16 || a == b || a != RecIDOf(state, "k/a") || a == RecIDOf(other, "k/a") || string(a) == hex.EncodeToString(unsalted[:8]) {
		t.Fatalf("ids %q %q, other install %q", a, b, RecIDOf(other, "k/a"))
	}
}

func TestASetupKnownOnlyByABoundIsNeverGivenAShortAge(t *testing.T) {
	state := t.TempDir()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	bound := now.Add(-7 * 24 * time.Hour)
	if err := MarkSetupBefore(state, bound); err != nil {
		t.Fatal(err)
	}
	if err := MarkSetup(state, now, time.Time{}); err != nil {
		t.Fatal(err)
	}
	m := ReadMilestones(state)
	if m.FirstSetupAt != nil || m.SetupBefore == nil || !m.SetupBefore.Equal(bound) {
		t.Fatalf("a later setup replaced the bound: %+v", m)
	}
	if got := SinceSetupBefore(bound, now); got != SinceUnknown {
		t.Fatalf("7 days after the bound is %q, want unknown: the setup may be months older", got)
	}
	if got := SinceSetupBefore(bound, now.Add(30*24*time.Hour)); got != SinceAtLeast30d {
		t.Fatalf("37 days after the bound is %q, want at-least-30d", got)
	}
}
