package history

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/testutil"
)

// pairHistory is two sessions in cli-ai on day 3: one that ends with a
// compaction and a reply naming an email address, and one an hour later that
// opens with /clear.
func pairHistory() *historytest.Builder {
	h := historytest.New()
	a := h.SessionOf("claude:a", 3, historytest.Attended("cli-ai"))
	a.Prompt(0, "add the retry").Answer(1)
	a.Prompt(2, "now write it up").Compaction(2.5).Reply(3, "Done; mailed jo@example.com.")
	b := h.SessionOf("claude:b", 3, historytest.Attended("cli-ai"))
	b.Command(63, "clear").Answer(64)
	b.Prompt(65, "carry on with the retry write-up").Answer(66)
	return h
}

// widePairHistory is two sessions of n prompts each, every prompt and reply
// made of four-byte runes well past their caps.
func widePairHistory(n int) *historytest.Builder {
	h := historytest.New()
	wide := strings.Repeat("𝔵", 1000)
	for i, id := range []string{"claude:long-a", "claude:long-b"} {
		s := h.SessionOf(id, 3+i, historytest.Attended("cli-ai"))
		for j := range n {
			s.Prompt(float64(j*2), fmt.Sprintf("%d %s", j+1, wide)).Reply(float64(j*2)+1, wide)
		}
	}
	return h
}

