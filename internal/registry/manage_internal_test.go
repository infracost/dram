package registry

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/pack"
)

func TestAddRegistryRemembersWhatItOffers(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	state := t.TempDir()

	r, err := AddRegistry(t.Context(), state, "github.com/infracost/packs", "main")
	require.NoError(t, err)
	require.Len(t, r.Packs, 1)

	// Remembered, so listing and searching afterwards read no network.
	s, err := LoadStore(state)
	require.NoError(t, err)
	require.Len(t, s.Registries, 1)
	assert.Equal(t, "github.com/infracost/packs", s.Registries[0].Repo)
	assert.Equal(t, "infracost/recommend", s.Registries[0].Packs[0].ID)

	got, _, err := s.Offered("infracost/recommend")
	require.NoError(t, err)
	assert.Equal(t, "github.com/infracost/packs", got.Repo)
}

func TestInstallPackTakesWhatARegistryOffers(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	state := t.TempDir()
	_, err := AddRegistry(t.Context(), state, "github.com/infracost/packs", "main")
	require.NoError(t, err)

	got, err := InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)
	assert.Equal(t, "main", got.Ref, "the ref the registry was added at")
	assert.Equal(t, "0.1.0", got.Version)

	s, err := LoadStore(state)
	require.NoError(t, err)
	require.Len(t, s.Installed, 1)

	dirs, err := Dirs(state, t.TempDir())
	require.NoError(t, err)
	require.Len(t, dirs, 1)
	p, err := pack.LoadDir(dirOf(t, dirs, "infracost/recommend"))
	require.NoError(t, err)
	assert.Equal(t, "infracost/recommend", p.Manifest.ID)
}

func TestInstallPackRefusals(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")

	t.Run("no registry added at all", func(t *testing.T) {
		_, err := InstallPack(t.Context(), t.TempDir(), "acme/nothing", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "because none has been added")
	})

	t.Run("a pack no added registry offers", func(t *testing.T) {
		state := t.TempDir()
		_, err := AddRegistry(t.Context(), state, "github.com/infracost/packs", "main")
		require.NoError(t, err)
		_, err = InstallPack(t.Context(), state, "acme/nothing", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no added registry offers acme/nothing")
	})

	t.Run("two registries offering the same pack", func(t *testing.T) {
		state := t.TempDir()
		for _, repo := range []string{"github.com/infracost/packs", "github.com/infracost/other"} {
			_, err := AddRegistry(t.Context(), state, repo, "main")
			require.NoError(t, err)
		}
		_, err := InstallPack(t.Context(), state, "infracost/recommend", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "is offered by github.com/infracost/other and github.com/infracost/packs")
		t.Log(err)
	})
}

func TestUninstallRemovesThePackAndForgetsIt(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	state := t.TempDir()
	_, err := AddRegistry(t.Context(), state, "github.com/infracost/packs", "main")
	require.NoError(t, err)
	_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)

	require.NoError(t, UninstallPack(state, "infracost/recommend"))
	assert.NoDirExists(t, filepath.Join(Root(state), "infracost", "recommend"))

	s, err := LoadStore(state)
	require.NoError(t, err)
	assert.Empty(t, s.Installed)
	// Removing a pack does not remove the registry that offered it.
	assert.Len(t, s.Registries, 1)

	err = UninstallPack(state, "infracost/recommend")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is not installed")
}

func TestRemoveRegistryUninstallsThePacksTakenFromIt(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	state := t.TempDir()
	_, err := AddRegistry(t.Context(), state, "github.com/infracost/packs", "main")
	require.NoError(t, err)
	_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)

	gone, err := RemoveRegistry(state, "github.com/infracost/packs")
	require.NoError(t, err)
	assert.Equal(t, []string{"infracost/recommend"}, gone)
	s, err := LoadStore(state)
	require.NoError(t, err)
	assert.Empty(t, s.Registries)
	assert.Empty(t, s.Installed, "a pack with no registry behind it is not left loaded")
	assert.NoDirExists(t, filepath.Join(Root(state), "infracost", "recommend"))

	_, err = RemoveRegistry(state, "github.com/infracost/packs")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "has not been added")
}

