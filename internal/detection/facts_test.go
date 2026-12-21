package detection

import (
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/stretchr/testify/assert"
)

func TestDisplayPath(t *testing.T) {
	for _, c := range []struct{ path, cwd, want string }{
		{"/w/repo/CLAUDE.md", "/w/repo", "CLAUDE.md"},
		{"/w/repo/pkg/AGENTS.md", "/w/repo", "pkg/AGENTS.md"},
		{"/home/u/.claude/CLAUDE.md", "/w/repo", "~/.claude/CLAUDE.md"},
		{"/etc/agents/AGENTS.md", "/w/repo", "AGENTS.md"},
		{"/home/u/CLAUDE.md", "", "~/CLAUDE.md"},
		{"/workspace/dev@example.com/CLAUDE.md", "/workspace/dev@example.com", "CLAUDE.md"},
		{"/home/u/dev@example.com/CLAUDE.md", "/w/repo", "~/[EMAIL]/CLAUDE.md"},
		{"/home/u/.claude/CLAUDE.md", "/home", "~/.claude/CLAUDE.md"},
		{"/home/u/.claude/CLAUDE.md", "/", "~/.claude/CLAUDE.md"},
		{"/home/u/CLAUDE.md", "/home/u", "CLAUDE.md"},
	} {
		assert.Equal(t, c.want, displayPath(c.path, c.cwd, "/home/u"), c.path)
	}
}

func TestSessionFactsAreOnePerSessionID(t *testing.T) {
	facts := &collected.SessionFacts{Worktree: "yes", InstructionFiles: []collected.InstructionFile{{Path: "/w/repo/CLAUDE.md", Load: true}}}
	list := []collected.Session{
		{Meta: collected.SessionMeta{SessionID: "claude:s", Cwd: "/w/repo"}, SessionFacts: facts},
		{Meta: collected.SessionMeta{SessionID: "claude:s", Cwd: "/w/repo"}, SessionFacts: facts},
		{Meta: collected.SessionMeta{SessionID: "codex:x"}, SessionFacts: &collected.SessionFacts{Worktree: "unknown"}},
	}
	got := sessionFacts(list)
	assert.Equal(t, map[string]collected.SessionFacts{
		"claude:s": {Worktree: "yes", InstructionFiles: []collected.InstructionFile{{Path: "CLAUDE.md", Load: true}}},
		"codex:x":  {Worktree: "unknown"},
	}, got)
	assert.Equal(t, "/w/repo/CLAUDE.md", facts.InstructionFiles[0].Path, "the collected facts keep the full path")
}
