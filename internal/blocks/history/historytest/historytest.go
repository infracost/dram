package historytest

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
	"github.com/shopspring/decimal"
)

// Builder is a synthetic report built one session at a time. Times are
// minutes after 09:00 on the session's day of October 2026; every model
// call costs $0.10 unless it is given another price or marked unpriced.
type Builder struct {
	R *collected.Report
	n int
}

func New() *Builder {
	return &Builder{R: &collected.Report{Activity: &collected.Activity{
		Window:  collected.Window{Start: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)},
		APICost: &collected.APICost{},
	}}}
}

// SessionBuilder adds one session's records.
type SessionBuilder struct {
	h   *Builder
	i   int
	ids []string
	day int
}

// Session starts an attended Claude Code Session under ~/.claude on day.
func (h *Builder) Session(id string, day int) *SessionBuilder {
	return h.SessionOf(id, day, collected.SessionMeta{Source: "claude", Root: "/home/u/.claude"})
}

func (h *Builder) SessionOf(id string, day int, meta collected.SessionMeta) *SessionBuilder {
	meta.SessionID = id
	h.R.Activity.Sessions = append(h.R.Activity.Sessions, collected.Session{Meta: meta})
	return &SessionBuilder{h: h, i: len(h.R.Activity.Sessions) - 1, day: day}
}

func (b *SessionBuilder) Meta() collected.SessionMeta { return b.h.R.Activity.Sessions[b.i].Meta }

func (b *SessionBuilder) At(minute float64) time.Time {
	return time.Date(2026, 10, b.day, 9, 0, 0, 0, time.UTC).Add(time.Duration(minute * float64(time.Minute)))
}

func (b *SessionBuilder) Add(e collected.Evidence) *SessionBuilder {
	b.h.n++
	e.ID = fmt.Sprintf("%s:e%d", b.Meta().SessionID, b.h.n)
	b.h.R.Evidence = append(b.h.R.Evidence, e)
	b.ids = append(b.ids, e.ID)
	b.h.R.Activity.Sessions[b.i].WorkRecords = []collected.WorkRecord{{EvidenceIDs: b.ids}}
	return b
}

func (b *SessionBuilder) Prompt(minute float64, text string) *SessionBuilder {
	return b.Add(collected.Evidence{Role: "user", Prompt: true, Text: text, Timestamp: b.At(minute)})
}

// Command is a typed slash Command.
func (b *SessionBuilder) Command(minute float64, name string) *SessionBuilder {
	return b.Add(collected.Evidence{Role: "user", Prompt: true, Text: "<command-message>" + name + "</command-message>", Timestamp: b.At(minute), Invocation: name})
}

// Reply is an assistant Reply with this text and one priced model call.
func (b *SessionBuilder) Reply(minute float64, text string) *SessionBuilder {
	b.Call(minute, true)
	return b.Add(collected.Evidence{Role: "assistant", Text: text, Timestamp: b.At(minute)})
}

// Result is a tool's Result for call; failed marks an error, declined a
// call the person declined at a permission prompt.
func (b *SessionBuilder) Result(minute float64, call string, failed, declined bool) *SessionBuilder {
	return b.Add(collected.Evidence{Role: "tool_result", Text: sessions.ToolCallPrefix + call + sessions.ToolResultPrefix + "out", Timestamp: b.At(minute), ToolError: failed || declined, Rejected: declined})
}

// Compaction records that the context was compacted.
func (b *SessionBuilder) Compaction(minute float64) *SessionBuilder {
	return b.Add(collected.Evidence{Role: "context_event", Text: "context", Timestamp: b.At(minute), ContextSignal: &collected.ContextSignal{Kind: collected.Compaction}})
}

// Tokens sets the input Tokens of the call added last.
func (b *SessionBuilder) Tokens(n int64) *SessionBuilder {
	b.h.R.Usage[len(b.h.R.Usage)-1].Tokens.InputTokens = &n
	return b
}

// Answer is an assistant reply with one priced model call.
func (b *SessionBuilder) Answer(minute float64) *SessionBuilder {
	b.Call(minute, true)
	return b.Add(collected.Evidence{Role: "assistant", Text: "ok", Timestamp: b.At(minute)})
}

