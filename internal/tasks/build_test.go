package tasks

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/testutil"
	"github.com/shopspring/decimal"
)

type testSession struct {
	id, cwd, entrypoint, originator string
	source, version, agentSessionID string
	origin                          json.RawMessage
	branches                        []string
	events                          []collected.Evidence
	subagent                        bool
	tokens                          collected.Tokens
}

func ev(id, role, at, text string, tags ...string) collected.Evidence {
	return collected.Evidence{ID: id, Role: role, Timestamp: testutil.At(at), Text: text, Tags: tags}
}

func raw(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	b, _ := json.Marshal(s)
	return b
}

func buildReport(sessions ...testSession) *collected.Report {
	r := &collected.Report{Activity: &collected.Activity{}}
	for _, s := range sessions {
		ids := []string{}
		for _, e := range s.events {
			r.Evidence = append(r.Evidence, e)
			ids = append(ids, e.ID)
		}
		source, sid := s.source, s.agentSessionID
		if source == "" {
			source = "claude"
		}
		if sid == "" {
			sid = s.id
		}
		meta := collected.SessionMeta{SessionID: s.id, SourceSessionID: sid, Source: source, Cwd: s.cwd, GitBranches: s.branches, Entrypoint: raw(s.entrypoint), Originator: raw(s.originator), Origin: s.origin, Subagent: s.subagent}
		r.Activity.Sessions = append(r.Activity.Sessions, collected.Session{Meta: meta, Tokens: s.tokens, WorkRecords: []collected.WorkRecord{{EvidenceIDs: ids}}})
	}
	return r
}

func bySession(ts *collected.Tasks) map[string]collected.Task {
	out := map[string]collected.Task{}
	for _, t := range ts.Tasks {
		for _, s := range t.Sessions {
			out[s.SessionID] = t
		}
	}
	return out
}

func TestScheduledRunsOnDifferentDaysAreSeparateTasks(t *testing.T) {
	r := buildReport(
		testSession{id: "user", cwd: "/r/a", entrypoint: "cli", events: []collected.Evidence{ev("u1", "user", "2026-09-10T09:00:00Z", "Add the export retry")}},
		testSession{id: "print", cwd: "/r/a", entrypoint: "sdk-cli", events: []collected.Evidence{ev("p1", "user", "2026-09-10T11:00:00Z", "Summarize yesterday's commits for standup")}},
		testSession{id: "exec", cwd: "/r/a", originator: "codex_exec", events: []collected.Evidence{ev("e1", "user", "2026-09-10T12:00:00Z", "List the flaky tests in this repository")}},
		testSession{id: "cron1", cwd: "/r/a", entrypoint: "sdk-cli", events: []collected.Evidence{ev("c1", "user", "2026-09-10T06:00:00Z", "Triage new issues and label them by area")}},
		testSession{id: "cron2", cwd: "/r/a", entrypoint: "sdk-cli", events: []collected.Evidence{ev("c2", "user", "2026-09-11T06:00:00Z", "Triage new issues and label them by area")}},
	)
	ts := Build(r, Options{SelfCallsExcluded: 2})
	got := bySession(ts)
	if ts.SelfCallsExcluded != 2 {
		t.Fatalf("self calls = %d", ts.SelfCallsExcluded)
	}
	if got["cron1"].ID == got["cron2"].ID {
		t.Fatal("scheduled runs on different days are separate tasks")
	}
	for _, task := range ts.Tasks {
		if task.Title == "" {
			t.Fatalf("task without title: %+v", task)
		}
	}
}

func TestTaskMetrics(t *testing.T) {
	fraction := func(f float64) *collected.Evidence {
		e := ev("ctx"+time.Duration(f*1000).String(), "context_event", "2026-09-10T09:05:00Z", "")
		e.ContextSignal = &collected.ContextSignal{Kind: "context_sample", Fraction: &f}
		return &e
	}
	compaction := ev("cmp", "context_event", "2026-09-10T09:06:00Z", "")
	compaction.ContextSignal = &collected.ContextSignal{Kind: "compaction"}
	r := buildReport(
		testSession{id: "a", cwd: "/r/a", branches: []string{"feature/x"}, events: []collected.Evidence{
			ev("a1", "user", "2026-09-10T09:00:00Z", "Add the limit option to the parser"),
			*fraction(0.42), compaction,
			ev("a2", "user", "2026-09-10T09:10:00Z", "That's wrong, the limit belongs in Options"),
			ev("a3", "user", "2026-09-10T09:20:00Z", "Good, now run the tests"),
		}},
		testSession{id: "b", cwd: "/r/a", branches: []string{"feature/x"}, events: []collected.Evidence{
			ev("b1", "user", "2026-09-11T09:00:00Z", "Add the limit option to the parser again"),
			*fraction(0.91),
			ev("b2", "user", "2026-09-11T09:10:00Z", "You forgot the docs", "correction"),
		}},
	)
	tok := func(n int64) *int64 { return &n }
	r.Activity.Sessions[0].Tokens = collected.Tokens{InputTokens: tok(100), TotalTokens: tok(120)}
	r.Activity.Sessions[1].Tokens = collected.Tokens{InputTokens: tok(50), TotalTokens: tok(70)}
	r.Usage = []collected.Usage{{ID: "u1", SessionID: "a"}, {ID: "u2", SessionID: "b"}, {ID: "u3", SessionID: "b"}}
	r.Activity.APICost = &collected.APICost{Rows: []collected.CostRow{{UsageID: "u1", Status: "estimated", LowUSD: usd("0.10"), HighUSD: usd("0.25")}, {UsageID: "u2", Status: "estimated", LowUSD: usd("0.05"), HighUSD: usd("0.5")}, {UsageID: "u3", Status: "unpriced"}}}
	ts := Build(r, Options{})
	if len(ts.Tasks) != 1 {
		t.Fatalf("want one task, got %+v", ts.Tasks)
	}
	task := ts.Tasks[0]
	if task.Signal != SignalBranch || task.Key != "feature/x" || task.Repo != "a" || len(task.Sessions) != 2 {
		t.Fatalf("grouping = %+v", task)
	}
	if task.Cost.LowUSD.String() != "0.15" || task.Cost.HighUSD.String() != "0.75" || task.Cost.UnpricedRecords != 1 {
		t.Fatalf("cost = %+v", task.Cost)
	}
	if *task.Tokens.InputTokens != 150 || *task.Tokens.TotalTokens != 190 {
		t.Fatalf("tokens = %+v", task.Tokens)
	}
	if task.Context.Compactions != 1 {
		t.Fatalf("context = %+v", task.Context)
	}
	if task.UserTurns != 5 || task.Corrections != 2 || task.Repeats != 1 {
		t.Fatalf("turns %d, corrections %d, repeats %d", task.UserTurns, task.Corrections, task.Repeats)
	}
}

