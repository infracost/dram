package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var factsEnd = stamp("2026-11-30T00:00:00Z")

func record(id, forkedFrom string, obs ...collected.Observation) sessions.Record {
	meta := collected.SessionMeta{Source: "codex", SessionID: "codex:" + id, SourceSessionID: id}
	if forkedFrom != "" {
		meta.ForkedFromID = json.RawMessage(`"` + forkedFrom + `"`)
	}
	return sessions.Record{Meta: meta, Observations: obs}
}

func loadObs(id, path, at string) collected.Observation {
	return collected.Observation{ID: id, Kind: collected.ObservedLoad, Path: path, At: stamp(at)}
}

func worktreeObs(id, value string) collected.Observation {
	return collected.Observation{ID: id, Kind: collected.ObservedWorktree, Value: value, At: stamp("2026-11-01T00:00:00Z")}
}

func TestFactsOf(t *testing.T) {
	agents := loadObs("r1", "/w/AGENTS.md", "2026-11-01T00:00:00Z")
	sameTime := loadObs("r2", "/w/CLAUDE.md", "2026-11-01T00:00:00Z")
	for _, c := range []struct {
		name   string
		parsed []sessions.Record
		want   map[string]collected.SessionFacts
	}{
		{"no observations is unknown", []sessions.Record{record("a", "")},
			map[string]collected.SessionFacts{"codex:a": {Worktree: "unknown"}}},
		{"pre-window load counts, late one does not", []sessions.Record{record("a", "",
			loadObs("r1", "/w/AGENTS.md", "2026-01-01T00:00:00Z"),
			loadObs("r2", "/w/late/AGENTS.md", "2026-12-01T00:00:00Z"),
		)}, map[string]collected.SessionFacts{"codex:a": {Worktree: "unknown", InstructionFiles: []collected.InstructionFile{{Path: "/w/AGENTS.md", Load: true}}}}},
		{"load and read of one file merge", []sessions.Record{record("a", "",
			agents, collected.Observation{ID: "r3:c1", Kind: collected.ObservedRead, Path: "/w/AGENTS.md"},
		)}, map[string]collected.SessionFacts{"codex:a": {Worktree: "unknown", InstructionFiles: []collected.InstructionFile{{Path: "/w/AGENTS.md", Load: true, Read: true}}}}},
		{"conflicting startup evidence is unknown", []sessions.Record{record("a", "", worktreeObs("e1", "yes"), worktreeObs("e2", "no"))},
			map[string]collected.SessionFacts{"codex:a": {Worktree: "unknown"}}},
		{"resumed files of one session merge", []sessions.Record{
			{Meta: collected.SessionMeta{SessionID: "claude:s", Source: "claude"}, Observations: []collected.Observation{worktreeObs("e1", "yes"), agents}},
			{Meta: collected.SessionMeta{SessionID: "claude:s", Source: "claude"}, Observations: []collected.Observation{agents}},
		}, map[string]collected.SessionFacts{"claude:s": {Worktree: "yes", InstructionFiles: []collected.InstructionFile{{Path: "/w/AGENTS.md", Load: true}}}}},
		{"a copy goes to the fork parent", []sessions.Record{
			record("child", "parent", sameTime, loadObs("r9", "/w/sub/AGENTS.md", "2026-11-01T00:00:00Z")),
			record("parent", "", sameTime),
		}, map[string]collected.SessionFacts{
			"codex:parent": {Worktree: "unknown", InstructionFiles: []collected.InstructionFile{{Path: "/w/CLAUDE.md", Load: true}}},
			"codex:child":  {Worktree: "unknown", InstructionFiles: []collected.InstructionFile{{Path: "/w/sub/AGENTS.md", Load: true}}},
		}},
		{"a copy without a parent link is left out", []sessions.Record{
			record("one", "", sameTime), record("two", "", sameTime),
		}, map[string]collected.SessionFacts{"codex:one": {Worktree: "unknown"}, "codex:two": {Worktree: "unknown"}}},
		{"a fork whose parent was not loaded proves nothing", []sessions.Record{record("child", "gone", sameTime)},
			map[string]collected.SessionFacts{"codex:child": {Worktree: "unknown"}}},
		{"a copy from an unloaded grandparent goes to nobody", []sessions.Record{
			record("a", "gone", sameTime), record("b", "a", sameTime),
		}, map[string]collected.SessionFacts{"codex:a": {Worktree: "unknown"}, "codex:b": {Worktree: "unknown"}}},
		{"a copy two forks down goes to the first session", []sessions.Record{
			record("p", "", sameTime), record("c", "p", sameTime), record("d", "c", sameTime),
		}, map[string]collected.SessionFacts{
			"codex:p": {Worktree: "unknown", InstructionFiles: []collected.InstructionFile{{Path: "/w/CLAUDE.md", Load: true}}},
			"codex:c": {Worktree: "unknown"},
			"codex:d": {Worktree: "unknown"},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, order := range [][]sessions.Record{c.parsed, reversed(c.parsed)} {
				got := map[string]collected.SessionFacts{}
				for id, f := range factsOf(order, factsEnd) {
					got[id] = *f
				}
				assert.Equal(t, c.want, got)
			}
		})
	}
}