// Tool is a Tool call with one priced model call.
func (b *SessionBuilder) Tool(minute float64, text string) *SessionBuilder {
	b.Call(minute, true)
	return b.Add(collected.Evidence{Role: "tool_call", Text: text, Timestamp: b.At(minute)})
}

func (b *SessionBuilder) Notify(minute float64) *SessionBuilder {
	return b.Add(collected.Evidence{Role: "user", Text: "<task-notification>", Timestamp: b.At(minute), Task: &collected.TaskNotice{Status: "completed"}})
}

func (b *SessionBuilder) Call(minute float64, priced bool) *SessionBuilder {
	return b.CallOf(minute, priced, "claude-opus-5-5", "0.10")
}

// TurnCall adds one priced Codex call in agent turn id.
func (b *SessionBuilder) TurnCall(minute float64, id string) *SessionBuilder {
	b.Call(minute, true)
	b.h.R.Usage[len(b.h.R.Usage)-1].Turn = []byte(`"` + id + `"`)
	return b
}

// CodexPrompt is a Codex prompt in agent turn id.
func (b *SessionBuilder) CodexPrompt(minute float64, text, id string) *SessionBuilder {
	return b.Add(collected.Evidence{Role: "user", Prompt: true, Text: text, Timestamp: b.At(minute), Turn: []byte(`"` + id + `"`)})
}

// CallOf adds one model call on model costing usd.
func (b *SessionBuilder) CallOf(minute float64, priced bool, model, usd string) *SessionBuilder {
	b.h.n++
	meta := b.Meta()
	id := fmt.Sprintf("%s:u%d", meta.SessionID, b.h.n)
	in := int64(1000)
	b.h.R.Usage = append(b.h.R.Usage, collected.Usage{ID: id, SessionID: meta.SessionID, Source: meta.Source, Model: model, Timestamp: b.At(minute), Native: json.RawMessage(`{}`), Tokens: collected.Tokens{InputTokens: &in, TotalTokens: &in}})
	row := collected.CostRow{UsageID: id, Model: model, Status: "unpriced", Reason: "no rate"}
	if priced {
		v := decimal.RequireFromString(usd)
		row = collected.CostRow{UsageID: id, Model: model, Status: collected.CostEstimated, HighUSD: &v, LowUSD: &v}
	}
	b.h.R.Activity.APICost.Rows = append(b.h.R.Activity.APICost.Rows, row)
	return b
}

func USD(s string) decimal.Decimal { return decimal.RequireFromString(s) }
func Attended(project string) collected.SessionMeta {
	return collected.SessionMeta{Source: "claude", Root: "/home/u/.claude", Cwd: "/work/" + project}
}

func Job(project string) collected.SessionMeta {
	return collected.SessionMeta{Source: "claude", Root: "/home/u/.claude", Entrypoint: []byte(`"sdk-cli"`), Cwd: "/work/" + project}
}

// DigestHistory is one working session in cli-ai, a subagent it ran, two
// runs of a nightly job with a subagent of their own, and sessions the
// digest leaves out.
func DigestHistory() *Builder {
	h := New()
	s := h.SessionOf("claude:s1", 3, Attended("cli-ai"))
	s.Command(0, "review").
		Tool(0.2, `Bash {"command":"gh pr view 12 --json state"}`).Tokens(120_000).
		Result(0.3, `Bash {"command":"gh pr view 12 --json state"}`, true, false).
		Tool(0.4, `Bash {"command":"rm -rf build"}`).
		Result(0.5, `Bash {"command":"rm -rf build"}`, false, true).
		Reply(1, "Two findings: the lock and jo@example.com's retry.")
	s.Prompt(2, "fix both").
		Tool(2.2, `Edit {"file_path":"a.go"}`).Tokens(160_000).
		Compaction(2.4).
		Tool(2.6, `Artifact {"file_path":"/tmp/x.html"}`).
		Answer(3)
	s.Notify(4)
	s.Prompt(20, "and the other one").CallOf(20.5, true, "claude-sonnet-5-5", "0.02").Answer(21)
	h.SessionOf("claude:s1:agent-1", 3, collected.SessionMeta{Source: "claude", Subagent: true}).CallOf(2.5, true, "claude-haiku-5-5", "0.30")
	for i, day := range []int{4, 5} {
		id := "claude:job" + string(rune('a'+i))
		j := h.SessionOf(id, day, Job("costdev"))
		j.Prompt(0, "Refresh   the catalog").CallOf(1, true, "claude-opus-5-5", "1.00")
		h.SessionOf(id+":agent", day, collected.SessionMeta{Source: "claude", Subagent: true}).CallOf(2, true, "claude-haiku-5-5", "0.05")
	}
	h.Session("claude:old", 1).Prompt(0, "before the window").Answer(1)
	h.SessionOf("claude:w1", 3, collected.SessionMeta{Source: "claude", Root: "/home/u/.claude-work"}).Prompt(0, "another account").Answer(1)
	return h
}

