package history

import (
	"fmt"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/testutil"
)

// summaryHistory is 30 ordinary prompts, each long enough and distinct
// enough that only the costliest tenth is notable, so the rest summarize.
func summaryHistory() *historytest.Builder {
	h := historytest.New()
	s := h.SessionOf("claude:plain", 3, historytest.Attended("cli-ai"))
	filler := strings.Repeat("and check what the handler in that package does ", 4)
	for i := 1; i <= 30; i++ {
		minute := float64(i) * 3
		s.Prompt(minute, fmt.Sprintf("task %d: %s", i, filler)).
			CallOf(minute+0.5, true, "claude-opus-5-5", fmt.Sprintf("0.%02d", i)).
			Reply(minute+2, fmt.Sprintf("Done with %d: %s", i, filler))
	}
	return h
}

// The HISTORY section of the proposal call's prompt, byte for byte. The
// substring tests say what each line means; these hold the whole text, so a
// later step that moves the rendering has to keep it identical.
func TestTheDigestTextIsTheBytesInTestdata(t *testing.T) {
	for _, c := range []struct {
		name string
		d    *Digest
	}{
		{"digest", NewDigest(IndexReport(historytest.DigestHistory().R), account, since)},
		{"behavior", behaviourHistory()},
		{"episodes", NewDigest(IndexReport(episodeHistory().R), account, since)},
	} {
		t.Run(c.name, func(t *testing.T) {
			testutil.Golden(t, "testdata/"+c.name+".golden", c.d.Text())
		})
	}
}

// The same text as an over-budget digest renders it: each run of ordinary
// prompts collapsed into one summary line.
func TestASummarizedDigestIsTheBytesInTestdata(t *testing.T) {
	d := NewDigest(IndexReport(summaryHistory().R), account, since)
	text, c := d.renderer().render(nil, style{prompt: digestPrompt, reply: digestReply, notable: notable(d.Sessions)})
	if c.PromptsSummarised == 0 || c.PromptsShown == 0 {
		t.Fatalf("nothing summarized: %+v", c)
	}
	testutil.Golden(t, "testdata/summarized.golden", text)
}