func reversed(in []sessions.Record) []sessions.Record {
	out := slices.Clone(in)
	slices.Reverse(out)
	return out
}

// writeFactsRollout writes a Codex session that loads AGENTS.md before the
// window, works in it, and reads CLAUDE.md with a result after it ends.
func writeFactsRollout(t *testing.T, root, work string) {
	t.Helper()
	writeAgents(t, work, "x")
	rows := []M{
		{"type": "session_meta", "timestamp": "2026-08-20T00:00:00Z", "payload": M{"id": "facts", "cwd": work}},
		{"type": "response_item", "timestamp": "2026-08-20T00:00:00Z", "payload": M{"type": "message", "role": "user", "content": []any{M{"text": agentsText(work, "x")}}}},
		{"type": "response_item", "timestamp": "2026-09-10T00:00:00Z", "payload": M{"type": "message", "role": "user", "content": []any{M{"text": "Fix the parser."}}}},
		{"type": "response_item", "timestamp": "2026-09-10T00:00:01Z", "payload": M{"type": "function_call", "name": "exec_command", "call_id": "c1", "arguments": `{"cmd":"cat ` + work + `/CLAUDE.md"}`}},
		{"type": "response_item", "timestamp": "2026-10-10T00:00:00Z", "payload": M{"type": "function_call_output", "call_id": "c1", "output": "Process exited with code 0"}},
	}
	writeRows(t, filepath.Join(root, "sessions", "facts.jsonl"), time.Now(), rows...)
}

// writeAgents writes dir/AGENTS.md, with an empty Codex home so the
// machine's own file is not read.
func writeAgents(t *testing.T, dir, text string) {
	t.Helper()
	t.Setenv("CODEX_HOME", t.TempDir())
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(text), 0o600))
}

func agentsText(dir, body string) string {
	return "# AGENTS.md instructions for " + dir + "\n\n<INSTRUCTIONS>\n" + body + "\n</INSTRUCTIONS>"
}

func TestARunWithoutFindingsKeepsSessionFacts(t *testing.T) {
	w, _ := fixtureStateDir(t)
	base := filepath.Dir(w.Path)
	work := filepath.Join(base, "work")
	writeFactsRollout(t, filepath.Join(base, "history"), work)
	cfg := fixtureConfig(w)
	cfg.Start, cfg.End = stamp("2026-09-01T00:00:00Z"), stamp("2026-09-30T00:00:00Z")

	run, err := checked(t, w, cfg, nil)
	require.NoError(t, err)
	assert.Empty(t, run.Recommendations)
	want := collected.SessionFacts{Worktree: "unknown", InstructionFiles: []collected.InstructionFile{{Path: "AGENTS.md", Load: true}}}
	assert.Equal(t, want, run.SessionFacts["codex:facts"], "the pre-window load counts and the late read does not")
	assert.Equal(t, collected.SessionFacts{Worktree: "unknown"}, run.SessionFacts["codex:workflow-fixture"])

	warm, err := checked(t, w, cfg, nil)
	require.NoError(t, err)
	assert.Equal(t, run.SessionFacts, warm.SessionFacts, "a warm parse cache gives the same facts")

	amended, err := w.Amend(context.Background(), fixturePack(t), nil)
	require.NoError(t, err)
	assert.Equal(t, run.SessionFacts, amended.SessionFacts)
	latest, err := store.LoadLatest(w.Path)
	require.NoError(t, err)
	assert.Equal(t, run.SessionFacts, latest.SessionFacts)
}