// BehaviourHistory is three sessions in cli-ai that each cd into a directory
// before running tests, pipe a script to python and answer "ok", plus 40
// sessions a script started only to run /usage.
func BehaviourHistory() *Builder {
	h := New()
	for i := range 3 {
		s := h.SessionOf(fmt.Sprintf("claude:s%d", i), 18+i, Attended("cli-ai"))
		s.Prompt(0, "run the tests").
			Tool(0.5, `Bash {"command":"cd internal && go test ./..."}`).
			Tool(0.7, `Bash {"command":"python3 - <<'EOF'\nprint(1)\nEOF"}`).Answer(1).
			Prompt(2, "ok").Answer(3)
	}
	h.R.Activity.CommandOnly = []collected.CommandOnly{
		// 10 of these sessions were before the window, the day before it starts.
		{Command: "/usage", Source: "claude", Root: "/home/u/.claude", Cwd: "/work/cli-ai", Sessions: 50, Last: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC), Days: map[string]int{"2026-10-16": 10, "2026-10-29": 15, "2026-10-30": 25}},
		{Command: "/usage", Source: "claude", Root: "/home/u/.claude", Cwd: "/work/old", Sessions: 9, Last: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC), Days: map[string]int{"2026-10-02": 9}},
	}
	return h
}

// TimedCalls adds 40 prompts, each one call whose time is 2s, plus 0.2s per
// 1k tokens sent uncached and 0.01s per 1k read from the cache.
func TimedCalls(h *Builder) {
	for i := range 40 {
		uncached, cached := int64(1000*(i%8)), int64(20_000*(i%5))
		secs := 2 + 0.2*float64(uncached)/1000 + 0.01*float64(cached)/1000
		s := h.SessionOf(fmt.Sprintf("claude:s%d", i), 18+i%10, Attended("cli-ai"))
		s.Prompt(0, "go").Answer(secs / 60)
		u := &h.R.Usage[len(h.R.Usage)-1]
		in := uncached + cached
		u.Tokens.InputTokens, u.Tokens.CachedInputTokens = &in, &cached
	}
}

// CostHistory is four sessions in cli-ai, each running /explain on Opus without
// changing files, then coming back to a 300k context the cache had dropped.
func CostHistory() *Builder {
	h := New()
	h.R.Activity.CacheRebuilds = &collected.CacheRebuilds{}
	read := USD("5")
	h.R.Activity.APICost.Models = map[string]collected.ModelCost{"claude / claude-opus-5-5": {Model: "claude-opus-5-5", Rate: &collected.Rate{USDPerMillion: collected.TokenPrices{CacheRead: &read}}}}
	extra := USD("0.40")
	for i := range 4 {
		s := h.SessionOf("claude:s"+string(rune('a'+i)), 18+i, Attended("cli-ai"))
		s.Command(0, "explain").Answer(1).Answer(2)
		s.Prompt(60, "carry on").Answer(61).Tokens(300_000)
		last := h.R.Usage[len(h.R.Usage)-1]
		h.R.Activity.CacheRebuilds.Rebuilds = append(h.R.Activity.CacheRebuilds.Rebuilds, collected.CacheRebuild{UsageID: last.ID, SessionID: last.SessionID, Cause: collected.RebuildIdle, IdleMinutes: 58, ExtraUSD: &extra})
	}
	return h
}
