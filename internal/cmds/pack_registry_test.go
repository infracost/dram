package cmds_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/cmds"
	"github.com/infracost/dram/internal/registry"
)

// packRun runs one pack command against a state directory of its own.
func packRun(t *testing.T, state string, args ...string) (string, error) {
	t.Helper()
	cmd := cmds.Root()
	cmd.SilenceUsage = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(append([]string{"--state-dir", state}, args...))
	err := cmd.Execute()
	return out.String(), err
}

// A state directory nothing has been added to says so, rather than failing or
// printing nothing at all.
func TestPackCommandsOnAnEmptyStateDirectory(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		args       []string
	}{
		{name: "list", args: []string{"pack", "list"}, want: "infracost/recommend               0.1.0  built in"},
		{name: "search", args: []string{"pack", "search"}, want: "Nothing on offer"},
		{name: "registry list", args: []string{"pack", "registry", "list"}, want: "No registries added"},
		{name: "registry show", args: []string{"pack", "registry", "show"}, want: "No registries added"},
		{name: "update", args: []string{"pack", "update"}, want: "already up to date"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := packRun(t, t.TempDir(), tc.args...)
			require.NoError(t, err)
			assert.Contains(t, out, tc.want)
		})
	}
}

// Nothing reaches the network before the arguments are known to be good.
func TestPackCommandsRefuseBadArgumentsWithoutFetching(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		args       []string
	}{
		{
			name: "an ssh remote",
			args: []string{"pack", "registry", "add", "git@github.com:acme/packs.git"},
			want: "is not a repository name, which is host/owner/name",
		},
		{
			name: "a transport that runs a command",
			args: []string{"pack", "registry", "add", "ext::sh -c id"},
			want: "is not a repository name, which is host/owner/name",
		},
		{
			name: "a ref that could be a git option",
			args: []string{"pack", "registry", "add", "example.com/acme/packs", "--ref", "--upload-pack=id"},
			want: "is not a branch, tag or commit",
		},
		{
			name: "installing with no registry added",
			args: []string{"pack", "install", "acme/nothing"},
			want: "because none has been added",
		},
		{
			name: "removing a registry that was never added",
			args: []string{"pack", "registry", "remove", "example.com/acme/packs"},
			want: "has not been added",
		},
		{
			name: "uninstalling a pack that is not installed",
			args: []string{"pack", "uninstall", "acme/nothing"},
			want: "is not installed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := packRun(t, t.TempDir(), tc.args...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

// An installed pack is loaded beside the ones built in, and listed from the
// saved state without any network request.
func TestInstalledPacksLoadBesideTheBuiltInOnes(t *testing.T) {
	state := t.TempDir()
	at := filepath.Join(state, "packs", "infracost", "iac")
	require.NoError(t, os.MkdirAll(filepath.Dir(at), 0o750))
	require.NoError(t, os.CopyFS(at, os.DirFS(filepath.Join("..", "..", "packs", "iac"))))
	require.NoError(t, os.WriteFile(filepath.Join(state, "packs.json"), []byte(`{
      "registries": [{"repo":"example.com/acme/packs","ref":"main","sha":"336cc8f","name":"Acme packs",
        "packs":[{"id":"infracost/iac","path":"packs/iac","repo":"example.com/acme/packs","description":"Terraform patterns"}],
        "fetched":"2026-11-23T09:00:00Z"}],
      "installed": [{"id":"infracost/iac","repo":"example.com/acme/packs","ref":"main","sha":"336cc8f",
        "version":"0.3.0","installed":"2026-11-23T09:00:00Z"}]
    }`), 0o600))

	out, err := packRun(t, state, "pack", "show")
	require.NoError(t, err)
	// Every listing pads the id to one shared column, so two of them read
	// as one set of columns rather than each lining up only with itself.
	assert.Contains(t, out, "infracost/iac                     0.3.0", "the installed pack")
	assert.Contains(t, out, "infracost/recommend               0.1.0", "and the one built in")
	assert.Contains(t, out, "Tag what it creates", "named by its own words, not its blocks")
	assert.NotContains(t, out, "detection.model", "the wiring is behind --blocks")

	out, err = packRun(t, state, "pack", "show", "--blocks")
	require.NoError(t, err)
	assert.Contains(t, out, "detection.model")

	out, err = packRun(t, state, "pack", "list")
	require.NoError(t, err)
	assert.Contains(t, out, "infracost/iac                     0.3.0  example.com/acme/packs at main (336cc8f)")

	out, err = packRun(t, state, "pack", "search", "terraform")
	require.NoError(t, err)
	assert.Contains(t, out, "example.com/acme/packs\n  infracost/iac", "nested under the registry it comes from")
	assert.Contains(t, out, "[installed]")

	out, err = packRun(t, state, "pack", "search", "nothing matches this")
	require.NoError(t, err)
	assert.Contains(t, out, "Nothing on offer")
}

// validate runs the checks only a whole set can make, not just the per-file
// ones: a pattern id the pack id does not scope is refused.
func TestValidateRunsTheSetChecks(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "packs", "recommend"))))
	swap(t, filepath.Join(dir, "pack.yaml"), "id: infracost/recommend", "id: example/x")
	swap(t, filepath.Join(dir, "patterns", "recommend", "pattern.yaml"), "id: infracost/recommend", "id: other/y")

	_, err := packRun(t, t.TempDir(), "pack", "validate", dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "id other/y is not scoped by the pack id example/x")
}

