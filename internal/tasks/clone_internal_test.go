package tasks

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/testutil"
)

// allowFile lets these tests serve a repository from disk. Production stays
// pinned to https; this only widens what the test process may reach.
func allowFile(t *testing.T) {
	t.Helper()
	was := cloneConfig
	t.Cleanup(func() { cloneConfig = was })
	cloneConfig = slices.Concat([]string{"-c", "protocol.file.allow=always"}, was)
}

// origin builds a repository with two commits on main and a tag on the first.
func origin(t *testing.T) (dir, first, second string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir = t.TempDir()
	run := func(args ...string) string { return gitIn(t, dir, args...) }
	run("init", "--quiet", "--initial-branch", "main")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dram.yaml"), []byte("index: 1\npacks: []\n"), 0o600))
	run("add", "-A")
	run("commit", "--quiet", "-m", "one")
	first = run("rev-parse", "HEAD")
	run("tag", "v1.0.0")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "second.txt"), []byte("two\n"), 0o600))
	run("add", "-A")
	run("commit", "--quiet", "-m", "two")
	second = run("rev-parse", "HEAD")
	return dir, first, second
}

func TestFetchIntoTakesTheRefAskedFor(t *testing.T) {
	allowFile(t)
	src, first, second := origin(t)
	url := "file://" + src

	for _, tc := range []struct{ name, ref, want string }{
		{"the default branch", "", second},
		{"a branch by name", "main", second},
		{"a tag", "v1.0.0", first},
		{"a commit id", first, first},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "pack")
			require.NoError(t, os.MkdirAll(dest, 0o750))
			require.NoError(t, fetchInto(t.Context(), dest, url, tc.ref))

			out, _, err := runGit(t.Context(), CloneTimeout, cloneConfig, "-C", dest, "rev-parse", "HEAD")
			require.NoError(t, err)
			assert.Equal(t, tc.want, strings.TrimSpace(out))
			assert.FileExists(t, filepath.Join(dest, "dram.yaml"))
		})
	}
}

// A clone is shallow: the second commit's history is one entry, not two.
func TestCloneIsShallow(t *testing.T) {
	allowFile(t)
	src, _, _ := origin(t)
	dest := filepath.Join(t.TempDir(), "pack")
	require.NoError(t, os.MkdirAll(dest, 0o750))
	require.NoError(t, fetchInto(t.Context(), dest, "file://"+src, "main"))

	out, _, err := runGit(t.Context(), CloneTimeout, cloneConfig, "-C", dest, "rev-list", "--count", "HEAD")
	require.NoError(t, err)
	assert.Equal(t, "1", strings.TrimSpace(out))
}

// A local path is not a remote, so the same repository the tests above clone
// is refused once the pinned config is in force.
func TestCloneRefusesALocalRepository(t *testing.T) {
	src, _, _ := origin(t)
	dest := filepath.Join(t.TempDir(), "pack")
	require.NoError(t, os.MkdirAll(dest, 0o750))
	err := fetchInto(context.Background(), dest, "file://"+src, "main")
	require.Error(t, err)
	t.Log(err)
}

// A commit id written short reads as a branch name, and no server serves an
// abbreviated object, so it is resolved against the cloned history instead.
func TestShortCommitIdIsResolved(t *testing.T) {
	allowFile(t)
	src, first, _ := origin(t)
	dest := filepath.Join(t.TempDir(), "pack")
	require.NoError(t, os.MkdirAll(dest, 0o750))

	require.NoError(t, fetchInto(t.Context(), dest, "file://"+src, first[:7]))
	out, _, err := runGit(t.Context(), CloneTimeout, cloneConfig, "-C", dest, "rev-parse", "HEAD")
	require.NoError(t, err)
	assert.Equal(t, first, strings.TrimSpace(out))
	assert.FileExists(t, filepath.Join(dest, "dram.yaml"))
}

// Hex that names nothing says so, rather than reporting a failed clone.
func TestHexThatIsNeitherBranchNorCommit(t *testing.T) {
	allowFile(t)
	src, _, _ := origin(t)
	dest := filepath.Join(t.TempDir(), "pack")
	require.NoError(t, os.MkdirAll(dest, 0o750))

	err := fetchInto(t.Context(), dest, "file://"+src, "0badbad")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "neither a branch, a tag nor a commit")
}

// A branch really named in hex is still a branch, not mistaken for an id.
func TestAHexBranchNameIsStillABranch(t *testing.T) {
	allowFile(t)
	src, _, _ := origin(t)
	gitIn(t, src, "branch", "abcdef1")

	dest := filepath.Join(t.TempDir(), "pack")
	require.NoError(t, os.MkdirAll(dest, 0o750))
	require.NoError(t, fetchInto(t.Context(), dest, "file://"+src, "abcdef1"))
}

// gitIn runs one git command in a test repository, away from the person's
// own git configuration.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = testutil.GitEnv(t.TempDir(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture Author", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture Author", "GIT_COMMITTER_EMAIL=fixture@example.invalid")
	b, err := c.CombinedOutput()
	require.NoError(t, err, string(b))
	return strings.TrimSpace(string(b))
}