func TestPairsJoinEachLaterSessionToOnePredecessor(t *testing.T) {
	codex := func(cwd, parent string) collected.SessionMeta {
		m := collected.SessionMeta{Source: "codex", Root: "/home/u/.codex", Cwd: cwd}
		if parent != "" {
			m.ForkedFromID = []byte(`"` + parent + `"`)
		}
		return m
	}
	for _, c := range []struct {
		name    string
		build   func(h *historytest.Builder)
		account Account
		want    []string
	}{
		{"exactly 24 hours apart", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 4, historytest.Attended("cli-ai")).Prompt(1, "b").Answer(2)
		}, account, []string{"claude:a>claude:b"}},
		{"a second past 24 hours", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 4, historytest.Attended("cli-ai")).Prompt(1+1.0/60, "b").Answer(2)
		}, account, nil},
		{"overlapping", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(5)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(2, "b").Answer(3)
		}, account, nil},
		{"starting as the other ends", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(1, "b").Answer(2)
		}, account, nil},
		{"another directory", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 3, historytest.Attended("costdev")).Prompt(5, "b").Answer(6)
		}, account, nil},
		{"no directory", func(h *historytest.Builder) {
			h.Session("claude:a", 3).Prompt(0, "a").Answer(1)
			h.Session("claude:b", 3).Prompt(5, "b").Answer(6)
		}, account, nil},
		{"another account", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, collected.SessionMeta{Source: "claude", Root: "/home/u/.claude-work", Cwd: "/work/cli-ai"}).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(5, "b").Answer(6)
		}, account, nil},
		{"the most recently ended wins", func(h *historytest.Builder) {
			h.SessionOf("claude:a1", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:a2", 3, historytest.Attended("cli-ai")).Prompt(0.5, "a").Answer(2)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(5, "b").Answer(6)
		}, account, []string{"claude:a2>claude:b"}},
		{"a tie goes to the lower session ID", func(h *historytest.Builder) {
			h.SessionOf("claude:a2", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:a1", 3, historytest.Attended("cli-ai")).Prompt(0.5, "a").Answer(1)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(5, "b").Answer(6)
		}, account, []string{"claude:a1>claude:b"}},
		{"one predecessor for two sessions", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b1", 3, historytest.Attended("cli-ai")).Prompt(10, "b").Answer(20)
			h.SessionOf("claude:b2", 3, historytest.Attended("cli-ai")).Prompt(11, "b").Answer(12)
		}, account, []string{"claude:a>claude:b1", "claude:a>claude:b2"}},
		{"an earlier session that started before the window", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 1, historytest.Attended("cli-ai")).Prompt(890, "a").Answer(891).Prompt(960, "a").Answer(961)
			h.SessionOf("claude:b", 1, historytest.Attended("cli-ai")).Prompt(970, "b").Answer(971)
		}, account, nil},
		{"an earlier session still working after a task notification", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(5).Notify(60).Answer(90)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(30, "b").Answer(31)
		}, account, nil},
		{"a later session opening on a summary", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			b := h.SessionOf("claude:b", 3, historytest.Attended("cli-ai"))
			b.Add(collected.Evidence{Role: "context_summary", Text: "This session is being continued from a previous conversation", Timestamp: b.At(4)})
			b.Prompt(5, "b").Answer(6)
		}, account, nil},
		{"a later session that copied another's records", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(5, "b").Answer(6)
			h.R.Activity.Sessions[1].SharesRecords = true
		}, account, nil},
		{"a later session spread over two files", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(5, "b").Answer(6)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(8, "c").Answer(9)
		}, account, nil},
		{"an earlier session with records after the window", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(5, "b").Answer(6)
			h.R.Activity.Sessions[0].EndsAfterWindow = true
		}, account, nil},
		{"a later session with records after the window", func(h *historytest.Builder) {
			h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
			h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(5, "b").Answer(6)
			h.R.Activity.Sessions[1].EndsAfterWindow = true
		}, account, []string{"claude:a>claude:b"}},
		{"a fresh Codex session", func(h *historytest.Builder) {
			h.SessionOf("codex:a", 3, codex("/work/cli-ai", "")).Prompt(0, "a").Answer(1)
			h.SessionOf("codex:b", 3, codex("/work/cli-ai", "")).Prompt(5, "b").Answer(6)
		}, AccountOf(codex("", "")), []string{"codex:a>codex:b"}},
		{"a Codex fork whose parent is not in history", func(h *historytest.Builder) {
			h.SessionOf("codex:a", 3, codex("/work/cli-ai", "")).Prompt(0, "a").Answer(1)
			h.SessionOf("codex:b", 3, codex("/work/cli-ai", "gone")).Prompt(5, "b").Answer(6)
		}, AccountOf(codex("", "")), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := historytest.New()
			c.build(h)
			got := []string{}
			for _, p := range NewDigest(IndexReport(h.R), c.account, since).Pairs() {
				got = append(got, p.Earlier.SessionID+">"+p.Later.SessionID)
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestThePairGapRunsFromTheLastTurnsEndToTheFirstPrompt(t *testing.T) {
	h := historytest.New()
	h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
	h.SessionOf("claude:b", 4, historytest.Attended("cli-ai")).Prompt(1, "b").Answer(2).Prompt(3, "c").Answer(4)
	d := NewDigest(IndexReport(h.R), account, since)
	pairs := d.Pairs()
	if len(pairs) != 1 {
		t.Fatalf("%d pairs", len(pairs))
	}
	p := d.PairPacket(pairs[0].Earlier, pairs[0].Later)
	if want := "gap 24h0m: earlier session ended 2026-10-03 09:01, later session started 2026-10-04 09:01\n"; !strings.Contains(p.Text, want) {
		t.Fatalf("no %q in\n%s", want, p.Text)
	}
}

func TestPacketsAreTheBytesInTestdata(t *testing.T) {
	d := NewDigest(IndexReport(pairHistory().R), account, since)
	testutil.Golden(t, "testdata/session_packet.golden", d.SessionPacket(d.Sessions[0]).Text)
	testutil.Golden(t, "testdata/pair_packet.golden", d.PairPacket(d.Sessions[0], d.Sessions[1]).Text)
}

func TestASmallPairShowsBothSidesInFullWithBoundaryFlags(t *testing.T) {
	d := NewDigest(IndexReport(pairHistory().R), account, since)
	p := d.PairPacket(d.Sessions[0], d.Sessions[1])
	for _, want := range []string{"gap 1h0m", "[compaction]", "[invokes clear]", "[EMAIL]"} {
		if !strings.Contains(p.Text, want) {
			t.Errorf("no %q in\n%s", want, p.Text)
		}
	}
	if strings.Contains(p.Text, "jo@example.com") {
		t.Error("the email address was not redacted")
	}
	if c := p.Coverage; c.Prompts != 4 || c.Shown != 4 || c.Omitted != 0 {
		t.Fatalf("%+v", c)
	}
	for label, turn := range map[string]*Turn{"E2": d.Sessions[0].Turns[1], "L1": d.Sessions[1].Turns[0]} {
		if p.Refs[label] != turn.Parsed.Prompt.ID {
			t.Errorf("%s resolves to %q, want %q", label, p.Refs[label], turn.Parsed.Prompt.ID)
		}
	}
}

func TestPairSidesFitTheirCapOutwardFromTheSeam(t *testing.T) {
	d := NewDigest(IndexReport(widePairHistory(60).R), account, since)
	earlier, later := d.Sessions[0], d.Sessions[1]
	p := d.PairPacket(earlier, later)
	heading, rest, _ := strings.Cut(p.Text, "\n## Earlier session")
	before, after, _ := strings.Cut(rest, "\n## Later session")
	if n := len("\n## Earlier session") + len(before); n > pairSideMaxBytes {
		t.Errorf("earlier side is %d bytes", n)
	}
	if n := len(heading) + len("\n## Later session") + len(after); n > pairSideMaxBytes {
		t.Errorf("later side with the heading is %d bytes", n)
	}
	c := p.Coverage
	if c.Shown == 0 || c.Omitted == 0 || c.Shown+c.Omitted != 120 {
		t.Fatalf("%+v", c)
	}
	if p.Refs["E60"] != earlier.Turns[59].Parsed.Prompt.ID || p.Refs["L1"] != later.Turns[0].Parsed.Prompt.ID {
		t.Fatalf("the turns at the seam are missing: %v", p.Refs)
	}
	if _, ok := p.Refs["E1"]; ok {
		t.Error("the earliest prompt fit before the ones nearer the seam")
	}
	if !strings.Contains(before, "(E1-E") || !strings.Contains(after, "-L60: ") {
		t.Errorf("no left-out lines:\n%s", p.Text)
	}
}

func TestASeamTurnWithThousandsOfFlagsStillFitsItsSide(t *testing.T) {
	h := historytest.New()
	a := h.SessionOf("claude:a", 3, historytest.Attended("cli-ai"))
	a.Prompt(0, "warm up").Answer(1).Prompt(2, "run every check")
	wide := strings.Repeat("𝔵", 80)
	for i := range 2000 {
		a.Add(collected.Evidence{Role: "tool_call", Text: "Skill {}", Invocation: fmt.Sprintf("%d%s", i, wide), Timestamp: a.At(2.5)})
	}
	a.Answer(3)
	h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(10, "carry on").Answer(11)
	d := NewDigest(IndexReport(h.R), account, since)
	p := d.PairPacket(d.Sessions[0], d.Sessions[1])
	_, rest, _ := strings.Cut(p.Text, "\n## Earlier session")
	before, _, _ := strings.Cut(rest, "\n## Later session")
	if n := len("\n## Earlier session") + len(before); n > pairSideMaxBytes {
		t.Fatalf("earlier side is %d bytes", n)
	}
	if p.Refs["E2"] != d.Sessions[0].Turns[1].Parsed.Prompt.ID {
		t.Fatalf("the seam turn was left out: %v\n%s", p.Refs, p.Text)
	}
	if !strings.Contains(before, fmt.Sprintf("[%d more]", 2000-pairMaxFlags)) {
		t.Errorf("no count of the flags left out:\n%s", before)
	}
}

func TestASessionPacketFitsItsCap(t *testing.T) {
	for _, n := range []int{2, 60, 400} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			d := NewDigest(IndexReport(widePairHistory(n).R), account, since)
			p := d.SessionPacket(d.Sessions[0])
			c := p.Coverage
			if len(p.Text) > sessionPacketMaxBytes || c.Bytes != len(p.Text) {
				t.Fatalf("%d bytes, coverage says %d", len(p.Text), c.Bytes)
			}
			if c.Shown+c.Summarized+c.Omitted != n {
				t.Fatalf("%+v", c)
			}
			if n == 2 && (c.Shown != 2 || c.Shortened) {
				t.Fatalf("a short session is not shown in full: %+v", c)
			}
			if n == 400 && c.Omitted == 0 {
				t.Fatalf("nothing left out of 400 prompts: %+v", c)
			}
			for label, id := range p.Refs {
				if turn, ok := d.Turn(id); !ok || promptLabel(turn) != label {
					t.Errorf("%s resolves to %q", label, id)
				}
			}
		})
	}
}

