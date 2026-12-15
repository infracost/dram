package text

import (
	"testing"
	"time"

	"github.com/infracost/dram/internal/testutil"
)

func TestFormatsReadTheSameEverywhere(t *testing.T) {
	t.Cleanup(testutil.InZone(time.UTC))
	for _, c := range []struct{ got, want string }{
		{Date(testutil.At("2026-10-13T08:00:00Z")), "13 Oct"},
		{Range(testutil.At("2026-10-13T00:00:00Z"), testutil.At("2026-10-20T23:59:59Z")), "13 Oct to 20 Oct"},
		{Date(time.Time{}), ""},
		{TimeString("2026-10-20T13:16:00.123456Z"), "20 Oct, 13:16"},
		{TimeString("not a date"), "not a date"},
		{TimeString("2026-10-13"), "13 Oct, 00:00"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

func TestAgoIsInTheLargestWholeUnit(t *testing.T) {
	now := testutil.At("2026-10-20T12:00:00Z")
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{
		{-time.Hour, "just now"},
		{0, "just now"},
		{59 * time.Second, "just now"},
		{time.Minute, "1m ago"},
		{59*time.Minute + 59*time.Second, "59m ago"},
		{time.Hour, "1h ago"},
		{48*time.Hour - time.Second, "47h ago"},
		{48 * time.Hour, "2d ago"},
		{10*24*time.Hour + 23*time.Hour, "10d ago"},
	} {
		if got := Ago(now.Add(-c.ago), now); got != c.want {
			t.Errorf("Ago(now - %s) = %q, want %q", c.ago, got, c.want)
		}
	}
	if got := Ago(time.Time{}, now); got != "never" {
		t.Errorf("Ago(zero) = %q, want never", got)
	}
}

// The plugin's backIn test uses the same cases.
func TestBackInRoundsUpToWholeDays(t *testing.T) {
	now := testutil.At("2026-10-20T12:00:00Z")
	for _, c := range []struct {
		left time.Duration
		want string
	}{
		{7 * 24 * time.Hour, "back in 7d"},
		{6*24*time.Hour + time.Hour, "back in 7d"},
		{time.Hour, "back in 1d"},
		{-time.Hour, "back in 1d"},
	} {
		if got := BackIn(now.Add(c.left), now); got != c.want {
			t.Errorf("BackIn(now + %s) = %q, want %q", c.left, got, c.want)
		}
	}
}

func TestDatesAreLocal(t *testing.T) {
	auckland, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(testutil.InZone(auckland))
	if got := TimeString("2026-10-19T23:30:00Z"); got != "20 Oct, 12:30" {
		t.Fatal(got)
	}
}

// A bound at UTC midnight, where windows are cut, reads as its UTC day
// wherever it is shown; a local day would start it a day early west of UTC.
// Any other bound, such as the newest activity or a --since or --until date,
// reads as its local day.
func TestWindowBoundsAreUTCDaysOnlyAtUTCMidnight(t *testing.T) {
	t.Cleanup(testutil.InZone(time.FixedZone("UTC-8", -8*3600)))
	if got := Range(time.Date(2026, 10, 13, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 20, 7, 0, 0, 0, time.UTC)); got != "13 Oct to 19 Oct" {
		t.Fatal(got)
	}
	if got := Bound(time.Date(2026, 10, 13, 0, 0, 0, 0, time.UTC)); got != "13 Oct" {
		t.Fatal(got)
	}
	// --since 2026-10-13 --until 2026-10-20 in UTC+13.
	t.Cleanup(testutil.InZone(time.FixedZone("UTC+13", 13*3600)))
	if got := Range(time.Date(2026, 10, 13, 0, 0, 0, 0, time.Local), time.Date(2026, 10, 20, 23, 59, 59, 0, time.Local)); got != "13 Oct to 20 Oct" {
		t.Fatal(got)
	}
}

func TestPlural(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{0, "0 sessions"},
		{1, "1 session"},
		{2, "2 sessions"},
		{1500, "1,500 sessions"},
		{-1, "-1 sessions"},
	} {
		if got := Plural(tc.n, "session"); got != tc.want {
			t.Errorf("Plural(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestGrouped(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want string
	}{
		{0, "0"},
		{999, "999"},
		{1000, "1,000"},
		{1234567, "1,234,567"},
		{-1234, "-1,234"},
		{-123, "-123"},
	} {
		if got := Grouped(tc.n); got != tc.want {
			t.Errorf("Grouped(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}
