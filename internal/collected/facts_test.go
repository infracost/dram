package collected

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A report saved before sessions had facts loads with none and saves the
// same way; one with facts keeps them.
func TestSessionFactsAreOptional(t *testing.T) {
	old := `{"activity":{"window":{"end":"2026-09-08T00:00:00Z","start":"2026-09-01T00:00:00Z"},"sessions":[{"meta":{"cwd":"/repo","session_id":"claude:s","subagent":false},"title":"t","tokens":{},"work_records":[]}]},"evidence":[],"usage":[]}`
	var r Report
	require.NoError(t, json.Unmarshal([]byte(old), &r))
	assert.Nil(t, r.Activity.Sessions[0].Facts)
	b, err := json.Marshal(r)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "facts")

	r.Activity.Sessions[0].Facts = []Fact{{ID: "claude:u:hook_run", Kind: FactHookRun, Trigger: "PreToolUse", Ref: &Ref{Path: "/p", Line: 3}}}
	b, err = json.Marshal(r)
	require.NoError(t, err)
	var back Report
	require.NoError(t, json.Unmarshal(b, &back))
	assert.Equal(t, r.Activity.Sessions[0].Facts, back.Activity.Sessions[0].Facts)
	assert.True(t, strings.Contains(string(b), `"facts":[{"id":"claude:u:hook_run","kind":"hook_run"`))
}