func TestHeadlessRunsAsTranscriptsRecordThem(t *testing.T) {
	prompt := func(id string) []collected.Evidence {
		return []collected.Evidence{ev(id+"1", "user", "2026-09-10T09:00:00Z", "Summarize the open pull requests for "+id)}
	}
	r := buildReport(
		testSession{id: "print", cwd: "/r/a", version: "2.1.302", entrypoint: "sdk-cli", events: prompt("print")},
		testSession{id: "bare", cwd: "/r/a", version: "2.1.302", events: prompt("bare")},
		testSession{id: "tty", cwd: "/r/a", version: "2.1.302", entrypoint: "cli", events: prompt("tty")},
		testSession{id: "old", cwd: "/r/a", version: "1.0.40", events: prompt("old")},
		testSession{id: "sdk", cwd: "/r/a", version: "2.1.0", entrypoint: "sdk-ts", events: prompt("sdk")},
		testSession{id: "py", cwd: "/r/a", version: "2.1.0", entrypoint: "sdk-py", events: prompt("py")},
		testSession{id: "exec", source: "codex", cwd: "/r/a", originator: "codex_exec", origin: raw("exec"), events: prompt("exec")},
		testSession{id: "codex", source: "codex", cwd: "/r/a", originator: "codex_cli_rs", origin: raw("cli"), events: prompt("codex")},
	)
	got := map[string]bool{}
	for _, f := range facts(r) {
		got[f.session.Meta.SessionID] = f.unattended
	}
	for id, want := range map[string]bool{"print": true, "bare": false, "tty": false, "old": false, "sdk": true, "py": true, "exec": true, "codex": false} {
		if got[id] != want {
			t.Errorf("%s unattended = %v, want %v", id, got[id], want)
		}
	}
}

func TestCodexSubagentsJoinTheirParentThread(t *testing.T) {
	spawn := json.RawMessage(`{"subagent":{"thread_spawn":{"parent_thread_id":"p1","depth":1}}}`)
	r := buildReport(
		testSession{id: "codex:p1", source: "codex", agentSessionID: "p1", cwd: "/r/a", origin: raw("cli"), events: []collected.Evidence{ev("p", "user", "2026-09-23T09:00:00Z", "Write a migration plan for the router")}},
		testSession{id: "codex:k1", source: "codex", agentSessionID: "k1", cwd: "/r/a", origin: spawn, subagent: true, events: []collected.Evidence{ev("k", "user", "2026-09-23T16:00:00Z", "Review the router plan")}},
	)
	got := bySession(Build(r, Options{}))
	if got["codex:p1"].ID != got["codex:k1"].ID || got["codex:k1"].Signal != SignalSession {
		t.Fatalf("thread_spawn child not joined: %+v", got)
	}
}

func TestSubagentTokensCountOnce(t *testing.T) {
	tok := func(n int64) collected.Tokens { return collected.Tokens{InputTokens: &n, TotalTokens: &n} }
	r := buildReport(
		testSession{id: "claude:s", agentSessionID: "s", cwd: "/r/a", entrypoint: "cli", tokens: tok(100), events: []collected.Evidence{ev("a", "user", "2026-09-21T09:00:00Z", "Audit the error handling")}},
		testSession{id: "claude:s:agent-1", agentSessionID: "s", cwd: "/r/a", entrypoint: "cli", subagent: true, tokens: tok(30), events: []collected.Evidence{ev("b", "user", "2026-09-21T09:05:00Z", "Review a.go")}},
		testSession{id: "claude:s:agent-2", agentSessionID: "s", cwd: "/r/a", entrypoint: "cli", subagent: true, tokens: tok(20), events: []collected.Evidence{ev("c", "user", "2026-09-21T09:06:00Z", "Review b.go")}},
	)
	ts := Build(r, Options{})
	if len(ts.Tasks) != 1 || *ts.Tasks[0].Tokens.TotalTokens != 150 || *ts.Tasks[0].Tokens.InputTokens != 150 {
		t.Fatalf("tokens = %+v", ts.Tasks)
	}
}

func usd(s string) *decimal.Decimal {
	d := decimal.RequireFromString(s)
	return &d
}
