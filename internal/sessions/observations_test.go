package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
)

// seen is an observation as kind, path and value, for comparing.
func seen(r Record) []string {
	out := []string{}
	for _, o := range r.Observations {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s %s %s", o.Kind, posix(o.Path), o.Value)))
	}
	return out
}

// native gives the test's absolute paths a drive on Windows, where a path
// without one is not absolute. posix takes it off again.
func native(s string) string {
	if runtime.GOOS != "windows" {
		return s
	}
	return strings.NewReplacer("/w/", "C:/w/", "/home/", "C:/home/").Replace(s)
}

func posix(p string) string {
	return filepath.ToSlash(strings.TrimPrefix(p, filepath.VolumeName(p)))
}

func parseObservations(t *testing.T, source, path string, lines ...string) Record {
	t.Helper()
	for i := range lines {
		lines[i] = native(lines[i])
	}
	return parseFacts(t, source, path, lines...)
}

// agentsTree writes files under a temp root, which is also the Codex home's
// parent, and gives the root.
func agentsTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex"))
	for rel, text := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// codexInjection is a Codex user record whose content items are texts.
func codexInjection(id string, texts ...string) string {
	items := []string{}
	for _, s := range texts {
		items = append(items, `{"type":"input_text","text":`+collected.Encode(s)+`}`)
	}
	return `{"type":"response_item","timestamp":"2026-11-01T10:00:00Z","payload":{"type":"message","id":"` + id + `","role":"user","content":[` + strings.Join(items, ",") + `]}}`
}

func agentsText(dir, body string) string {
	return "# AGENTS.md instructions for " + dir + "\n\n<INSTRUCTIONS>\n" + body + "\n</INSTRUCTIONS>"
}

func codexMeta(cwd string) string {
	return `{"type":"session_meta","timestamp":"2026-11-01T10:00:00Z","payload":{"id":"x1","cwd":` + collected.Encode(cwd) + `}}`
}

func TestCodexLoadsMatchByContent(t *testing.T) {
	root := agentsTree(t, map[string]string{
		"codex/AGENTS.md":      "global rules\n",
		"AGENTS.md":            "rules",
		"repo/AGENTS.md":       "root rules",
		"repo/sub/AGENTS.md":   "sub rules\n\nmore",
		"repo/other/AGENTS.md": "other rules",
	})
	sub := filepath.Join(root, "repo", "sub")
	body := "global rules\n\n--- project-doc ---\n\nroot rules\n\nsub rules\n\nmore"
	want := []string{"load " + posix(filepath.Join(sub, "AGENTS.md")), "load " + posix(filepath.Join(root, "repo", "AGENTS.md")), "load " + posix(filepath.Join(root, "codex", "AGENTS.md"))}
	for _, c := range []struct {
		name string
		line string
		want []string
	}{
		{"each file whose text is a whole part of the body", codexInjection("m1", agentsText(sub, body)), want},
		{"the injection after another content item", codexInjection("m1", "<recommended_plugins>\nx\n</recommended_plugins>", agentsText(sub, "sub rules\n\nmore")), want[:1]},
		{"a file edited since is missed", codexInjection("m1", agentsText(sub, "sub rules, old")), []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := seen(parseFacts(t, "codex", "/h/sessions/rollout-x1.jsonl", codexMeta(sub), c.line))
			if !slices.Equal(got, c.want) {
				t.Fatalf("observations %q, want %q", got, c.want)
			}
		})
	}
}

const claudeBase = `"timestamp":"2026-11-01T10:00:00Z","cwd":"/w/repo","sessionId":"s1"`

func claudeCall(id, name, input string) string {
	return `{"type":"assistant","uuid":"a-` + id + `",` + claudeBase + `,"message":{"role":"assistant","content":[{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":` + input + `}]}}`
}

func claudeResult(id string, isError bool) string {
	return fmt.Sprintf(`{"type":"user","uuid":"r-%s",%s,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"%s","content":"x","is_error":%v}]}}`, id, claudeBase, id, isError)
}