func TestSessionFactsKeepEveryFile(t *testing.T) {
	obs := []collected.Observation{}
	for i := range 500 {
		obs = append(obs, loadObs("r", filepath.Join("/w", fmt.Sprintf("d%d", i), "AGENTS.md"), "2026-11-01T00:00:00Z"))
	}
	facts := factsOf([]sessions.Record{record("a", "", obs...)}, factsEnd)
	assert.Len(t, facts["codex:a"].InstructionFiles, 500)
}

func TestAnExcludedSessionHasNoFacts(t *testing.T) {
	w, _ := fixtureStateDir(t)
	base := filepath.Dir(w.Path)
	writeFactsRollout(t, filepath.Join(base, "history"), filepath.Join(base, "work"))
	cfg := fixtureConfig(w)
	cfg.Start, cfg.End = stamp("2026-09-01T00:00:00Z"), stamp("2026-09-30T00:00:00Z")
	cfg.ExcludeSessions = []string{"facts"}

	run, err := checked(t, w, cfg, nil)
	require.NoError(t, err)
	assert.NotContains(t, run.SessionFacts, "codex:facts")
	assert.Equal(t, 1, run.Sessions, "the excluded session is not counted")
	assert.Len(t, run.SessionFacts, run.Sessions)
}

func writeRows(t *testing.T, path string, mtime time.Time, rows ...M) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	for _, r := range rows {
		require.NoError(t, json.NewEncoder(f).Encode(r))
	}
	require.NoError(t, f.Close())
	require.NoError(t, os.Chtimes(path, mtime, mtime))
}

// A file skipped as older than the window adds its own loads to nothing, and
// its copy of another session's record cannot make that record ambiguous.
func TestASkippedOldFileNeitherAddsNorErases(t *testing.T) {
	for _, c := range []struct {
		name     string
		oldMtime time.Time
		want     []collected.InstructionFile
		skipped  int
	}{
		{"skipped", stamp("2026-01-01T00:00:00Z"), []collected.InstructionFile{{Path: "shared/AGENTS.md", Load: true}}, 1},
		{"loaded, the shared record is ambiguous", stamp("2026-09-15T00:00:00Z"), nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := tempDir(t)
			work, root := filepath.Join(base, "work"), filepath.Join(base, "history")
			require.NoError(t, os.MkdirAll(filepath.Join(root, "sessions"), 0o700))
			writeAgents(t, filepath.Join(base, "shared"), "x")
			writeAgents(t, filepath.Join(base, "old"), "x")
			require.NoError(t, os.MkdirAll(work, 0o700))
			shared := M{"type": "response_item", "timestamp": "2026-08-01T00:00:00Z", "payload": M{"type": "message", "role": "user", "content": []any{M{"text": agentsText(filepath.Join(base, "shared"), "x")}}}}
			prompt := M{"type": "response_item", "timestamp": "2026-09-10T00:00:00Z", "payload": M{"type": "message", "role": "user", "content": []any{M{"text": "Fix the parser."}}}}
			writeRows(t, filepath.Join(root, "sessions", "recent.jsonl"), stamp("2026-09-15T00:00:00Z"),
				M{"type": "session_meta", "timestamp": "2026-08-01T00:00:00Z", "payload": M{"id": "recent", "cwd": work}}, shared, prompt)
			writeRows(t, filepath.Join(root, "sessions", "old.jsonl"), c.oldMtime,
				M{"type": "session_meta", "timestamp": "2026-01-01T00:00:00Z", "payload": M{"id": "old", "cwd": work}}, shared,
				M{"type": "response_item", "timestamp": "2026-01-01T00:00:00Z", "payload": M{"type": "message", "role": "user", "content": []any{M{"text": agentsText(filepath.Join(base, "old"), "x")}}}})
			cfg := testConfig(map[string][]string{"codex": {root}})
			cfg.Workspace, cfg.Start, cfg.End = work, stamp("2026-09-01T00:00:00Z"), stamp("2026-09-30T00:00:00Z")

			got, err := collect(context.Background(), cfg, parseCache{})
			require.NoError(t, err)
			assert.Equal(t, c.skipped, got.activity.Diagnostics.SkippedOldFiles)
			require.Len(t, got.activity.Sessions, 1)
			s := got.activity.Sessions[0]
			require.Equal(t, "codex:recent", s.Meta.SessionID)
			require.NotNil(t, s.SessionFacts)
			for i := range c.want {
				c.want[i].Path = filepath.Join(base, filepath.FromSlash(c.want[i].Path))
			}
			assert.Equal(t, c.want, s.SessionFacts.InstructionFiles)
		})
	}
}