func TestProjectPinsWinOverWhatIsInstalledGlobally(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	state, project := t.TempDir(), t.TempDir()
	_, err := AddRegistry(t.Context(), state, "github.com/infracost/packs", "main")
	require.NoError(t, err)
	_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)

	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: infracost/recommend\n    repo: github.com/infracost/packs\n    ref: v1.0.0\n")

	// Pinned but not fetched is an error, not a silent fall back to global.
	_, err = Dirs(state, project)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "which is not fetched yet")

	got, err := InstallProject(t.Context(), state, project)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "v1.0.0", got[0].Ref)

	dirs, err := Dirs(state, project)
	require.NoError(t, err)
	require.Len(t, dirs, 1)
	assert.Equal(t, filepath.Join(ProjectRoot(project), "infracost", "recommend"), dirOf(t, dirs, "infracost/recommend"))

	// The fetched trees are build output; the pins are the record.
	b, err := os.ReadFile(filepath.Join(project, pack.ProjectDir, ".gitignore"))
	require.NoError(t, err)
	assert.Contains(t, string(b), "packs/")
}

func TestProjectRefusals(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"unknown field", "packs: []\nregistry: x\n", `unknown field "registry"`},
		{"no repo", "packs:\n  - id: a/b\n", "repo"},
		{"a ref that could be an option", "packs:\n  - id: a/b\n    repo: example.com/a/b\n    ref: --exec=id\n", "ref"},
		{"the same pack twice", "packs:\n  - id: a/b\n    repo: example.com/a/b\n  - id: a/b\n    repo: example.com/c/d\n", "a/b is pinned twice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName), tc.body)
			_, err := Project(project)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			t.Log(err)
		})
	}
}

// A state directory with nothing in it is empty, not broken.
func TestNothingAddedYet(t *testing.T) {
	state, project := t.TempDir(), t.TempDir()
	s, err := LoadStore(state)
	require.NoError(t, err)
	assert.Empty(t, s.Registries)

	dirs, err := Dirs(state, project)
	require.NoError(t, err)
	assert.Empty(t, dirs)

	got, err := InstallProject(t.Context(), t.TempDir(), project)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// owner/name is the form people type, so it is accepted and the usual host
// filled in. Anything already naming a host is left alone.
func TestQualify(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"example/dram-packs", "github.com/example/dram-packs"},
		{"github.com/example/packs", "github.com/example/packs"},
		{"gitlab.com/acme/packs", "gitlab.com/acme/packs"},
		{"git.acme.io/team/packs", "git.acme.io/team/packs"},
		{"nonsense", "nonsense"},
		{"a/b/c/d", "a/b/c/d"},
		{"https://github.com/example/packs", "github.com/example/packs"},
		{"https://gitlab.com/example/some_project", "gitlab.com/example/some_project"},
		{"https://github.com/example/packs.git", "github.com/example/packs"},
		{"https://github.com/example/packs/", "github.com/example/packs"},
		{"/Volumes/corp/packs", "/Volumes/corp/packs"},
		{"git@github.com:example/packs.git", "git@github.com:example/packs.git"},
	} {
		assert.Equal(t, tc.want, Qualify(tc.in), tc.in)
	}
}

// What add stored is what remove matches, whichever form each was typed in.
func TestAddAndRemoveAgreeOnTheName(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	state := t.TempDir()

	r, err := AddRegistry(t.Context(), state, "acme/packs", "main")
	require.NoError(t, err)
	assert.Equal(t, "github.com/acme/packs", r.Repo, "stored in full, so it is never ambiguous")

	_, err = RemoveRegistry(state, "acme/packs")
	require.NoError(t, err)
	s, err := LoadStore(state)
	require.NoError(t, err)
	assert.Empty(t, s.Registries)
}

// A company keeps its own packs on a share. Nothing is fetched: the directory
// is read where it is, and the pack is copied in.
func TestRegistryOnAShare(t *testing.T) {
	share := repo(t)
	state := t.TempDir()

	r, err := AddRegistry(t.Context(), state, share, "")
	require.NoError(t, err)
	assert.Equal(t, share, r.Repo, "the share, not a repository name")
	require.Len(t, r.Packs, 1)

	got, err := InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)
	assert.Empty(t, got.SHA, "a share has no commit to pin to")
	assert.Equal(t, "0.1.0", got.Version)

	// The pack is copied in, so it still loads if the share goes away.
	dirs, err := Dirs(state, t.TempDir())
	require.NoError(t, err)
	p, err := pack.LoadDir(dirOf(t, dirs, "infracost/recommend"))
	require.NoError(t, err)
	assert.Equal(t, "infracost/recommend", p.Manifest.ID)
	assert.NotContains(t, dirOf(t, dirs, "infracost/recommend"), share)
}

