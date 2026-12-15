package history

import (
	"strings"
	"testing"

	"github.com/infracost/dram/internal/blocks/history/historytest"
)

// behaviourHistory is the structural fixture, digested.
func behaviourHistory() *Digest {
	return NewDigest(IndexReport(historytest.BehaviourHistory().R), account, windowStart)
}

func TestTheHistoryCountsHowTheSessionsWent(t *testing.T) {
	text := behaviourHistory().Text()
	for _, want := range []string{
		"# How the sessions went, counted from their structure",
		"- 3 attended sessions, 6 prompts",
		"Shell commands by name: cd internal ×3, go test ×3, python3 ×3",
		"changed directory and then ran more in the same call: 3; that ran an inline script (python -, node -e, bash -c): 3",
		"Prompts of 2 words or fewer: 3; most often: ok ×3",
		"- C1: 40 sessions in project cli-ai ran only /usage, the last 2026-10-30",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("history lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "project old") {
		t.Error("a group last seen before the window is left out")
	}
}