// A Codex fork copies its parent's calls with new timestamps, so the read
// still goes to the parent and not to the fork.
func TestACodexForkCopyOfAReadGoesToTheParent(t *testing.T) {
	agents := filepath.ToSlash(filepath.Join(tempDir(t), "AGENTS.md"))
	read := func(at string) string {
		return `{"type":"response_item","timestamp":"` + at + `","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":"{\"cmd\":\"cat ` + agents + `\"}"}}` + "\n" +
			`{"type":"response_item","timestamp":"` + at + `","payload":{"type":"function_call_output","call_id":"c1","output":"Process exited with code 0"}}` + "\n"
	}
	parse := func(meta, body string) sessions.Record {
		text := meta + "\n" + body
		r, err := sessions.Parse(strings.NewReader(text), "/h/sessions/rollout.jsonl", "codex", int64(len(text)))
		require.NoError(t, err)
		return r
	}
	parent := parse(`{"type":"session_meta","timestamp":"2026-11-01T10:00:00Z","payload":{"id":"p"}}`, read("2026-11-01T10:00:01Z"))
	child := parse(`{"type":"session_meta","timestamp":"2026-11-01T11:00:00Z","payload":{"id":"c","forked_from_id":"p"}}`, read("2026-11-01T11:00:00Z"))
	facts := factsOf([]sessions.Record{parent, child}, factsEnd)
	assert.Len(t, facts["codex:p"].InstructionFiles, 1)
	assert.Empty(t, facts["codex:c"].InstructionFiles)
}

// Claude Code copies a record into a fork or resume under the new session's
// id, with the same uuid and timestamp and no link back, so neither session
// can claim it, in either file order.
func TestClaudeCopiesWithEqualTimestampsAreLeftOut(t *testing.T) {
	line := func(session, uuid, path string) string {
		return `{"type":"attachment","uuid":"` + uuid + `","timestamp":"2026-11-01T10:00:00Z","cwd":"/w","sessionId":"` + session + `","attachment":{"type":"nested_memory","path":"` + path + `"}}`
	}
	parse := func(session string, lines ...string) sessions.Record {
		text := ""
		for _, l := range lines {
			text += l + "\n"
		}
		r, err := sessions.Parse(strings.NewReader(text), "/h/projects/p/"+session+".jsonl", "claude", int64(len(text)))
		require.NoError(t, err)
		return r
	}
	original := parse("s1", line("s1", "u1", "/w/CLAUDE.md"))
	fork := parse("s2", line("s2", "u1", "/w/CLAUDE.md"), line("s2", "u2", "/w/pkg/CLAUDE.md"))
	for _, order := range [][]sessions.Record{{original, fork}, {fork, original}} {
		facts := factsOf(order, factsEnd)
		assert.Empty(t, facts["claude:s1"].InstructionFiles)
		assert.Equal(t, []collected.InstructionFile{{Path: "/w/pkg/CLAUDE.md", Load: true}}, facts["claude:s2"].InstructionFiles)
	}
	resumed := parse("s1", line("s1", "u1", "/w/CLAUDE.md"))
	facts := factsOf([]sessions.Record{original, resumed}, factsEnd)
	assert.Equal(t, []collected.InstructionFile{{Path: "/w/CLAUDE.md", Load: true}}, facts["claude:s1"].InstructionFiles, "a replay in the same session counts once")
}
