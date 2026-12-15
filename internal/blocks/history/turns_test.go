package history

import (
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
)

func TestTurnsEndAtTheNextPromptOrNotification(t *testing.T) {
	h := historytest.New()
	h.Session("claude:s", 1).
		Prompt(0, "run the tests in the background").
		Tool(0.5, "Bash go test").
		Answer(1).
		Prompt(3, "still going?").
		Answer(3.5).
		Notify(10).
		Answer(10.5).
		Prompt(20, "great, commit it").
		Answer(29)
	turns := IndexReport(h.R).turns["claude:s"]
	if len(turns) != 3 {
		t.Fatalf("turns %d", len(turns))
	}
	if w := turns[0].Wait(); w != time.Minute {
		t.Fatalf("first wait %v", w)
	}
	// Two calls before the second prompt; the notification's own answer is
	// in no turn.
	if len(turns[0].Usage) != 2 || len(turns[1].Usage) != 1 || turns[1].SpendHighUSD.String() != "0.1" || !turns[1].Priced {
		t.Fatalf("calls %d %d spend %s", len(turns[0].Usage), len(turns[1].Usage), turns[1].SpendHighUSD)
	}
	// A nine minute answer counts as maxWait.
	if turns[2].Wait() != MaxWait {
		t.Fatalf("last turn %v", turns[2].Wait())
	}
}

func TestUnpricedCallsMakeATurnsSpendUnknown(t *testing.T) {
	h := historytest.New()
	h.Session("claude:s", 1).Prompt(0, "hi").Answer(1).Call(1.5, false)
	if turns := IndexReport(h.R).turns["claude:s"]; turns[0].Priced {
		t.Fatal("a turn with an unpriced call has no spend figure")
	}
}

func TestSessionsNobodyAttendedHaveNoTurns(t *testing.T) {
	for name, meta := range map[string]collected.SessionMeta{
		"an SDK session": {Source: "claude", Entrypoint: []byte(`"sdk-cli"`)},
		"codex exec":     {Source: "codex", Originator: []byte(`"codex_exec"`)},
	} {
		h := historytest.New()
		h.SessionOf(meta.Source+":s", 1, meta).Prompt(0, "triage").Answer(1)
		if len(IndexReport(h.R).turns) != 0 {
			t.Errorf("%s has turns", name)
		}
	}
}

func TestCodexTurnsMatchCallsByTurnIDAndSteeringJoinsTheTurn(t *testing.T) {
	h := historytest.New()
	h.SessionOf("codex:c", 1, collected.SessionMeta{Source: "codex"}).
		CodexPrompt(0, "fix it", "t1").
		CodexPrompt(1, "and the docs", "t1").
		TurnCall(2, "t1").
		Call(2.5, true).
		CodexPrompt(4, "now the tests", "t2").
		TurnCall(4.5, "t2").
		// A t1 call logged late is still t1's, not the running turn's.
		TurnCall(5, "t1")
	turns := IndexReport(h.R).turns["codex:c"]
	if len(turns) != 2 || len(turns[0].Usage) != 2 || len(turns[0].Events) != 2 || turns[0].Wait() != time.Minute {
		t.Fatalf("first turn %+v", turns)
	}
	if len(turns[1].Usage) != 1 {
		t.Fatalf("second turn %+v", turns[1].Usage)
	}
}

func TestAForkedCodexSessionsReplayedPromptsStartNoTurn(t *testing.T) {
	h := historytest.New()
	h.SessionOf("codex:child", 1, collected.SessionMeta{Source: "codex", ForkedFromID: []byte(`"parent"`)}).
		CodexPrompt(0, "the parent's first prompt", "p1").
		CodexPrompt(0, "the parent's second prompt", "p2").
		CodexPrompt(0.1, "the child's task", "c1").
		TurnCall(1, "c1").TurnCall(2, "c1")
	turns := IndexReport(h.R).turns["codex:child"]
	if len(turns) != 1 || turns[0].Prompt.Text != "the child's task" || len(turns[0].Usage) != 2 {
		t.Fatalf("turns %+v", turns)
	}
}

