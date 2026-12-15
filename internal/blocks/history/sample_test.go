package history

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/history/historytest"
)

// sampleHistory is ten one-prompt sessions, one a day from October 3. S1
// also has a prompt on October 9, after it started.
func sampleHistory() *Digest {
	h := historytest.New()
	for day := 3; day <= 12; day++ {
		b := h.Session(fmt.Sprintf("s%d", day), day).Prompt(0, fmt.Sprintf("work on day %d", day)).Answer(1)
		if day == 3 {
			b.Prompt(6*24*60, "back to it").Answer(6*24*60 + 1)
		}
	}
	return NewDigest(IndexReport(h.R), account, since)
}

func sessionBytes(d *Digest, ss ...*Session) int {
	r, n := d.renderer(), 0
	for _, s := range ss {
		var b strings.Builder
		r.renderSession(&b, s, s.Episodes, style{prompt: digestPrompt, reply: digestReply})
		n += b.Len()
	}
	return n
}

func TestSampleKeepsNewSessionsFirstAndFillsWithOlderOnes(t *testing.T) {
	d := sampleHistory()
	cut := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	fresh := d.NewSince(cut)
	labels := []string{}
	for _, s := range fresh {
		labels = append(labels, s.Label)
	}
	// S1 started on October 3 but its last turn is on October 9.
	if got := strings.Join(labels, ","); got != "S1,S6,S7,S8,S9,S10" {
		t.Fatalf("new sessions %s", got)
	}
	one := sessionBytes(d, d.Sessions[9])
	tests := []struct {
		name     string
		maxBytes int
		check    func(t *testing.T, keep map[*Session]bool)
	}{
		{"everything fits", sessionBytes(d, d.Sessions...), func(t *testing.T, keep map[*Session]bool) {
			if keep != nil {
				t.Fatalf("keep %d", len(keep))
			}
		}},
		{"only the new sessions fit", sessionBytes(d, fresh...) + one/2, func(t *testing.T, keep map[*Session]bool) {
			if len(keep) != len(fresh) {
				t.Fatalf("keep %d of %d new", len(keep), len(fresh))
			}
			for _, s := range fresh {
				if !keep[s] {
					t.Fatalf("%s left out", s.Label)
				}
			}
		}},
		{"older sessions fill what is left", sessionBytes(d, fresh...) + 2*one + one/2, func(t *testing.T, keep map[*Session]bool) {
			if len(keep) != len(fresh)+2 {
				t.Fatalf("keep %d", len(keep))
			}
		}},
		{"the new sessions are over the budget", sessionBytes(d, fresh[1:4]...) + one/2, func(t *testing.T, keep map[*Session]bool) {
			if got := labelsOf(keep); got != "S10,S8,S9" {
				t.Fatalf("keep %s, want the newest three", got)
			}
		}},
		{"nothing fits", one / 2, func(t *testing.T, keep map[*Session]bool) {
			if keep == nil || len(keep) != 0 {
				t.Fatalf("keep %v", keep)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keep := d.Sample(cut, shareOf(d, tt.maxBytes), 7)
			if n := sessionBytes(d, keys(keep)...); n > tt.maxBytes {
				t.Fatalf("%d bytes over %d", n, tt.maxBytes)
			}
			tt.check(t, keep)
		})
	}
}

func TestTheSameSeedFillsWithTheSameOlderSessions(t *testing.T) {
	d := sampleHistory()
	cut := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	share := shareOf(d, sessionBytes(d, d.NewSince(cut)...)+2*sessionBytes(d, d.Sessions[9])+sessionBytes(d, d.Sessions[9])/2)
	first := labelsOf(d.Sample(cut, share, 42))
	for range 5 {
		if got := labelsOf(sampleHistory().Sample(cut, share, 42)); got != first {
			t.Fatalf("%s then %s", first, got)
		}
	}
	differs := false
	for seed := range uint64(20) {
		differs = differs || labelsOf(d.Sample(cut, share, seed)) != first
	}
	if !differs {
		t.Fatal("every seed picked the same sessions")
	}
}

func TestASampledDigestKeepsWholeWindowLabelsAndTotals(t *testing.T) {
	d := sampleHistory()
	full, all := d.Fitted()
	keep := map[*Session]bool{d.Sessions[2]: true, d.Sessions[7]: true}
	text, read := d.FittedTo(keep, digestMaxBytes)
	head := func(s string) string { before, _, _ := strings.Cut(s, "\n## "); return before }
	if head(text) != head(full) {
		t.Fatalf("totals changed:\n%s\n---\n%s", head(text), head(full))
	}
	if !strings.Contains(text, "\n## S3 |") || !strings.Contains(text, "\n## S8 |") || strings.Contains(text, "\n## S1 |") {
		t.Fatalf("labels:\n%s", text)
	}
	if !strings.Contains(text, "(8 sessions not sampled, to fit the AI budget)") {
		t.Fatalf("no sampled line:\n%s", text)
	}
	if read.Sessions != all.Sessions || read.SessionsShown != 2 || !read.Sampled || read.Complete() || read.Bytes != len(text) {
		t.Fatalf("read %+v", read)
	}
	if all.Sampled {
		t.Fatalf("an unsampled read %+v", all)
	}
}

func TestFittedToShortensASampleToTheBytesItsAllotmentBuys(t *testing.T) {
	d := sampleHistory()
	keep := map[*Session]bool{d.Sessions[0]: true, d.Sessions[1]: true, d.Sessions[2]: true}
	whole, _ := d.FittedTo(keep, digestMaxBytes)
	head, _ := d.FittedTo(map[*Session]bool{}, digestMaxBytes)
	limit := (len(whole) + len(head)) / 2
	text, read := d.FittedTo(keep, limit)
	if len(text) > limit || len(text) >= len(whole) || !read.Sampled {
		t.Fatalf("%d bytes for a %d limit, %d unfitted, read %+v", len(text), limit, len(whole), read)
	}
}

// shareOf is maxBytes as a share of every session's text.
func shareOf(d *Digest, maxBytes int) float64 {
	return float64(maxBytes) / float64(sessionBytes(d, d.Sessions...))
}

func keys(m map[*Session]bool) []*Session {
	out := []*Session{}
	for s := range m {
		out = append(out, s)
	}
	return out
}

func labelsOf(m map[*Session]bool) string {
	out := []string{}
	for s := range m {
		out = append(out, s.Label)
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}
