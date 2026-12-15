package history

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
)

// longHistory is 14 days of one long session a day in cli-ai, 300 prompts
// each with a long prompt and reply, and a two-hour break after prompt 150.
// In every session prompt 51 corrects the edit before it with "simpler",
// prompts 100 and 200 ask the same thing, and prompt 250 rebuilt the cache.
func longHistory() *historytest.Builder {
	h := historytest.New()
	h.R.Activity.CacheRebuilds = &collected.CacheRebuilds{}
	filler := strings.Repeat("and then look at the handler in the package and check what it does ", 8)
	for day := range 14 {
		s := h.SessionOf(fmt.Sprintf("claude:long%d", day), 3+day, historytest.Attended("cli-ai"))
		minute := 0.0
		for i := 1; i <= 300; i++ {
			if i == 151 {
				minute += 120
			}
			text := fmt.Sprintf("task %d.%d: %s", day, i, filler)
			switch i {
			case 51:
				text = "simpler"
			case 100, 200:
				text = "please rerun the integration suite and summarize the failures for the team"
			}
			s.Prompt(minute, text).
				CallOf(minute+0.5, true, "claude-opus-5-5", fmt.Sprintf("0.%02d", 1+(day*7+i*13)%90)).
				Tool(minute+1, fmt.Sprintf(`Bash {"command":"go test ./pkg%d/..."}`, i)).
				Tool(minute+1.2, `Edit {"file_path":"a.go"}`).
				Reply(minute+2, fmt.Sprintf("Done with %d.%d: %s", day, i, filler))
			if i == 250 {
				last := h.R.Usage[len(h.R.Usage)-1]
				extra := historytest.USD("0.40")
				h.R.Activity.CacheRebuilds.Rebuilds = append(h.R.Activity.CacheRebuilds.Rebuilds, collected.CacheRebuild{UsageID: last.ID, SessionID: last.SessionID, Cause: collected.RebuildIdle, IdleMinutes: 70, ExtraUSD: &extra})
			}
			minute += 3
		}
	}
	return h
}

// episodeHistory is one 60-prompt session that breaks into four episodes,
// at a two-hour gap, a compaction and a typed /clear, plus a short session.
func episodeHistory() *historytest.Builder {
	h := historytest.New()
	s := h.SessionOf("claude:master", 3, historytest.Attended("cli-ai"))
	minute := 0.0
	for i := 1; i <= 60; i++ {
		switch i {
		case 21:
			minute += 120
		case 50:
			s.Command(minute, "clear").Answer(minute + 1)
			minute += 2
			continue
		}
		s.Prompt(minute, fmt.Sprintf("prompt %d", i)).Answer(minute + 1)
		if i == 40 {
			s.Compaction(minute + 1.5)
		}
		minute += 2
	}
	short := h.SessionOf("claude:short", 4, historytest.Attended("cli-ai"))
	short.Prompt(0, "before the break").Answer(1).Prompt(180, "after the break").Answer(181)
	return h
}