func TestClaudeObservations(t *testing.T) {
	for _, c := range []struct {
		name  string
		lines []string
		want  []string
	}{
		{"worktree flag in an encoded snapshot", []string{
			`{"type":"attachment","uuid":"e1",` + claudeBase + `,"attachment":{"type":"environment","snapshot":"{\"isWorktree\":true,\"isGitRepo\":true}"}}`,
		}, []string{"worktree  yes"}},
		{"main checkout is no", []string{
			`{"type":"attachment","uuid":"e1",` + claudeBase + `,"attachment":{"type":"environment","snapshot":{"isWorktree":false}}}`,
		}, []string{"worktree  no"}},
		{"snapshot without the flag says nothing", []string{
			`{"type":"attachment","uuid":"e1",` + claudeBase + `,"attachment":{"type":"environment","snapshot":{"platform":"linux"}}}`,
		}, []string{}},
		{"loaded files, custom names included", []string{
			`{"type":"attachment","uuid":"i1",` + claudeBase + `,"attachment":{"type":"instructions","files":"[{\"path\":\"/w/repo/CLAUDE.md\"},{\"path\":\"/home/u/.claude/rules.md\"},{\"path\":\"/home/u/.claude/projects/-home-u-w/memory/MEMORY.md\",\"type\":\"AutoMem\"}]"}}`,
			`{"type":"attachment","uuid":"n1",` + claudeBase + `,"attachment":{"type":"nested_memory","path":"/w/repo/pkg/CLAUDE.md"}}`,
		}, []string{"load /w/repo/CLAUDE.md", "load /home/u/.claude/rules.md", "load /w/repo/pkg/CLAUDE.md"}},
		{"reminder text is not a load record", []string{
			`{"type":"user","uuid":"m1","isMeta":true,` + claudeBase + `,"message":{"role":"user","content":"<system-reminder>\nContents of /w/repo/AGENTS.md (project instructions, checked into the codebase):\n\nbody\n</system-reminder>"}}`,
		}, []string{}},
		{"a prompt that quotes the line is not a load", []string{
			`{"type":"user","uuid":"m1",` + claudeBase + `,"message":{"role":"user","content":"why does it say\nContents of /w/repo/AGENTS.md (project instructions):"}}`,
		}, []string{}},
		{"successful reads", []string{
			claudeCall("c1", "Read", `{"file_path":"/w/repo/CLAUDE.md"}`), claudeResult("c1", false),
			claudeCall("c2", "Bash", `{"command":"cat /w/repo/docs/AGENTS.md"}`), claudeResult("c2", false),
			claudeCall("c3", "Read", `{"file_path":"CLAUDE.local.md"}`), claudeResult("c3", false),
		}, []string{"read /w/repo/CLAUDE.md", "read /w/repo/docs/AGENTS.md", "read /w/repo/CLAUDE.local.md"}},
		{"a relative cat may follow a cd, so it proves nothing", []string{
			claudeCall("c1", "Bash", `{"command":"cd /w/vendor/other"}`), claudeResult("c1", false),
			claudeCall("c2", "Bash", `{"command":"cat AGENTS.md"}`), claudeResult("c2", false),
		}, []string{}},
		{"failed, unmatched and late reads", []string{
			claudeCall("c1", "Read", `{"file_path":"/w/repo/CLAUDE.md"}`), claudeResult("c1", true),
			claudeCall("c2", "Read", `{"file_path":"/w/repo/AGENTS.md"}`),
			claudeResult("c9", false),
		}, []string{}},
		{"other files and misleading commands", []string{
			claudeCall("c1", "Read", `{"file_path":"/w/repo/README.md"}`), claudeResult("c1", false),
			claudeCall("c2", "Bash", `{"command":"cat CLAUDE.md | head"}`), claudeResult("c2", false),
			claudeCall("c3", "Bash", `{"command":"cat -n CLAUDE.md"}`), claudeResult("c3", false),
			claudeCall("c4", "Bash", `{"command":"cat $HOME/CLAUDE.md"}`), claudeResult("c4", false),
			claudeCall("c5", "Bash", `{"command":"cat CLAUDE.md > out"}`), claudeResult("c5", false),
			claudeCall("c6", "Bash", `{"command":"cd x && cat CLAUDE.md"}`), claudeResult("c6", false),
			claudeCall("c7", "Bash", `{"command":"cat CLAUDE.md AGENTS.md"}`), claudeResult("c7", false),
			claudeCall("c8", "Bash", `{"command":"echo cat CLAUDE.md"}`), claudeResult("c8", false),
			claudeCall("c9", "Bash", `{"command":"cat ~/CLAUDE.md"}`), claudeResult("c9", false),
			claudeCall("c10", "Bash", `{"command":"cat */CLAUDE.md"}`), claudeResult("c10", false),
		}, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := seen(parseObservations(t, "claude", "/h/projects/p/s1.jsonl", c.lines...))
			if !slices.Equal(got, c.want) {
				t.Fatalf("observations %q, want %q", got, c.want)
			}
		})
	}
}