func TestMixedAttributionNeverCountsACallTwice(t *testing.T) {
	h := historytest.New()
	b := h.SessionOf("codex:m", 1, collected.SessionMeta{Source: "codex"})
	b.Prompt(0, "no turn ID").Call(1, true)
	b.CodexPrompt(2, "with one", "t9").TurnCall(3, "t9").Call(3.5, true)
	turns := IndexReport(h.R).turns["codex:m"]
	if len(turns) != 2 || len(turns[0].Usage) != 1 || len(turns[1].Usage) != 1 {
		t.Fatalf("turns %+v %+v", turns[0].Usage, turns[1].Usage)
	}
}

func TestCallsAreInTimeOrderAndATurnWithoutAnAnswerWaitsNothing(t *testing.T) {
	h := historytest.New()
	h.Session("claude:s", 1).Prompt(0, "first").Call(3, true).Call(1, true).Call(2, true).Prompt(5, "unanswered")
	turns := IndexReport(h.R).turns["claude:s"]
	u := turns[0].Usage
	if len(u) != 3 || !u[0].Timestamp.Before(u[1].Timestamp) || !u[1].Timestamp.Before(u[2].Timestamp) || turns[1].Wait() != 0 {
		t.Fatalf("turns %+v", turns)
	}
}

func TestNestedCodexSubagentsCallsGoToTheAttendedSessionsTurn(t *testing.T) {
	h := historytest.New()
	h.SessionOf("codex:p", 1, collected.SessionMeta{Source: "codex"}).Prompt(0, "go").Answer(10)
	spawned := func(parent string) []byte {
		return []byte(`{"subagent":{"thread_spawn":{"parent_thread_id":"` + parent + `"}}}`)
	}
	h.SessionOf("codex:a", 1, collected.SessionMeta{Source: "codex", Subagent: true, Origin: spawned("p")}).Call(1, true)
	h.SessionOf("codex:b", 1, collected.SessionMeta{Source: "codex", Subagent: true, Origin: spawned("a")}).Call(2, true)
	if turn := IndexReport(h.R).turns["codex:p"][0]; len(turn.Sub) != 2 || turn.SpendHighUSD.String() != "0.3" {
		t.Fatalf("sub %d spend %s", len(turn.Sub), turn.SpendHighUSD)
	}
}

func TestASubagentsCallsGoToTheTurnThatRanIt(t *testing.T) {
	h := historytest.New()
	h.Session("claude:p", 1).Prompt(0, "research this").Tool(0.5, "Agent {}").Answer(6).Notify(7).Prompt(10, "thanks").Answer(11)
	h.SessionOf("claude:p:agent-1", 1, collected.SessionMeta{Source: "claude", Subagent: true}).
		Prompt(1, "the task").CallOf(2, true, "claude-sonnet-5-5", "0.30").CallOf(3, false, "claude-sonnet-5-5", "").
		// A call after the notification and before the next prompt is in no turn.
		Call(8, true)
	turns := IndexReport(h.R).turns
	if _, ok := turns["claude:p:agent-1"]; ok {
		t.Fatal("a subagent has no turns of its own")
	}
	first := turns["claude:p"][0]
	if len(first.Sub) != 2 || len(first.Calls()) != 4 || first.Priced || len(turns["claude:p"][1].Sub) != 0 {
		t.Fatalf("first turn sub %d calls %d priced %v", len(first.Sub), len(first.Calls()), first.Priced)
	}
}

func TestSyntheticErrorRecordsAreNotCalls(t *testing.T) {
	h := historytest.New()
	b := h.Session("claude:s", 1).Prompt(0, "hi").Answer(1)
	zero := int64(0)
	h.R.Usage = append(h.R.Usage, collected.Usage{ID: "syn", SessionID: "claude:s", Model: "<synthetic>", Timestamp: b.At(2), Tokens: collected.Tokens{TotalTokens: &zero}})
	if turn := IndexReport(h.R).turns["claude:s"][0]; len(turn.Usage) != 1 || !turn.Priced {
		t.Fatalf("turn %+v", turn)
	}
}