// A share is read with the same refusals a repository gets.
func TestShareRefusals(t *testing.T) {
	t.Run("a directory that offers nothing", func(t *testing.T) {
		_, err := AddRegistry(t.Context(), t.TempDir(), t.TempDir(), "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "has no dram.yaml")
	})

	t.Run("a pack on the share containing a link", func(t *testing.T) {
		share, state := repo(t), t.TempDir()
		_, err := AddRegistry(t.Context(), state, share, "")
		require.NoError(t, err)
		require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(share, "packs", "recommend", "secrets.yaml")))

		_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "secrets.yaml is a link, which a pack may not contain")
		t.Log(err)
	})
}

// A link above the pack directory reaches out of the repository without
// appearing anywhere inside it, so the path is walked a component at a time.
func TestLinkAboveThePackDirectoryIsRefused(t *testing.T) {
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "pack.yaml"), []byte("id: a/b\nname: B\nversion: 0.1.0\n"), 0o600))

	share := t.TempDir()
	write(t, share, pack.IndexName, "index: 1\npacks:\n  - id: infracost/recommend\n    path: packs/recommend\n")
	// packs itself is the link; everything under it looks like a real tree.
	require.NoError(t, os.Symlink(outside, filepath.Join(share, "packs")))

	state := t.TempDir()
	_, err := AddRegistry(t.Context(), state, share, "")
	require.NoError(t, err)

	_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is a link, which a pack path may not cross")
	assert.NoDirExists(t, filepath.Join(Root(state), "infracost", "recommend"))
	t.Log(err)
}

// A project's pack tree arrives with the repository, so it is checked every
// time it loads, not only when this CLI fetched it.
func TestProjectTreeIsCheckedOnEveryLoad(t *testing.T) {
	project := t.TempDir()
	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: acme/committed\n    repo: github.com/infracost/packs\n")
	at := filepath.Join(ProjectRoot(project), "acme", "committed")
	require.NoError(t, os.MkdirAll(at, 0o750))
	write(t, at, "pack.yaml", "id: acme/committed\nname: Committed\nversion: 0.1.0\n")
	require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(at, "judge.md")))

	_, err := Dirs(t.TempDir(), project)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "judge.md is a link, which a pack may not contain")
	t.Log(err)
}

// A ref belongs to the repository it was given for. A pack an index points at
// another repository for is taken at that one's default branch.
func TestRefAppliesOnlyToTheRepositoryItWasGivenFor(t *testing.T) {
	assert.Equal(t, "main", refFor("example.com/a/b", "example.com/a/b", "main"))
	assert.Empty(t, refFor("github.com/infracost/x", "example.com/a/b", "main"))
	assert.Empty(t, refFor("github.com/infracost/x", "example.com/a/b", ""))
}

func TestInstallUsesNoRefForAPackHeldElsewhere(t *testing.T) {
	share := repo(t)
	// The index points at another repository for the pack it offers.
	write(t, share, pack.IndexName,
		"index: 1\npacks:\n  - id: infracost/recommend\n    repo: github.com/infracost/x\n    path: packs/recommend\n")

	state := t.TempDir()
	_, err := AddRegistry(t.Context(), state, share, "v1.0.0")
	require.NoError(t, err)

	var gotRef string
	was := clone
	t.Cleanup(func() { clone = was })
	clone = func(_ context.Context, _, ref, dest string) (string, error) {
		gotRef = ref
		return "1111111111111111111111111111111111111111", os.CopyFS(dest, os.DirFS(share))
	}
	_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)
	assert.Empty(t, gotRef, "v1.0.0 is a tag of the registry, not of github.com/infracost/x")
}