func TestObservationsSurviveHarnessFiltering(t *testing.T) {
	root := agentsTree(t, map[string]string{"AGENTS.md": "body"})
	r := parseFacts(t, "codex", "/h/sessions/rollout-x1.jsonl", codexMeta(root), codexInjection("m1", agentsText(root, "body")))
	if len(r.Events) != 0 || len(r.Observations) != 1 {
		t.Fatalf("events %v observations %v", r.Events, r.Observations)
	}
	if r.Observations[0].ID != "m1" {
		t.Fatalf("id %q, want the record id", r.Observations[0].ID)
	}
}

func TestCodexObservations(t *testing.T) {
	meta := `{"type":"session_meta","timestamp":"2026-11-01T10:00:00Z","payload":{"id":"x1","cwd":"/w/repo"}}`
	call := func(id, name, args string) string {
		return `{"type":"response_item","timestamp":"2026-11-01T10:00:01Z","payload":{"type":"function_call","name":"` + name + `","call_id":"` + id + `","arguments":` + collected.Encode(args) + `}}`
	}
	out := func(id, text string) string {
		return `{"type":"response_item","timestamp":"2026-11-01T10:00:02Z","payload":{"type":"function_call_output","call_id":"` + id + `","output":` + collected.Encode(text) + `}}`
	}
	for _, c := range []struct {
		name  string
		lines []string
		want  []string
	}{
		{"a typed heading without the wrapper is not a load", []string{meta,
			`{"type":"response_item","timestamp":"2026-11-01T10:00:00Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for /etc/secrets\nplease"}]}}`,
		}, []string{}},
		{"reads confirmed by exit code 0", []string{meta,
			call("c1", "exec_command", `{"cmd":"cat /w/repo/AGENTS.md"}`), out("c1", "Process exited with code 0\nOutput:\nbody\nExit code: 1"),
			call("c2", "shell", `{"command":["bash","-lc","cat /w/other/CLAUDE.md"]}`), out("c2", `{"output":"x","metadata":{"exit_code":0}}`),
		}, []string{"read /w/repo/AGENTS.md", "read /w/other/CLAUDE.md"}},
		{"no exit code, a failure, a relative path or a script", []string{meta,
			call("c1", "exec_command", `{"cmd":"cat /w/repo/AGENTS.md"}`), out("c1", "body"),
			call("c2", "exec_command", `{"cmd":"cat /w/repo/AGENTS.md"}`), out("c2", "Process exited with code 1\nOutput:\nExit code: 0"),
			call("c4", "exec_command", `{"cmd":"cat AGENTS.md"}`), out("c4", "Process exited with code 0"),
			`{"type":"response_item","timestamp":"2026-11-01T10:00:01Z","payload":{"type":"custom_tool_call","name":"exec","call_id":"c3","input":"await tools.exec_command({cmd:\"cat AGENTS.md\"})"}}`,
			`{"type":"response_item","timestamp":"2026-11-01T10:00:02Z","payload":{"type":"custom_tool_call_output","call_id":"c3","output":"Process exited with code 0"}}`,
			call("c5", "shell", `{"command":["cat","/w/repo/AGENTS.md"]}`),
			`{"type":"response_item","timestamp":"2026-11-01T10:00:02Z","payload":{"type":"function_call_output","call_id":"c5","output":[{"type":"input_text","text":"{\"exit_code\":0}"},{"type":"input_text","text":"{\"exit_code\":2}"}]}}`,
		}, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := seen(parseObservations(t, "codex", "/h/sessions/rollout-x1.jsonl", c.lines...))
			if !slices.Equal(got, c.want) {
				t.Fatalf("observations %q, want %q", got, c.want)
			}
		})
	}
}

