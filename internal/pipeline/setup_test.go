package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/inventory"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/packs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadSetupReadsTheRepositoryASessionWorkedIn(t *testing.T) {
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)

	repo := fsutil.Absolute(t.TempDir())
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o700))
	sub := filepath.Join(repo, "modules", "lambda")
	require.NoError(t, os.MkdirAll(sub, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".claude"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".claude", "settings.json"), []byte(`{"permissions":{"deny":["Bash(terraform apply -auto-approve:*)"]}}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".gitlab-ci.yml"), []byte("script: infracost diff\n"), 0o600))

	r := &collected.Report{Activity: &collected.Activity{Sessions: []collected.Session{{Meta: collected.SessionMeta{SessionID: "s1", Source: "claude", Cwd: sub}}}}}
	ReadSetup(r, set)
	require.NotNil(t, r.Setup)
	assert.False(t, r.Setup.ReadAt.IsZero())
	assert.Equal(t, collected.Config{
		CI:   []collected.CIHit{{Tool: "infracost", Where: collected.CIGitLab}},
		Deny: []string{"Bash(terraform apply -auto-approve:*)"},
	}, r.Setup.Projects[repo])
}

func TestReadSetupReadsInstructionsBelowTheRepositoryRoot(t *testing.T) {
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)
	repo := fsutil.Absolute(t.TempDir())
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o700))
	svc := filepath.Join(repo, "svc")
	require.NoError(t, os.MkdirAll(svc, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(svc, "CLAUDE.md"), []byte("Run make test.\n"), 0o600))
	gone := filepath.Join(t.TempDir(), "removed-worktree")

	r := &collected.Report{Activity: &collected.Activity{Sessions: []collected.Session{
		{Meta: collected.SessionMeta{SessionID: "s1", Source: "claude", Cwd: svc}},
		{Meta: collected.SessionMeta{SessionID: "s2", Source: "claude", Cwd: gone}},
	}}}
	ReadSetup(r, set)
	require.NotNil(t, r.Setup)
	assert.True(t, r.Setup.Projects[repo].Instructions)
	assert.NotContains(t, r.Setup.Projects, gone)
}

func TestReadSetupReadsNothingWithoutAMechanism(t *testing.T) {
	empty, err := pack.LoadSetDir(map[string]string{})
	require.NoError(t, err)
	r := &collected.Report{Activity: &collected.Activity{Sessions: []collected.Session{{Meta: collected.SessionMeta{SessionID: "s1", Cwd: t.TempDir()}}}}}
	ReadSetup(r, empty)
	assert.Nil(t, r.Setup)
}

func TestNeedsCollectsEveryCIRunsToolAndPresentFile(t *testing.T) {
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)
	n := needsOf([]*pack.Set{set})
	assert.True(t, n.any)
	assert.Equal(t, []string{"checkov", "clippy", "conftest", "eslint", "golangci-lint", "infracost", "jest", "mypy", "opa", "pytest", "rspec", "ruff", "terracost", "terrascan", "tfsec", "trivy", "tsc", "vitest"}, n.tools)
	assert.Equal(t, []collected.FileHit{
		{Glob: "**/*.tf"},
		{Glob: "**/*.tf", Contains: `default_tags\s*\{`},
	}, n.files)
}

func TestReadSetupReadsWhichFilesAProjectHas(t *testing.T) {
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)
	repo := fsutil.Absolute(t.TempDir())
	require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "stack"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "stack", "main.tf"), []byte("provider \"aws\" {\n  # default_tags {\n}\n"), 0o600))

	r := &collected.Report{Activity: &collected.Activity{Sessions: []collected.Session{{Meta: collected.SessionMeta{SessionID: "s1", Source: "claude", Cwd: repo}}}}}
	ReadSetup(r, set)
	require.NotNil(t, r.Setup)
	assert.Equal(t, []collected.FileHit{{Glob: "**/*.tf"}}, r.Setup.Projects[repo].Files, "a commented-out default_tags does not count")
}

func TestManagedPolicyAppliesToClaudeAccountsOnly(t *testing.T) {
	s := inventory.Setup{Accounts: map[string]inventory.Inventory{
		"/home/dana/.claude": {Permissions: inventory.Permissions{Deny: []string{"Bash(git push:*)"}}},
		"/home/dana/.codex":  {},
	}, Managed: map[string]string{}}
	policy := func(string) (inventory.Inventory, string) {
		return inventory.Inventory{Permissions: inventory.Permissions{Deny: []string{"Bash(terraform apply -auto-approve:*)"}}}, "files"
	}
	withManaged(s, map[string]bool{"/home/dana/.claude": true}, policy)
	assert.Equal(t, []string{"Bash(git push:*)", "Bash(terraform apply -auto-approve:*)"}, s.Accounts["/home/dana/.claude"].Permissions.Deny)
	assert.Empty(t, s.Accounts["/home/dana/.codex"].Permissions.Deny)
	assert.Equal(t, map[string]string{"/home/dana/.claude": "files"}, s.Managed)
}