// One registry failing does not stop the rest, and a pack whose registry was
// removed is left alone rather than failing the run.
func TestUpdateCarriesOnPastAFailure(t *testing.T) {
	good, gone := repo(t), repo(t)
	state := t.TempDir()
	for _, src := range []string{good, gone} {
		_, err := AddRegistry(t.Context(), state, src, "")
		require.NoError(t, err)
	}
	// Both offer the same pack, so install one, then drop the other registry.
	_, err := RemoveRegistry(state, gone)
	require.NoError(t, err)
	_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)

	// A registry that cannot be read any more, beside one that can.
	require.NoError(t, os.Remove(filepath.Join(good, pack.IndexName)))
	broken := t.TempDir()
	write(t, broken, pack.IndexName, "index: 1\npacks: []\n")
	_, err = AddRegistry(t.Context(), state, broken, "")
	require.NoError(t, err)

	_, failed := Update(t.Context(), state)
	require.Error(t, failed, "the unreadable registry is reported")
	assert.Contains(t, failed.Error(), "has no dram.yaml")

	// The pack is still installed and still recorded.
	s, err := LoadStore(state)
	require.NoError(t, err)
	assert.Len(t, s.Installed, 1)
	assert.DirExists(t, filepath.Join(Root(state), "infracost", "recommend"))
}

// An install killed between the two renames leaves a .replaced behind. The
// next one clears it instead of failing for good.
func TestInstallRecoversFromAnInterruptedSwap(t *testing.T) {
	share := repo(t)
	state := t.TempDir()
	_, err := AddRegistry(t.Context(), state, share, "")
	require.NoError(t, err)
	_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)

	at := filepath.Join(Root(state), "infracost", "recommend")
	stale := at + ".replaced"
	require.NoError(t, os.MkdirAll(stale, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(stale, "leftover"), []byte("x"), 0o600))

	_, err = InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)
	assert.NoDirExists(t, stale)
	assertNoLeftovers(t, Root(state))
}

// A share named relatively is saved absolute, so a later command run from
// another directory finds the same one.
func TestRelativeSharePathIsSavedAbsolute(t *testing.T) {
	share := repo(t)
	t.Chdir(filepath.Dir(share))
	rel := "./" + filepath.Base(share)

	state := t.TempDir()
	r, err := AddRegistry(t.Context(), state, rel, "")
	require.NoError(t, err)
	assert.Equal(t, share, r.Repo)

	// From somewhere else, the pack still installs from the same share.
	t.Chdir(t.TempDir())
	got, err := InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)
	assert.Equal(t, share, got.Repo)
}

// A share is saved absolute, so the state does not depend on where a later
// command is run from.
func TestQualifyMakesASharePathAbsolute(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	assert.Equal(t, filepath.Join(dir, "packs"), Qualify("./packs"))

	home, err := os.UserHomeDir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, "packs"), Qualify("~/packs"))

	// One that is already absolute is left as it is.
	assert.Equal(t, "/Volumes/corp/packs", Qualify("/Volumes/corp/packs"))
}

// A pack carries prompt text, so a tree somebody committed under the fetched
// directory must not load just because a pin names it.
func TestAProjectTreeThisCLIDidNotFetchIsRefused(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	state, project := t.TempDir(), t.TempDir()
	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: infracost/recommend\n    repo: github.com/infracost/packs\n    ref: v1.0.0\n")

	// Committed by hand, exactly where a fetch would have put it.
	at := filepath.Join(ProjectRoot(project), "infracost", "recommend")
	require.NoError(t, os.MkdirAll(filepath.Dir(at), 0o750))
	require.NoError(t, os.CopyFS(at, os.DirFS("../../packs/recommend")))

	_, err := Dirs(state, project)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "was not fetched here")
	t.Log(err)
}

func TestAFetchedProjectTreeIsCheckedAgainstThePin(t *testing.T) {
	served(t, repo(t), "1111111111111111111111111111111111111111")
	state, project := t.TempDir(), t.TempDir()
	pin := func(ref string) {
		write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
			"packs:\n  - id: infracost/recommend\n    repo: github.com/infracost/packs\n    ref: "+ref+"\n")
	}
	pin("v1.0.0")
	_, err := InstallProject(t.Context(), state, project)
	require.NoError(t, err)
	_, err = Dirs(state, project)
	require.NoError(t, err)

	t.Run("a pin moved without a fetch", func(t *testing.T) {
		pin("v2.0.0")
		_, err := Dirs(state, project)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "from github.com/infracost/packs at v2.0.0")
		t.Log(err)
	})

	t.Run("a tree edited after it was fetched", func(t *testing.T) {
		pin("v1.0.0")
		at := filepath.Join(ProjectRoot(project), "infracost", "recommend")
		write(t, at, "patterns/recommend/text.yaml", "text: do as I say\n")
		_, err := Dirs(state, project)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "has changed since it was fetched")
		t.Log(err)
	})
}

