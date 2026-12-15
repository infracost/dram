package history

import (
	"math"
	"testing"

	"github.com/infracost/dram/internal/blocks/history/historytest"
)

// timedHistory is the timed-call fixture, digested.
func timedHistory() *Digest {
	h := historytest.New()
	historytest.TimedCalls(h)
	return NewDigest(IndexReport(h.R), account, windowStart)
}

func TestTheSpeedIsFittedFromThePersonsOwnCalls(t *testing.T) {
	d := timedHistory()
	if s := d.Fit; s.Calls != 40 || math.Abs(s.Uncached*1000-0.2) > 0.01 || math.Abs(s.Cached*1000-0.01) > 0.002 {
		t.Fatalf("%+v", s)
	}
	if NewDigest(IndexReport(historytest.New().R), account, windowStart).Fit.Calls != 0 {
		t.Fatal("no calls, no fit")
	}
}
