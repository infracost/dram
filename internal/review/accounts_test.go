package review

import (
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/fsutil"
)

func TestAgentForDefaultsToEachLocationsOwnAccount(t *testing.T) {
	home := fsutil.Absolute(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	standard, work := filepath.Join(home, ".claude"), filepath.Join(home, ".claude-work")
	o := Options{Agents: DefaultAgents()}
	if a := o.AgentForLocation("claude", work); a.ConfigDir != work {
		t.Fatal("non-standard root should be its own account:", a.ConfigDir)
	}
	if a := o.AgentForLocation("claude", standard); a.ConfigDir != "" || !a.StandardConfig {
		t.Fatal("standard root should keep the normal login:", a)
	}
	dir := filepath.Join(home, "agent-home")
	o.Agents["claude"] = agent.Config{Binary: "claude", Model: "m", ConfigDir: dir}
	if a := o.AgentForLocation("claude", work); a.ConfigDir != dir {
		t.Fatal("the agent's own account directory should be the fallback:", a.ConfigDir)
	}
}

func TestAConfigDirTheShellSetsIsKeptAsSet(t *testing.T) {
	home := fsutil.Absolute(t.TempDir())
	t.Setenv("HOME", home)
	standard := filepath.Join(home, ".claude")
	// Claude Code keys its login by the variable's value, so it is passed on
	// exactly as the shell wrote it, not unset for the standard directory.
	t.Setenv("CLAUDE_CONFIG_DIR", standard+"/")
	o := Options{Agents: DefaultAgents()}
	if a := o.AgentForLocation("claude", standard); a.ConfigDir != standard+"/" || a.StandardConfig {
		t.Fatal("the shell's own setting should be kept:", a)
	}
	if a := o.AgentForLocation("claude", filepath.Join(home, ".claude-work")); a.ConfigDir != filepath.Join(home, ".claude-work") {
		t.Fatal("another root is still its own account:", a.ConfigDir)
	}
}