// A directory is read beside the built-in packs, so a pattern reusing one of
// them resolves instead of being refused.
func TestShowDirResolvesReuseAgainstTheBuiltInPacks(t *testing.T) {
	dir := filepath.Join("..", "pack", "testdata", "reuser")
	out, err := packRun(t, t.TempDir(), "pack", "show", "--dir", dir)
	require.NoError(t, err)
	assert.Contains(t, out, "reuses infracost/recommend")
	// Only the directory asked for is shown; the rest were loaded to resolve.
	assert.NotContains(t, out, "infracost/recommend 0.1.0")
}

func swap(t *testing.T, path, from, to string) {
	t.Helper()
	b, err := os.ReadFile(path) // #nosec G304 -- a path this test made
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(b), from, to, 1)), 0o600))
}

// Each registry is a heading with the packs it offers under it, so a pack is
// read with the repository it would be taken from.
func TestRegistryShowNestsEachRegistrysPacksUnderIt(t *testing.T) {
	dir := t.TempDir()
	saved := `{"registries":[
		{"repo":"github.com/acme/packs","name":"Acme","packs":[
			{"id":"acme/one","path":"packs/one","repo":"github.com/acme/packs","description":"The first one"},
			{"id":"acme/two","path":"packs/two","repo":"github.com/acme/packs","description":"The second one"}]},
		{"repo":"github.com/other/packs","ref":"next","packs":[
			{"id":"other/three","path":"packs/three","repo":"github.com/other/packs","description":"The third one"}]}],
		"installed":[{"id":"acme/two","version":"1.0.0","repo":"github.com/acme/packs","sha":"abc"}]}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, registry.StoreName), []byte(saved), 0o600))
	out, err := packRun(t, dir, "pack", "registry", "show")
	require.NoError(t, err)
	assert.Contains(t, out, "github.com/acme/packs  Acme, 2 packs\n  acme/one")
	assert.Contains(t, out, "github.com/other/packs  1 pack at next\n  other/three")
	assert.Contains(t, out, "acme/two")
	assert.Contains(t, out, "[installed]")
}

// The refusals tell the person to run `dram pack trust <pack-id>` for a pack
// that is not installed yet. That command has to accept it.
func TestPackTrustAcceptsTheIDTheRefusalNames(t *testing.T) {
	saved := `{"registries":[
		{"repo":"github.com/acme/packs","name":"Acme","packs":[
			{"id":"acme/one","path":"packs/one","repo":"github.com/acme/packs"},
			{"id":"acme/two","path":"packs/two","repo":"github.com/acme/packs"}]}],
		"installed":[]}`

	for _, tc := range []struct {
		name, arg, want string
		all             bool
	}{
		{name: "an offered pack, not installed", arg: "acme/one", want: "github.com/acme/packs@acme/one"},
		{name: "every pack a repository ships", arg: "acme/one", all: true, want: "github.com/acme/packs"},
		{name: "a repository named directly", arg: "github.com/acme/packs", want: "github.com/acme/packs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, registry.StoreName), []byte(saved), 0o600))
			args := []string{"pack", "trust", tc.arg}
			if tc.all {
				args = append(args, "--all")
			}
			out, err := packRun(t, dir, args...)
			require.NoError(t, err)
			assert.Contains(t, out, "Trusted "+tc.want)

			b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
			require.NoError(t, err)
			assert.Contains(t, string(b), tc.want)
		})
	}
}

// An argument that is neither an offered pack, an installed one, nor a
// repository says so rather than saving something meaningless.
func TestPackTrustRefusesSomethingItCannotResolve(t *testing.T) {
	_, err := packRun(t, t.TempDir(), "pack", "trust", "nonsense")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a pack an added registry offers")
}

// A pack a project pins from a repository this machine never added is not
// in any store, so repo@id names both halves directly.
func TestPackTrustAcceptsRepoAtIDForAPackNoRegistryOffers(t *testing.T) {
	dir := t.TempDir()
	out, err := packRun(t, dir, "pack", "trust", "github.com/acme/packs@acme/pinned")
	require.NoError(t, err)
	assert.Contains(t, out, "Trusted github.com/acme/packs@acme/pinned")

	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	require.NoError(t, err)
	assert.Contains(t, string(b), "github.com/acme/packs@acme/pinned")
}

// The refusal for an unresolvable id says how to name it in full, rather
// than leaving the person with no way forward.
func TestPackTrustSaysHowToNameAPackItCannotResolve(t *testing.T) {
	_, err := packRun(t, t.TempDir(), "pack", "trust", "acme/pinned")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "<repo>@acme/pinned")
}