func TestAnOmittedLineNamesTheRunLeftOut(t *testing.T) {
	for _, c := range []struct {
		taken   int
		fromEnd bool
		want    string
	}{
		{10, true, ""},
		{7, true, "(E1-E3: 3 prompts left out for size)\n"},
		{9, false, "(E10: 1 prompt left out for size)\n"},
		{0, true, "(E1-E10: 10 prompts left out for size)\n"},
		{4, false, "(E5-E10: 6 prompts left out for size)\n"},
	} {
		if got := omittedLine("E", c.taken, 10, c.fromEnd); got != c.want {
			t.Errorf("%d from end %v: %q, want %q", c.taken, c.fromEnd, got, c.want)
		}
	}
}

func TestASessionPacketCitesOnlyPromptsOnTheirOwnLine(t *testing.T) {
	d := NewDigest(IndexReport(summaryHistory().R), account, since)
	s := d.Sessions[0]
	st := style{prompt: digestPrompt, reply: digestReply, notable: notable([]*Session{s})}
	p := (&renderer{d: d, cleaned: map[cleanKey]string{}}).sessionPacket(s, nil, st)
	if p.Coverage.Summarized == 0 {
		t.Fatalf("nothing summarized: %+v", p.Coverage)
	}
	if len(p.Refs) != p.Coverage.Shown {
		t.Fatalf("%d refs for %d prompts on their own line", len(p.Refs), p.Coverage.Shown)
	}
	for label := range p.Refs {
		if !strings.Contains(p.Text, "- "+label+" ") {
			t.Errorf("%s resolves but has no line of its own", label)
		}
	}
}

