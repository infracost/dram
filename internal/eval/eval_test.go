package eval

import (
	"encoding/json"
	"testing"
	"testing/fstest"

	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// write is a file system holding one named file.
func write(_ *testing.T, name, body string) (fstest.MapFS, string) {
	return fstest.MapFS{name: &fstest.MapFile{Data: []byte(body)}}, name
}

func TestACodeCaseReadsAsAStage(t *testing.T) {
	fsys, path := write(t, "cases.jsonl", `{"id":"pos-1","packet":"fixtures/a.json","expect":"seen","why":"plan then apply"}
{"id":"neg-1","packet":"fixtures/b.json","expect":"none","why":"nothing applied"}
`)
	cases, err := LoadCases(fsys, path)
	require.NoError(t, err)
	require.Len(t, cases, 2)
	assert.Equal(t, StageSeen, cases[0].Expect.Stage)
	assert.Nil(t, cases[0].Expect.Proposes)
	assert.Equal(t, "fixtures/a.json", cases[0].Packet)
	assert.Equal(t, "plan then apply", cases[0].Why)
	assert.Equal(t, StageNone, cases[1].Expect.Stage)
}

func TestAModelCaseReadsAsAProposal(t *testing.T) {
	fsys, path := write(t, "cases.jsonl", `{"id":"pos-1","packet":"fixtures/a.json","expect":{"proposes":{"kind":"script","signal":"redo"}},"why":"reran"}
{"id":"neg-1","packet":"fixtures/b.json","expect":{"proposes":"nothing"},"why":"under the threshold"}
`)
	cases, err := LoadCases(fsys, path)
	require.NoError(t, err)
	require.Len(t, cases, 2)
	require.NotNil(t, cases[0].Expect.Proposes)
	assert.Equal(t, "script", cases[0].Expect.Proposes.Kind)
	assert.Equal(t, "redo", cases[0].Expect.Proposes.Signal)
	assert.Empty(t, cases[0].Expect.Stage)
	require.NotNil(t, cases[1].Expect.Proposes)
	assert.True(t, cases[1].Expect.Proposes.Nothing)
}

func TestAnExpectRoundTrips(t *testing.T) {
	for _, body := range []string{`"seen"`, `"continuous"`, `{"proposes":"nothing"}`, `{"proposes":{"kind":"script","signal":"redo"}}`} {
		t.Run(body, func(t *testing.T) {
			var e Expect
			require.NoError(t, json.Unmarshal([]byte(body), &e))
			out, err := json.Marshal(e)
			require.NoError(t, err)
			assert.JSONEq(t, body, string(out))
		})
	}
}

func TestACaseTheRunnerCannotJudgeIsAnError(t *testing.T) {
	for name, line := range map[string]string{
		"unknown stage":   `{"id":"a","packet":"f.json","expect":"established"}`,
		"unknown kind":    `{"id":"a","packet":"f.json","expect":{"proposes":"something"}}`,
		"half a proposal": `{"id":"a","packet":"f.json","expect":{"proposes":{"kind":"script"}}}`,
		"no id":           `{"packet":"f.json","expect":"seen"}`,
		"no packet":       `{"id":"a","expect":"seen"}`,
		"no expect":       `{"id":"a","packet":"f.json"}`,
		"not json":        `{"id":`,
	} {
		t.Run(name, func(t *testing.T) {
			fsys, path := write(t, "cases.jsonl", line+"\n")
			_, err := LoadCases(fsys, path)
			require.Error(t, err)
		})
	}
}

func TestABlankLineIsNotACase(t *testing.T) {
	fsys, path := write(t, "cases.jsonl", "\n{\"id\":\"a\",\"packet\":\"f.json\",\"expect\":\"seen\"}\n\n")
	cases, err := LoadCases(fsys, path)
	require.NoError(t, err)
	assert.Len(t, cases, 1)
}

func TestAFixtureIsACollectedReport(t *testing.T) {
	fsys, path := write(t, "a.json", `{"activity":{"window":{"start":"2026-09-01T00:00:00Z","end":"2026-09-02T00:00:00Z"},"sessions":[{"meta":{"session_id":"s1"}}]},"evidence":[],"usage":[]}`)
	r, err := LoadFixture(fsys, path)
	require.NoError(t, err)
	require.NotNil(t, r.Activity)
	assert.Len(t, r.Activity.Sessions, 1)
}

func TestAMisspelledFixtureFieldIsAnError(t *testing.T) {
	fsys, path := write(t, "a.json", `{"activty":{}}`)
	_, err := LoadFixture(fsys, path)
	require.Error(t, err)
}

func TestTheStageOfAFinding(t *testing.T) {
	assert.Equal(t, StageNone, StageOf(nil))
	assert.Equal(t, StageSeen, StageOf(&store.Recommendation{Status: store.Met}))
	assert.Equal(t, StageOpportunity, StageOf(&store.Recommendation{Status: store.Opportunity}))
	assert.Equal(t, StageContinuous, StageOf(&store.Recommendation{Status: store.Opportunity, HeldBy: []string{"deny"}}), "a mechanism in place now outranks a past miss")
}