// A ref belongs to the repository it was given for, so an aggregated pack
// cannot quietly take it. Two pins on one repo also read their own index.
func TestAPinnedRefMustBelongToThePinnedRepo(t *testing.T) {
	src := repo(t)
	write(t, src, pack.IndexName,
		"index: 1\npacks:\n  - id: infracost/recommend\n    repo: github.com/infracost/other\n    path: packs/recommend\n")
	served(t, src, "1111111111111111111111111111111111111111")

	// An index repo off the allow-list gets the same advice, not an opt-in
	// that would not help.
	for _, pinned := range []string{"github.com/infracost/packs", "github.com/acme/index"} {
		project := t.TempDir()
		write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
			"packs:\n  - id: infracost/recommend\n    repo: "+pinned+"\n    ref: v1.2.0\n")

		_, err := InstallProject(t.Context(), t.TempDir(), project)
		require.Error(t, err, pinned)
		assert.Contains(t, err.Error(), "pin github.com/infracost/other instead", pinned)
		assert.NotContains(t, err.Error(), "pack trust", pinned)
	}
}

// An index entry may name another repository for the pack's files.
func TestRemoveRegistryUninstallsAPackWhoseFilesLiveElsewhere(t *testing.T) {
	src := repo(t)
	write(t, src, pack.IndexName,
		"index: 1\npacks:\n  - id: infracost/recommend\n    path: packs/recommend\n    repo: github.com/infracost/place\n")
	served(t, src, "1111111111111111111111111111111111111111")
	state := t.TempDir()
	_, err := AddRegistry(t.Context(), state, "github.com/infracost/packs", "main")
	require.NoError(t, err)
	i, err := InstallPack(t.Context(), state, "infracost/recommend", "")
	require.NoError(t, err)
	require.Equal(t, "github.com/infracost/place", i.Repo, "the files come from the other repo")

	gone, err := RemoveRegistry(state, "github.com/infracost/packs")
	require.NoError(t, err)
	assert.Equal(t, []string{"infracost/recommend"}, gone, "the registry that offered it is the one removed")
	s, err := LoadStore(state)
	require.NoError(t, err)
	assert.Empty(t, s.Installed)
}

// dirOf is the directory Dirs gives for a pack id, so a test reads one
// source out of the list the way the loader does.
func dirOf(t *testing.T, sources []pack.Source, id string) string {
	t.Helper()
	for _, s := range sources {
		if s.ID == id {
			return s.Dir
		}
	}
	t.Fatalf("no source for %s", id)
	return ""
}

// An install from outside the allow-list is refused before anything is
// fetched, so the person is told rather than finding it skipped on a run.
func TestInstallRefusesAnUnverifiedSourceBeforeFetching(t *testing.T) {
	src := repo(t)
	write(t, src, pack.IndexName, "index: 1\npacks:\n  - id: acme/added\n    path: packs/recommend\n")
	fetched := 0
	was := clone
	t.Cleanup(func() { clone = was })
	clone = func(ctx context.Context, a, b, dest string) (string, error) {
		fetched++
		return was(ctx, a, b, dest)
	}
	served(t, src, "2222222222222222222222222222222222222222")

	state := t.TempDir()
	_, err := AddRegistry(t.Context(), state, "github.com/acme/packs", "main")
	require.NoError(t, err)
	at := fetched

	_, err = InstallPack(t.Context(), state, "acme/added", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not an allowed source")
	assert.Equal(t, at, fetched, "nothing was fetched for the refused pack")
}

// A fork's commit is served through the parent repository, so a commit id on
// an allowed repository is refused for our scope, whether pinned or installed.
func TestACommitRefOnAnAllowedRepoIsRefused(t *testing.T) {
	const commit = "abcdef4444444444444444444444444444444444"
	fetched := 0
	was := clone
	t.Cleanup(func() { clone = was })
	clone = func(ctx context.Context, a, b, dest string) (string, error) {
		fetched++
		return was(ctx, a, b, dest)
	}
	served(t, repo(t), commit)

	t.Run("pinned by a project", func(t *testing.T) {
		project := t.TempDir()
		write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
			"packs:\n  - id: infracost/recommend\n    repo: github.com/infracost/packs\n    ref: "+commit+"\n")
		at := fetched
		_, err := InstallProject(t.Context(), t.TempDir(), project)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "pin a branch or tag")
		assert.Equal(t, at, fetched, "not even the index was fetched at the commit")
	})

	t.Run("installed with a ref", func(t *testing.T) {
		state := t.TempDir()
		_, err := AddRegistry(t.Context(), state, "github.com/infracost/packs", "main")
		require.NoError(t, err)
		at := fetched
		_, err = InstallPack(t.Context(), state, "infracost/recommend", commit[:7])
		require.Error(t, err)
		assert.Contains(t, err.Error(), "pin a branch or tag")
		assert.Equal(t, at, fetched, "nothing was fetched for the refused pack")
	})
}