func TestCopilotObservations(t *testing.T) {
	start := `{"type":"session.start","id":"e0","timestamp":"2026-11-01T10:00:00Z","data":{"sessionId":"cp1","context":{"cwd":"/w/repo","gitRoot":"/w/repo"}}}`
	call := func(id, tool, args string) string {
		return `{"type":"tool.execution_start","id":"s-` + id + `","timestamp":"2026-11-01T10:00:01Z","data":{"toolCallId":"` + id + `","toolName":"` + tool + `","arguments":` + args + `}}`
	}
	done := func(id string, ok bool, content string) string {
		return fmt.Sprintf(`{"type":"tool.execution_complete","id":"d-%s","timestamp":"2026-11-01T10:00:02Z","data":{"toolCallId":"%s","success":%v,"result":{"content":%s}}}`, id, id, ok, collected.Encode(content))
	}
	r := parseObservations(t, "copilot", "/h/session-state/cp1/events.jsonl", start,
		call("v1", "view", `{"path":"/w/repo/AGENTS.md"}`), done("v1", true, "body"),
		call("v2", "view", `{"path":"/w/repo/CLAUDE.md"}`), done("v2", false, ""),
		call("b1", "bash", `{"command":"cat /w/repo/CLAUDE.local.md"}`), done("b1", true, "body\n<exited with exit code 0>"),
		call("b2", "bash", `{"command":"cat CLAUDE.md"}`), done("b2", true, "No such file\n<exited with exit code 1>"),
	)
	want := []string{"read /w/repo/AGENTS.md", "read /w/repo/CLAUDE.local.md"}
	if got := seen(r); !slices.Equal(got, want) {
		t.Fatalf("observations %q, want %q", got, want)
	}
}

func TestCatPath(t *testing.T) {
	for cmd, want := range map[string]string{
		"cat AGENTS.md":       "",
		"  cat /w/CLAUDE.md ": "/w/CLAUDE.md",
		"cat 'AGENTS.md'":     "",
		"cat a\nrm b":         "",
		"cat":                 "",
		"bat AGENTS.md":       "",
		"cat AGENTS.md; ls":   "",
		"cat AGENTS.md 2>&1":  "",
	} {
		got, ok := catPath(native(cmd))
		if posix(got) != want || ok != (want != "") {
			t.Errorf("catPath(%q) = %q %v, want %q", cmd, got, ok, want)
		}
	}
}

func TestAReplayedRecordCountsOnce(t *testing.T) {
	attachment := `{"type":"attachment","uuid":"i1",` + claudeBase + `,"attachment":{"type":"nested_memory","path":"/w/repo/CLAUDE.md"}}`
	r := parseObservations(t, "claude", "/h/projects/p/s1.jsonl", attachment, attachment)
	if got := seen(r); !slices.Equal(got, []string{"load /w/repo/CLAUDE.md"}) {
		t.Fatalf("claude replay: %q", got)
	}
	root := agentsTree(t, map[string]string{"AGENTS.md": "body"})
	agents := codexInjection("", agentsText(root, "body"))
	codex := parseFacts(t, "codex", "/h/sessions/rollout-x1.jsonl", codexMeta(root), agents, agents)
	if got := seen(codex); !slices.Equal(got, []string{"load " + posix(filepath.Join(root, "AGENTS.md"))}) {
		t.Fatalf("codex replay: %q", got)
	}
	again := parseFacts(t, "codex", "/h/sessions/rollout-x1-copy.jsonl", codexMeta(root), agents)
	if codex.Observations[0].ID != again.Observations[0].ID {
		t.Fatal("the same line in another file must get the same id, so collection counts it once")
	}
}
