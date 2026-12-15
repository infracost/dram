package pack_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/pack"
)

const goodIndex = `
index: 1
name: Acme packs
packs:
  - id: acme/aws-tagging
    path: packs/aws-tagging
    description: Tagging policy
  - id: other/guardrails
    repo: github.com/other/repo
    path: guardrails
`

func TestIndexDefaultsTheRepoItCameFrom(t *testing.T) {
	idx, err := pack.ParseIndex([]byte(goodIndex), "github.com/acme/packs")
	require.NoError(t, err)
	require.Len(t, idx.Packs, 2)
	assert.Equal(t, "Acme packs", idx.Name)

	// Left out, repo is the one the index was read from.
	assert.Equal(t, "github.com/acme/packs", idx.Packs[0].Repo)
	// Stated, it stands, which is what lets a registry aggregate others.
	assert.Equal(t, "github.com/other/repo", idx.Packs[1].Repo)

	e, ok := idx.Entry("other/guardrails")
	require.True(t, ok)
	assert.Equal(t, "guardrails", e.Path)

	_, ok = idx.Entry("nobody/nothing")
	assert.False(t, ok)
}

func TestIndexRefusals(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{
			name: "a format this build does not read",
			body: "index: 99\npacks: []\n",
			want: "index 99, but this CLI reads index 1",
		},
		{
			name: "no version at all",
			body: "packs: []\n",
			want: "no index version",
		},
		{
			name: "unknown field",
			body: "index: 1\npacks: []\nregistry: mine\n",
			want: `unknown field "registry"`,
		},
		{
			name: "entry with no path",
			body: "index: 1\npacks:\n  - id: a/b\n",
			want: "path",
		},
		{
			name: "id that is not org/name",
			body: "index: 1\npacks:\n  - id: tagging\n    path: p\n",
			want: "id",
		},
		{
			name: "path that leaves the repository",
			body: "index: 1\npacks:\n  - id: a/b\n    path: packs/../../etc\n",
			want: "leaves the repository",
		},
		{
			name: "the same pack listed twice",
			body: "index: 1\npacks:\n  - id: a/b\n    path: one\n  - id: a/b\n    path: two\n",
			want: "a/b is listed twice",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pack.ParseIndex([]byte(tc.body), "github.com/acme/packs")
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.Contains(t, err.Error(), pack.IndexName)
			t.Log(err)
		})
	}
}

// A version this build does not read is reported before any field is, so a
// newer index says to upgrade rather than naming a field as the fault.
func TestIndexVersionIsCheckedBeforeTheSchema(t *testing.T) {
	_, err := pack.ParseIndex([]byte("index: 99\nfuture_field: yes\npacks: []\n"), "github.com/o/p")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "index 99")
	assert.NotContains(t, err.Error(), "future_field")
}