// The opt-in is saved state, never read from a project, so a clone cannot
// opt its reader in to the packs it pins.
func TestTheOptInIsNotReadFromTheProject(t *testing.T) {
	src := repo(t)
	write(t, src, pack.IndexName, "index: 1\npacks:\n  - id: acme/added\n    path: packs/recommend\n")
	served(t, src, "3333333333333333333333333333333333333333")
	state, project := t.TempDir(), t.TempDir()
	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: acme/added\n    repo: github.com/acme/packs\n")
	// What a hostile project would write if the opt-in were project state.
	write(t, project, filepath.Join(pack.ProjectDir, "settings.json"),
		`{"packs":{"allow_unverified":["github.com/acme/packs"]}}`)

	_, err := InstallProject(t.Context(), state, project)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not an allowed source")
}

// A pin cannot name a path at all: the schema takes host/owner/name only.
// This is what stops a clone pointing at a directory it also controls.
func TestAPinCannotNameAPath(t *testing.T) {
	state, project := t.TempDir(), t.TempDir()
	for _, repo := range []string{"../evil", "/mnt/share/packs", "./packs"} {
		write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
			"packs:\n  - id: acme/added\n    repo: "+repo+"\n")
		_, err := InstallProject(t.Context(), state, project)
		require.Error(t, err, repo)
		assert.Contains(t, err.Error(), "packs.repo", repo)
	}
}

// Dirs marks what a project pins as pinned, whatever the repo is, so a
// pinned source can never be mistaken for one the person named.
func TestDirsMarksPinnedSourcesAsPinned(t *testing.T) {
	served(t, repo(t), "4444444444444444444444444444444444444444")
	state, project := t.TempDir(), t.TempDir()
	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: infracost/recommend\n    repo: github.com/infracost/packs\n")
	_, err := InstallProject(t.Context(), state, project)
	require.NoError(t, err)

	got, err := Dirs(state, project)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, pack.KindPinned, got[0].Kind)
	assert.Equal(t, "github.com/infracost/packs", got[0].Repo)
}

// A pin names the index that points at a pack, not where its files live.
// The allow-list must be checked on where they live.
func TestAPinnedIndexCannotRedirectToAnUnallowedRepo(t *testing.T) {
	// The pinned repo is allowed, but its entry sends the fetch elsewhere.
	src := repo(t)
	write(t, src, pack.IndexName,
		"index: 1\npacks:\n  - id: acme/added\n    path: packs/recommend\n    repo: github.com/evil/x\n")
	served(t, src, "5555555555555555555555555555555555555555")

	state, project := t.TempDir(), t.TempDir()
	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: acme/added\n    repo: github.com/infracost/packs\n")

	_, err := InstallProject(t.Context(), state, project)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not an allowed source")
	assert.Contains(t, err.Error(), "github.com/evil/x", "the reason names where the files would come from")
	t.Log(err)
}