func TestALongSessionSplitsIntoEpisodes(t *testing.T) {
	h := episodeHistory()
	d := NewDigest(IndexReport(h.R), account, since)
	sizes := []int{}
	for _, e := range d.Sessions[0].Episodes {
		sizes = append(sizes, len(e.Turns))
	}
	if fmt.Sprint(sizes) != "[20 20 9 11]" {
		t.Fatalf("episodes of %v prompts", sizes)
	}
	if e := d.Sessions[1].Episodes; len(e) != 1 || e[0].N != 0 {
		t.Fatalf("a short session is one episode: %+v", e)
	}
	for label, want := range map[string]string{"S1:p20": "prompt 20", "S1:p21": "prompt 21", "S1:p41": "prompt 41", "S1:p51": "prompt 51", "S2:p2": "after the break"} {
		if got, ok := d.Turn(label); !ok || got.Parsed.Prompt.Text != want {
			t.Errorf("%s names %v", label, got)
		}
	}
	text, read := d.Fitted()
	for _, want := range []string{
		"## S1 | project cli-ai | 2026-10-03 09:00 | 60 prompts |",
		"\n### S1 episode 1 | 09:00-09:39 | 20 prompts | $2 | peak context 1k\n- p1 09:00 ",
		"\n### S1 episode 2 | 11:40-12:19 | 20 prompts | $2 | peak context 1k\n- p21 11:40 ",
		"\n### S1 episode 3 | 12:20-12:37 | 9 prompts | $0.90 | peak context 1k\n- p41 12:20 ",
		"\n### S1 episode 4 | 12:38-12:59 | 11 prompts | $1 | peak context 1k\n- p50 12:38 wait 1m0s $0.10 ctx 1k [invokes clear]",
		"## S2 | project cli-ai | 2026-10-04 09:00 | 2 prompts | $0.20 | models claude-opus-5-5 | peak context 1k\n- p1 09:00 ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("digest lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "### S2") || !read.Complete() {
		t.Fatalf("read %+v:\n%s", read, text)
	}
	all := d.Episodes()
	shown := map[*Episode]bool{all[0]: true, all[1]: true}
	if got := leftOut(d.Sessions, nil, shown); got != "\n(1 cheaper session and 2 cheaper episodes left out for size)\n" {
		t.Fatalf("left out %q", got)
	}
	if got := leftOut(d.Sessions, nil, map[*Episode]bool{all[4]: true}); got != "\n(1 cheaper session left out for size)\n" {
		t.Fatalf("a split session left out whole: %q", got)
	}
	if got := leftOut(d.Sessions, map[*Session]bool{d.Sessions[0]: true}, shown); got != "\n(2 cheaper episodes left out for size)\n" {
		t.Fatalf("a session not sampled is not left out for size: %q", got)
	}
}

func TestAnOverBudgetHistoryOfLongSessionsSummarisesOrdinaryPrompts(t *testing.T) {
	d := NewDigest(IndexReport(longHistory().R), account, since)
	text, read := d.Fitted()
	if len(text) > digestMaxBytes || read.Bytes != len(text) || read.Sessions != 14 || read.SessionsShown != 14 || read.Prompts != 4200 || read.Shortened {
		t.Fatalf("%d bytes, read %+v", len(text), read)
	}
	if read.PromptsSummarised == 0 || read.PromptsShown+read.PromptsSummarised != read.Prompts || read.Complete() {
		t.Fatalf("read %+v", read)
	}
	if n := len(regexp.MustCompile(`(?m)^- p\d+-p\d+: \d+ prompts, waited \d+m, \$[\d.,]+, tools Bash ×\d+, Edit ×\d+; cmds go test ×\d+$`).FindAllString(text, -1)); n < 14*10 {
		t.Fatalf("%d summary lines:\n%s", n, text[:5000])
	}
	sessions := strings.Split(text, "\n## S")[1:]
	if len(sessions) != 14 {
		t.Fatalf("%d sessions", len(sessions))
	}
	repeat := "  > please rerun the integration suite and summarize the failures for the team\n  < Done with"
	for i, s := range sessions {
		for _, want := range []string{
			fmt.Sprintf("%d | project cli-ai | ", i+1),
			fmt.Sprintf("\n### S%d episode 2 | ", i+1),
			"\n- p50 ",
			"  > simpler\n  < Done with",
			"\n- p100 ", "\n- p200 ", repeat,
			"[cache-rebuild after 70m idle +$0.40]",
		} {
			if !strings.Contains(s, want) {
				t.Errorf("S%d lacks %q", i+1, want)
			}
		}
		if strings.Count(s, repeat) != 2 {
			t.Errorf("S%d shows the repeated prompt %d times", i+1, strings.Count(s, repeat))
		}
	}
	if got, ok := d.Turn("S3:p57"); !ok || got.Parsed.Prompt.Text != "task 2.57: "+strings.Repeat("and then look at the handler in the package and check what it does ", 8) {
		t.Fatalf("S3:p57 names %v", got)
	}
}

// TestASmallHistoryRendersAsItDidBeforeEpisodes holds the digest of a
// session too short to split to the text it had before episodes existed.
func TestASmallHistoryRendersAsItDidBeforeEpisodes(t *testing.T) {
	text, read := NewDigest(IndexReport(historytest.DigestHistory().R), account, since).Fitted()
	if text != smallDigest || !read.Complete() || read.PromptsShown != 3 || read.PromptsSummarised != 0 {
		t.Fatalf("read %+v:\n%s", read, text)
	}
}