func TestAnUnpricedSessionPacketKeepsItsLatestPrompts(t *testing.T) {
	h := historytest.New()
	s := h.SessionOf("claude:u", 3, historytest.Attended("cli-ai"))
	wide := strings.Repeat("𝔵", 1000)
	for j := range 400 {
		s.Prompt(float64(j*2), fmt.Sprintf("%d %s", j+1, wide)).Call(float64(j*2)+0.5, false).Add(collected.Evidence{Role: "assistant", Text: "ok", Timestamp: s.At(float64(j*2) + 1)})
	}
	d := NewDigest(IndexReport(h.R), account, since)
	p := d.SessionPacket(d.Sessions[0])
	if p.Coverage.Omitted == 0 {
		t.Fatalf("nothing left out: %+v", p.Coverage)
	}
	if _, ok := p.Refs["p400"]; !ok {
		t.Fatal("the last prompt was left out")
	}
}

func TestASessionCollectionCutShortIsNeverPaired(t *testing.T) {
	for _, cut := range []int{0, 1} {
		h := historytest.New()
		h.SessionOf("claude:a", 3, historytest.Attended("cli-ai")).Prompt(0, "a").Answer(1)
		h.SessionOf("claude:b", 3, historytest.Attended("cli-ai")).Prompt(5, "b").Answer(6)
		h.R.Activity.Sessions[cut].StartsBeforeWindow = true
		if got := NewDigest(IndexReport(h.R), account, since).Pairs(); len(got) != 0 {
			t.Errorf("session %d cut short: %d pairs", cut, len(got))
		}
	}
}
