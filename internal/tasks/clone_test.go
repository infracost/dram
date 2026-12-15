package tasks_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/tasks"
)

// A repository is named, not given as a URL, so no caller can ask for another
// transport and no argument can be read as a git option.
func TestCloneRefusesWhatIsNotARepositoryName(t *testing.T) {
	for _, tc := range []struct{ name, repo, want string }{
		{"a URL", "https://github.com/acme/packs", "is not a repository name"},
		{"an ssh remote", "git@github.com:acme/packs.git", "is not a repository name"},
		{"an ext transport", "ext::sh -c touch% /tmp/pwned", "is not a repository name"},
		{"a local path", "/etc/passwd", "is not a repository name"},
		{"an option", "--upload-pack=touch /tmp/pwned", "is not a repository name"},
		{"no host", "acme/packs", "is not a repository name"},
		{"a trailing path", "github.com/acme/packs/extra", "is not a repository name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "pack")
			_, err := tasks.Clone(t.Context(), tc.repo, "", dest)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.NoDirExists(t, dest)
			t.Log(err)
		})
	}
}

func TestCloneRefusesWhatIsNotARef(t *testing.T) {
	for _, ref := range []string{"--upload-pack=touch /tmp/pwned", "-x", "a ref", "a;b", "$(id)"} {
		t.Run(ref, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "pack")
			_, err := tasks.Clone(t.Context(), "github.com/acme/packs", ref, dest)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "is not a branch, tag or commit")
			assert.NoDirExists(t, dest)
		})
	}
}