const smallDigest = `# Account claude, 2026-10-02 to 2026-10-31

# Totals for the sessions and jobs below
- Spend by model: claude-opus-5-5 $3 (9 calls), claude-haiku-5-5 $0.40 (3 calls), claude-sonnet-5-5 $0.02 (1 calls)
- Spend by project: costdev (jobs) $2 (4 calls), cli-ai $1 (9 calls)
- Spend by request size in input tokens: under 100k $3 (11 calls), 100k-200k $0.20 (2 calls)
- Skills by spend of the prompts that ran them (their own calls and subagents'):
  - review: 1 runs, 0 changed files, $0.30 claude-opus-5-5
- Costliest sessions: S1 $1 peak 160k

# How the sessions went, counted from their structure
- 1 attended sessions, 3 prompts; 1 prompts compacted the context; 0 sessions used /clear
- Longest sessions by prompts: S1 3
- Tool calls by name: Bash ×2, Artifact ×1, Edit ×1
- Shell commands by name: gh pr ×1, rm ×1
- Shell calls that changed directory and then ran more in the same call: 0; that ran an inline script (python -, node -e, bash -c): 0
- Tool calls that failed: 1; that the person declined: 1
- Prompts of 2 words or fewer: 1; most often: fix both ×1

## S1 | project cli-ai | 2026-10-03 09:00 | 3 prompts | $1 | models claude-opus-5-5,claude-sonnet-5-5 | 1 model switches | 1 compactions | peak context 160k
- p1 09:00 wait 1m0s $0.30 ctx 120k [invokes review] [tool-error 1] [declined 1] tools[Bash ×2] cmds[gh pr ×1, rm ×1]
  > <command-message>review</command-message>
  < Two findings: the lock and [EMAIL]'s retry.
- p2 09:02 wait 1m0s $0.60 ctx 160k [compaction] [ran artifact] [changes-files] tools[Artifact ×1, Edit ×1] cmds[]
  > fix both
  < ok
  (background task finished 16m0s before this prompt)
- p3 09:20 wait 1m0s $0.12 ctx 1k [model-switch] tools[] cmds[]
  > and the other one
  < ok

# Unattended jobs, grouped by identical opening request
- J1 2 runs on 2 days | project costdev | $0.10 claude-haiku-5-5, $2 claude-opus-5-5
  > Refresh the catalog
`

func TestAnOverBudgetHistoryLeavesOutItsCheapestEpisodes(t *testing.T) {
	h := historytest.New()
	long := strings.Repeat("look at the handler again and check what it does ", 6)
	for day := range 10 {
		s := h.SessionOf(fmt.Sprintf("claude:split%d", day), 3+day, historytest.Attended("cli-ai"))
		minute := 0.0
		for i := range 300 {
			if i > 0 && i%50 == 0 {
				minute += 120
			}
			price := "0.50"
			switch {
			case day == 9:
				price = "0.001"
			case i < 50:
				price = "0.01"
			}
			s.Prompt(minute, long).CallOf(minute+1, true, "claude-opus-5-5", price)
			minute += 2
		}
	}
	text, read := NewDigest(IndexReport(h.R), account, since).Fitted()
	m := regexp.MustCompile(`\n\(1 cheaper session and (\d+) cheaper episodes left out for size\)\n$`).FindStringSubmatch(text)
	if len(text) > digestMaxBytes || m == nil {
		t.Fatalf("%d bytes, tail %q", len(text), text[max(0, len(text)-300):])
	}
	episodes, _ := strconv.Atoi(m[1])
	if read.Sessions != 10 || read.SessionsShown != 9 || !read.Shortened || read.PromptsSummarised != 0 || read.Prompts-read.PromptsShown != 50*(6+episodes) || read.Bytes != len(text) {
		t.Fatalf("read %+v, %d episodes left out", read, episodes)
	}
	if strings.Contains(text, "## S10 ") || strings.Contains(text, "### S1 episode 1 ") {
		t.Fatalf("the cheapest session and episodes are shown:\n%s", text[:3000])
	}
	for _, want := range []string{
		"\n## S1 | project cli-ai | 2026-10-03 09:00 | 300 prompts |",
		"\n### S1 episode 5 | 23:40-2026-10-04 01:18 | 50 prompts | $25 |",
		"\n### S1 episode 6 | 2026-10-04 03:20-04:58 | 50 prompts | $25 |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("digest lacks %q:\n%s", want, regexp.MustCompile(`(?m)^### S1 .*$`).FindAllString(text, -1))
		}
	}
}
