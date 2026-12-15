package cmds

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReportReadsTheSavedRun(t *testing.T) {
	dir := t.TempDir()
	history := codexFixture(t, dir)
	state := filepath.Join(dir, "state")
	mustExecute(t, state, "config", "set", "agents.codex.locations", history)
	mustExecute(t, state, "run", "--days", "30")
	var got store.Run
	require.NoError(t, json.Unmarshal([]byte(mustExecute(t, state, "report", "--json")), &got))
	assert.Equal(t, store.SchemaVersion, got.SchemaVersion)
	assert.NotEmpty(t, got.ID)
	assert.Equal(t, 1, got.Sessions)
}
