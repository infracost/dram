package registry

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/pack"
)

// served replaces the fetch with one that copies a directory, so these tests
// exercise install itself rather than git, which internal/tasks covers.
func served(t *testing.T, src, sha string) {
	t.Helper()
	was := clone
	t.Cleanup(func() { clone = was })
	clone = func(_ context.Context, _, _, dest string) (string, error) {
		return sha, os.CopyFS(dest, os.DirFS(src))
	}
}

// repo builds a repository holding the real recommend pack at packs/recommend
// alongside an index that offers it.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "packs"), 0o750))
	require.NoError(t, os.CopyFS(filepath.Join(dir, "packs", "recommend"), os.DirFS("../../packs/recommend")))
	write(t, dir, pack.IndexName, "index: 1\npacks:\n  - id: infracost/recommend\n    path: packs/recommend\n")
	return dir
}

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
}

func entry() pack.IndexEntry {
	return pack.IndexEntry{ID: "infracost/recommend", Path: "packs/recommend", Repo: "github.com/infracost/packs"}
}

func TestInstallPutsAValidatedPackUnderTheRoot(t *testing.T) {
	served(t, repo(t), "4d3961e8f0a1b2c3d4e5f60718293a4b5c6d7e8f")
	Now = func() time.Time { return time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { Now = time.Now })

	root := filepath.Join(t.TempDir(), "packs")
	got, err := Install(t.Context(), entry(), "main", root)
	require.NoError(t, err)

	assert.Equal(t, "infracost/recommend", got.ID)
	assert.Equal(t, "main", got.Ref)
	assert.Equal(t, "4d3961e8f0a1b2c3d4e5f60718293a4b5c6d7e8f", got.SHA)
	assert.Equal(t, "0.1.0", got.Version)
	assert.Equal(t, 2026, got.Installed.Year())

	// It lands as root/<id>, and it is the pack, not the repository.
	at := filepath.Join(root, "infracost", "recommend")
	assert.FileExists(t, filepath.Join(at, "pack.yaml"))
	assert.NoFileExists(t, filepath.Join(at, pack.IndexName))

	// And what landed loads.
	p, err := pack.LoadDir(at)
	require.NoError(t, err)
	assert.Equal(t, "infracost/recommend", p.Manifest.ID)
}

// Nothing is left behind by an install that is refused, and a pack already
// installed is still there.
func TestInstallRefusalsLeaveWhatWasWorking(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(t *testing.T, dir string)
		e    pack.IndexEntry
		want string
	}{
		{
			name: "a pack that does not validate",
			edit: func(t *testing.T, dir string) {
				write(t, dir, "packs/recommend/groups.yaml", "groups:\n  - id: other\n    name: Other\n")
			},
			want: "is not one groups.yaml defines",
		},
		{
			name: "a pack that calls itself something else",
			e:    pack.IndexEntry{ID: "acme/recommend", Path: "packs/recommend", Repo: "github.com/infracost/packs"},
			want: "offers acme/recommend, but that pack calls itself infracost/recommend",
		},
		{
			name: "a path the repository does not have",
			e:    pack.IndexEntry{ID: "infracost/recommend", Path: "packs/absent", Repo: "github.com/infracost/packs"},
			want: "has no packs/absent",
		},
		{
			name: "a pack containing a link",
			edit: func(t *testing.T, dir string) {
				require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(dir, "packs", "recommend", "secrets.yaml")))
			},
			want: "packs/recommend/secrets.yaml is a link, which a pack may not contain",
		},
		{
			name: "the pack directory is itself a link",
			edit: func(t *testing.T, dir string) {
				require.NoError(t, os.RemoveAll(filepath.Join(dir, "packs", "recommend")))
				require.NoError(t, os.Symlink("/etc", filepath.Join(dir, "packs", "recommend")))
			},
			want: "packs/recommend is a link, which a pack path may not cross",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := repo(t)
			root := filepath.Join(t.TempDir(), "packs")

			// A good install first, so the refusal has something to damage.
			served(t, dir, "1111111111111111111111111111111111111111")
			_, err := Install(t.Context(), entry(), "main", root)
			require.NoError(t, err)

			if tc.edit != nil {
				tc.edit(t, dir)
			}
			e := tc.e
			if e.ID == "" {
				e = entry()
			}
			served(t, dir, "2222222222222222222222222222222222222222")
			_, err = Install(t.Context(), e, "main", root)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			t.Log(err)

			// The working pack is untouched and nothing partial is left.
			p, err := pack.LoadDir(filepath.Join(root, "infracost", "recommend"))
			require.NoError(t, err)
			assert.Equal(t, "infracost/recommend", p.Manifest.ID)
			assertNoLeftovers(t, root)
		})
	}
}

func TestInstallReplacesAPackInPlace(t *testing.T) {
	dir := repo(t)
	root := filepath.Join(t.TempDir(), "packs")
	served(t, dir, "1111111111111111111111111111111111111111")
	_, err := Install(t.Context(), entry(), "main", root)
	require.NoError(t, err)

	// A newer version of the same pack replaces it, leaving one copy.
	body, err := os.ReadFile(filepath.Join(dir, "packs", "recommend", "pack.yaml"))
	require.NoError(t, err)
	write(t, dir, "packs/recommend/pack.yaml", string(body)+"\nmin_cli: \"0.1.0\"\n")

	served(t, dir, "2222222222222222222222222222222222222222")
	got, err := Install(t.Context(), entry(), "main", root)
	require.NoError(t, err)
	assert.Equal(t, "2222222222222222222222222222222222222222", got.SHA)

	p, err := pack.LoadDir(filepath.Join(root, "infracost", "recommend"))
	require.NoError(t, err)
	assert.Equal(t, "0.1.0", p.Manifest.MinCLI)
	assertNoLeftovers(t, root)
}

func TestFetchIndexReadsWhatARepositoryOffers(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	idx, err := FetchIndex(t.Context(), "github.com/infracost/packs", "")
	require.NoError(t, err)
	require.Len(t, idx.Packs, 1)
	assert.Equal(t, "infracost/recommend", idx.Packs[0].ID)
	// The repository it came from, since the entry does not name one.
	assert.Equal(t, "github.com/infracost/packs", idx.Packs[0].Repo)
}

func TestFetchIndexSaysWhenARepositoryOffersNothing(t *testing.T) {
	dir := repo(t)
	require.NoError(t, os.Remove(filepath.Join(dir, pack.IndexName)))
	served(t, dir, "1111111111111111111111111111111111111111")

	_, err := FetchIndex(t.Context(), "github.com/infracost/packs", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "has no dram.yaml, so it offers no packs")
}

// assertNoLeftovers checks the root holds packs only: no temporary clone and
// no half-replaced copy.
func assertNoLeftovers(t *testing.T, root string) {
	t.Helper()
	ents, err := os.ReadDir(root)
	require.NoError(t, err)
	for _, e := range ents {
		assert.NotContains(t, e.Name(), ".install-")
		assert.NotContains(t, e.Name(), ".replaced")
	}
}
