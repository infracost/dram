package pack_test

import (
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/packs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// addedPack writes a pack with one code-detected pattern, so a test has a
// third-party pack that would load if the policy let it.
func addedPack(t *testing.T, id string) string {
	t.Helper()
	dir := t.TempDir()
	scope, rest, _ := cutScope(id)
	write(t, dir, "pack.yaml", "id: "+id+"\nname: Added\nversion: 0.1.0\n")
	write(t, dir, filepath.Join("patterns", "watch", "pattern.yaml"),
		"id: "+scope+"/watch-"+rest+"\nversion: 1\nenabled: true\n"+
			"detection:\n  code:\n    - block: tool_call_sequence\n      id: seq\n"+
			"      later:\n        tool: Bash\n        command_matches: 'rm -rf'\n      fires_when: later_present\n")
	return dir
}

// cutScope splits a pack id into its scope and the rest.
func cutScope(id string) (scope, rest string, found bool) {
	for i := range id {
		if id[i] == '/' {
			return id[:i], id[i+1:], true
		}
	}
	return id, "", false
}

func load(t *testing.T, src pack.Source, pol pack.Policy) *pack.Set {
	t.Helper()
	set, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{src}, pol)
	require.NoError(t, err)
	return set
}

// A pack from outside the allow-list does not load, and the reason names the
// command that would let it.
func TestAnUnverifiedSourceIsSkippedWithoutAnOptIn(t *testing.T) {
	src := pack.Source{ID: "acme/added", Dir: addedPack(t, "acme/added"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}

	set := load(t, src, pack.Policy{})
	_, ok := set.Pattern("acme/watch-added")
	assert.False(t, ok, "its prompt text is not reachable")
	require.Len(t, set.Skipped(), 1)
	assert.Equal(t, "acme/added (github.com/acme/packs)", set.Skipped()[0].Source, "named by id and repo, not its directory")
	assert.Contains(t, set.Skipped()[0].Reason, "not an allowed source")
	assert.Contains(t, set.Skipped()[0].Reason, "pack trust acme/added")
}

// With the opt-in saved, the same pack loads, and stays labelled unverified.
func TestAnOptInLoadsTheSourceButDoesNotMakeItAllowed(t *testing.T) {
	src := pack.Source{ID: "acme/added", Dir: addedPack(t, "acme/added"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}

	set := load(t, src, pack.Policy{OptedIn: []string{"github.com/acme/packs"}})
	assert.Empty(t, set.Skipped())
	_, ok := set.Pattern("acme/watch-added")
	assert.True(t, ok, "its pattern is in the set")
	assert.Equal(t, pack.TrustUnverified, trustOf(t, set, "acme/added"),
		"an opt-in lets it run; it does not vouch for it")
}

// A pack from our own repository needs no opt-in.
func TestAnAllowedSourceLoadsWithoutAnOptIn(t *testing.T) {
	src := pack.Source{ID: "acme/added", Dir: addedPack(t, "acme/added"), Repo: "github.com/infracost/packs", Kind: pack.KindInstalled}

	set := load(t, src, pack.Policy{})
	assert.Empty(t, set.Skipped())
	assert.Equal(t, pack.TrustAllowed, trustOf(t, set, "acme/added"))
}

// The takeover this closes: an added registry shipping a pack that calls
// itself infracost/iac must not replace the built-in one.
func TestAnUnverifiedPackCannotTakeABuiltInID(t *testing.T) {
	src := pack.Source{ID: "infracost/iac", Dir: addedPack(t, "infracost/iac"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}

	for _, pol := range []pack.Policy{{}, {OptedIn: []string{"github.com/acme/packs"}}} {
		set := load(t, src, pol)
		require.Len(t, set.Skipped(), 1)
		assert.Contains(t, set.Skipped()[0].Reason, "reserved for packs we ship")
		_, ok := set.Pattern("infracost/watch-iac")
		assert.False(t, ok, "the added pack's prompt text is not reachable")
		assert.Equal(t, pack.TrustBuiltin, trustOf(t, set, "infracost/iac"),
			"the built-in pack is still the one in the set")
	}
}

// A look-alike id is refused for the same reason as an exact takeover.
func TestAnUnverifiedPackCannotClaimTheReservedScope(t *testing.T) {
	src := pack.Source{ID: "infracost/iac-pro", Dir: addedPack(t, "infracost/iac-pro"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}

	set := load(t, src, pack.Policy{OptedIn: []string{"github.com/acme/packs"}})
	require.Len(t, set.Skipped(), 1)
	assert.Contains(t, set.Skipped()[0].Reason, "reserved for packs we ship")
}

// A managed allow entry loads a pack with no opt-in and no label.
func TestAManagedAllowEntryMakesASourceAllowed(t *testing.T) {
	src := pack.Source{ID: "acme/added", Dir: addedPack(t, "acme/added"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}

	set := load(t, src, pack.Policy{Allow: []string{"github.com/acme/*"}})
	assert.Empty(t, set.Skipped())
	assert.Equal(t, pack.TrustAllowed, trustOf(t, set, "acme/added"))
}

// block_added beats both the managed allow-list and any opt-in.
func TestABlockedMachineSkipsEveryAddedPack(t *testing.T) {
	src := pack.Source{ID: "acme/added", Dir: addedPack(t, "acme/added"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}
	pol := pack.Policy{
		Allow: []string{"github.com/acme/*"}, OptedIn: []string{"github.com/acme/packs"},
		BlockAdded: true, BlockedBy: "/etc/dram/managed-settings.json",
	}

	set := load(t, src, pol)
	require.Len(t, set.Skipped(), 1)
	assert.Contains(t, set.Skipped()[0].Reason, "blocked by managed settings")
	assert.Contains(t, set.Skipped()[0].Reason, "/etc/dram/managed-settings.json",
		"the reason names the file, so the person knows it was not their decision")
	assert.NotContains(t, set.Skipped()[0].Reason, "pack trust",
		"no command would help, so none is offered")
	assert.NotEmpty(t, set.Packs(), "the built-in packs still load")
}

// A bare repo entry covers every pack it ships; repo@id covers one.
func TestOptInGrain(t *testing.T) {
	one := pack.Source{ID: "acme/one", Dir: addedPack(t, "acme/one"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}
	two := pack.Source{ID: "acme/two", Dir: addedPack(t, "acme/two"), Repo: "github.com/acme/packs", Kind: pack.KindInstalled}

	for _, c := range []struct {
		name    string
		optedIn []string
		skipped int
	}{
		{"a bare repo covers both", []string{"github.com/acme/packs"}, 0},
		{"repo@id covers only the one named", []string{"github.com/acme/packs@acme/one"}, 1},
		{"another repo covers neither", []string{"github.com/other/packs"}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			set, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{one, two}, pack.Policy{OptedIn: c.optedIn})
			require.NoError(t, err)
			assert.Len(t, set.Skipped(), c.skipped)
		})
	}
}

// A directory the person named is as trustworthy as they are.
func TestALocalDirectoryNeedsNoOptIn(t *testing.T) {
	dir := addedPack(t, "acme/added")

	set := load(t, pack.Source{ID: dir, Dir: dir, Kind: pack.KindLocal}, pack.Policy{})
	assert.Empty(t, set.Skipped())
	assert.Equal(t, pack.TrustAllowed, trustOf(t, set, "acme/added"))
}

// A pinned source is checked as pinned however its repo is spelled, so a
// committed pin naming a path cannot buy itself a local source's trust.
func TestAPinnedPathIsNotALocalSource(t *testing.T) {
	dir := addedPack(t, "acme/added")

	for _, repo := range []string{"../evil", "/mnt/share/packs", "./packs"} {
		set := load(t, pack.Source{ID: "acme/added", Dir: dir, Repo: repo, Kind: pack.KindPinned}, pack.Policy{})
		require.Len(t, set.Skipped(), 1, repo)
		assert.Contains(t, set.Skipped()[0].Reason, "not an allowed source", repo)
	}
}

// The allow-list matches a path segment at a time, so a look-alike org is
// not covered by ours.
func TestTheAllowListDoesNotReachALookAlikeOrg(t *testing.T) {
	src := pack.Source{ID: "acme/added", Dir: addedPack(t, "acme/added"), Repo: "github.com/infracost-evil/packs", Kind: pack.KindInstalled}

	set := load(t, src, pack.Policy{})
	require.Len(t, set.Skipped(), 1)
	assert.Contains(t, set.Skipped()[0].Reason, "not an allowed source")
}

// GitHub serves a fork's commits through the parent repository, so a commit
// id from an allowed repository proves no review. A branch or tag does.
func TestACommitRefFromAnAllowedRepoIsNotAllowed(t *testing.T) {
	for _, c := range []struct {
		name, ref string
		trust     pack.Trust
	}{
		{"default branch", "", pack.TrustAllowed},
		{"branch", "main", pack.TrustAllowed},
		{"tag", "v1.2.0", pack.TrustAllowed},
		{"full commit id", "0123456789abcdef0123456789abcdef01234567", pack.TrustUnverified},
		{"short commit id", "0123abc", pack.TrustUnverified},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := pack.Source{ID: "acme/added", Repo: "github.com/infracost/dram-packs", Ref: c.ref, Kind: pack.KindPinned}
			assert.Equal(t, c.trust, pack.Policy{}.TrustOf(src))
		})
	}
}

// A commit-pinned pack in our scope is refused even with an opt-in, and the
// reason says to pin a branch or tag.
func TestACommitPinnedPackInOurScopeIsRefused(t *testing.T) {
	src := pack.Source{
		ID: "infracost/iac", Dir: addedPack(t, "infracost/iac"), Repo: "github.com/infracost/dram-packs",
		Ref: "0123456789abcdef0123456789abcdef01234567", Kind: pack.KindPinned,
	}

	set := load(t, src, pack.Policy{OptedIn: []string{"github.com/infracost/dram-packs"}})
	require.Len(t, set.Skipped(), 1)
	assert.Contains(t, set.Skipped()[0].Reason, "pin a branch or tag")
	assert.Equal(t, pack.TrustBuiltin, trustOf(t, set, "infracost/iac"), "the built-in pack is still the one in the set")
}

// Outside our scope, an opt-in loads a commit-pinned pack, labelled unverified.
func TestAnOptInLoadsACommitPinnedPackAsUnverified(t *testing.T) {
	src := pack.Source{ID: "acme/added", Dir: addedPack(t, "acme/added"), Repo: "github.com/infracost/dram-packs", Ref: "0123abc", Kind: pack.KindPinned}

	set := load(t, src, pack.Policy{})
	require.Len(t, set.Skipped(), 1, "no opt-in, so it is skipped")
	assert.Contains(t, set.Skipped()[0].Reason, "pin a branch or tag")
	assert.Contains(t, set.Skipped()[0].Reason, "pack trust acme/added", "an opt-in would also load it")

	set = load(t, src, pack.Policy{OptedIn: []string{"github.com/infracost/dram-packs"}})
	assert.Empty(t, set.Skipped())
	assert.Equal(t, pack.TrustUnverified, trustOf(t, set, "acme/added"))
}

func trustOf(t *testing.T, set *pack.Set, id string) pack.Trust {
	t.Helper()
	for _, p := range set.Packs() {
		if p.Manifest.ID == id {
			return p.Trust
		}
	}
	t.Fatalf("no pack %s in the set", id)
	return ""
}