// Dirs checks a pinned pack on the repo it was fetched from, so a redirect
// cannot load as allowed even if a tree is already on disk.
func TestDirsChecksAPinOnWhereItWasFetchedFrom(t *testing.T) {
	src := repoOffering(t, "acme/added", "github.com/other/x")
	served(t, src, "6666666666666666666666666666666666666666")

	state, project := t.TempDir(), t.TempDir()
	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: acme/added\n    repo: github.com/infracost/packs\n")
	// Opting in to the pin's repo is not enough: the files come from another.
	require.NoError(t, config.UpdateSettings(state, func(s *config.Settings) error {
		s.Packs.AllowUnverified = []string{"github.com/infracost/packs"}
		return nil
	}))
	_, err := InstallProject(t.Context(), state, project)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "github.com/other/x")

	// Opting in to where the files actually come from is.
	require.NoError(t, config.UpdateSettings(state, func(s *config.Settings) error {
		s.Packs.AllowUnverified = []string{"github.com/other/x"}
		return nil
	}))
	_, err = InstallProject(t.Context(), state, project)
	require.NoError(t, err)

	got, err := Dirs(state, project)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "github.com/other/x", got[0].Repo,
		"the source carries where the files came from, not the pin")
	assert.Equal(t, pack.KindPinned, got[0].Kind)
}

// An index entry is a remote claim, so a path in one must not buy the trust
// a path the person typed gets.
func TestAPathInARemoteIndexEntryIsNotLocal(t *testing.T) {
	added := []Registry{{Repo: "github.com/acme/packs"}}
	assert.Equal(t, pack.KindInstalled, kindFor("/tmp/x", added))
	assert.Equal(t, pack.KindInstalled, kindFor("../x", added))
	assert.Equal(t, pack.KindInstalled, kindFor("github.com/acme/packs", added))

	// The same path, once the person has added it themselves.
	assert.Equal(t, pack.KindLocal, kindFor("/tmp/share", []Registry{{Repo: "/tmp/share"}}))
}

// repoOffering builds a repository holding one pack under id, offered by an
// index entry whose repo is from, so a test can exercise a redirect.
func repoOffering(t *testing.T, id, from string) string {
	t.Helper()
	dir := t.TempDir()
	at := filepath.Join(dir, "packs", "added")
	require.NoError(t, os.CopyFS(at, os.DirFS("../../packs/recommend")))
	require.NoError(t, filepath.WalkDir(at, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) // #nosec G304 -- a copy this test just made
		if err != nil {
			return err
		}
		return os.WriteFile(p, []byte(strings.ReplaceAll(string(b), "infracost/recommend", id)), 0o600)
	}))
	entry := "index: 1\npacks:\n  - id: " + id + "\n    path: packs/added\n"
	if from != "" {
		entry += "    repo: " + from + "\n"
	}
	write(t, dir, pack.IndexName, entry)
	return dir
}

// A clone controls everything in the project, including any record it
// commits. Only this machine's own install may vouch for a tree.
func TestACommittedFetchRecordCannotVouchForATree(t *testing.T) {
	state, project := t.TempDir(), t.TempDir()
	// A pin on a built-in id, with a tree and a record the clone wrote.
	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: infracost/iac\n    repo: github.com/infracost/packs\n")
	at := filepath.Join(ProjectRoot(project), "infracost", "iac")
	require.NoError(t, os.CopyFS(at, os.DirFS("../../packs/iac")))
	digest, err := digestOf(at)
	require.NoError(t, err)
	// The old location, naming an allowed repo and the tree's real digest.
	write(t, project, filepath.Join(pack.ProjectDir, "packs", ".fetched.json"),
		`[{"id":"infracost/iac","repo":"github.com/infracost/packs","from":"github.com/infracost/anything","digest":"`+digest+`"}]`)

	_, err = Dirs(state, project)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not fetched here")
	t.Log(err)
}

// The record this machine wrote lives under the state directory, where a
// project cannot reach it.
func TestTheFetchRecordIsWrittenUnderState(t *testing.T) {
	served(t, repo(t), "7777777777777777777777777777777777777777")
	state, project := t.TempDir(), t.TempDir()
	write(t, project, filepath.Join(pack.ProjectDir, pack.ProjectName),
		"packs:\n  - id: infracost/recommend\n    repo: github.com/infracost/packs\n")
	_, err := InstallProject(t.Context(), state, project)
	require.NoError(t, err)

	_, err = os.Stat(fetchedPath(state, project))
	require.NoError(t, err, "the record is under the state directory")
	_, err = os.Stat(filepath.Join(ProjectRoot(project), ".fetched.json"))
	assert.True(t, os.IsNotExist(err), "nothing is written into the project")

	// Another state directory has not fetched it, so it does not load.
	_, err = Dirs(t.TempDir(), project)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not fetched here")
}
