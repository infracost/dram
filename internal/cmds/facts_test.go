package cmds

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/render"
	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// goldenRun is the golden run, with its session facts and without them.
func goldenRun(t *testing.T) (withFacts, without []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "unreviewed.golden.json"))
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	require.Contains(t, fields, "session_facts")
	delete(fields, "session_facts")
	without, err = json.Marshal(fields)
	require.NoError(t, err)
	return raw, without
}

func drawn(t *testing.T, r *store.Run) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, render.TerminalRenderer{}.Draw(&b, r))
	return b.String()
}

func TestAnOldV2RunWithoutSessionFactsLoadsAndRenders(t *testing.T) {
	withFacts, old := goldenRun(t)
	state := t.TempDir()
	var id struct{ ID string }
	require.NoError(t, json.Unmarshal(old, &id))
	dir := filepath.Join(state, store.Dir)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, id.ID+".json"), old, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, store.LatestName), []byte(`{"schema_version":2,"run":"`+id.ID+`"}`), 0o600))

	loaded, err := store.LoadLatest(state)
	require.NoError(t, err)
	assert.Equal(t, 2, loaded.SchemaVersion)
	assert.Nil(t, loaded.SessionFacts)
	assert.Positive(t, loaded.Sessions)

	var current store.Run
	require.NoError(t, json.Unmarshal(withFacts, &current))
	require.NotEmpty(t, current.SessionFacts)
	assert.Equal(t, drawn(t, &current), drawn(t, loaded), "session facts do not change the report")
}

func TestThePluginSummaryCarriesNoSessionFacts(t *testing.T) {
	withFacts, old := goldenRun(t)
	var current, earlier store.Run
	require.NoError(t, json.Unmarshal(withFacts, &current))
	require.NoError(t, json.Unmarshal(old, &earlier))
	current.SessionFacts = map[string]collected.SessionFacts{"claude:s": {Worktree: "yes", InstructionFiles: []collected.InstructionFile{{Path: "sentinel-dir/CLAUDE.md", Load: true}}}}
	got, err := json.Marshal(summarize(&current))
	require.NoError(t, err)
	want, err := json.Marshal(summarize(&earlier))
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got))
	assert.NotContains(t, string(got), "sentinel-dir")
	assert.NotContains(t, string(got), "worktree")
}
