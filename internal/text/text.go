package text

// Text for people reads the same way everywhere. Dates and times are in local
// time: "13 Oct" for a day, "20 Oct, 13:16" for a moment and "week of 13 Oct"
// for a week. A window bound at UTC midnight, such as the start of a default
// window, is shown as its UTC day. Counts separate thousands
// with commas and take a noun that agrees with the count.

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/shopspring/decimal"
)

// Date is a day such as "13 Oct", or "" for the zero time.
func Date(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2 Jan")
}

// Time is a moment such as "20 Oct, 13:16", or "" for the zero time.
func Time(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return Date(t) + ", " + t.Local().Format("15:04")
}

// Bound is Date for a window bound, except that a bound at UTC midnight,
// where windows are cut, is shown as its UTC day.
func Bound(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	if u := t.UTC(); u.Equal(u.Truncate(24 * time.Hour)) {
		return u.Format("2 Jan")
	}
	return Date(t)
}

// Range is a window's bounds as days, such as "13 Oct to 20 Oct", each as
// Bound shows it.
func Range(start, end time.Time) string {
	return Bound(start) + " to " + Bound(end)
}

// Ago is how long before now t was, in its largest whole unit: "just now"
// under a minute, minutes under an hour, hours under two days, else days. A
// time after now is "just now", and the zero time is "never".
func Ago(t, now time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := max(0, now.Sub(t))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// BackIn is when a snoozed item returns, in whole days rounded up and at
// least one: "back in 3d". The plugin's backIn counts the same way.
func BackIn(until, now time.Time) string {
	days := max(1, int((until.Sub(now)+24*time.Hour-1)/(24*time.Hour)))
	return fmt.Sprintf("back in %dd", days)
}

// ParseTime reads an RFC 3339 timestamp, or a plain date.
func ParseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999", time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// TimeString is Time for a timestamp string; one it cannot read is returned
// unchanged.
func TimeString(s string) string {
	if t, ok := ParseTime(s); ok {
		return Time(t)
	}
	return s
}

// Plural writes n with its noun, such as "1 session" or "1,500 sessions". The
// plural adds "s" to noun.
func Plural[T ~int | ~int64](n T, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return Grouped(n) + " " + noun + "s"
}

// Grouped writes n with commas between thousands, such as "1,500".
func Grouped[T ~int | ~int64](n T) string {
	s := fmt.Sprint(n)
	first := 0
	if n < 0 {
		first = 1
	}
	for i := len(s) - 3; i > first; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Dollars is an amount rounded to whole dollars, or to cents under a dollar.
func Dollars(d decimal.Decimal) string {
	if d.LessThan(decimal.NewFromInt(1)) {
		return "$" + d.StringFixed(2)
	}
	return "$" + Grouped(d.Round(0).IntPart())
}

// Printable is s without ANSI sequences or control characters other than
// newlines and tabs, so text from a model or a session can't drive the
// terminal it is printed in.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, ansi.Strip(s))
}
