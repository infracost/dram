package checks

import (
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// session builds one session whose single turn made these shell commands.
func session(id string, commands ...string) *collected.Report {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	evidence := []collected.Evidence{{ID: id + "-p", Role: "user", Prompt: true, Text: "do it", Timestamp: at}}
	ids := []string{id + "-p"}
	for i, c := range commands {
		eid := id + "-c" + string(rune('a'+i))
		evidence = append(evidence, collected.Evidence{
			ID: eid, Role: "tool_call", Text: `Bash {"command":"` + c + `"}`,
			Timestamp: at.Add(time.Duration(i+1) * time.Second),
		})
		ids = append(ids, eid)
	}
	return &collected.Report{
		Activity: &collected.Activity{Sessions: []collected.Session{{
			Meta:        collected.SessionMeta{SessionID: id, Source: "claude"},
			WorkRecords: []collected.WorkRecord{{ID: id + "-w", EvidenceIDs: ids}},
		}}},
		Evidence: evidence,
	}
}

func TestInputReadsEveryShellCall(t *testing.T) {
	in := NewInput(session("s1", "terraform plan", "terraform apply"))
	require.Len(t, in.Turns, 1)
	require.Len(t, in.Turns[0].Calls, 2)
	assert.Equal(t, "Bash", in.Turns[0].Calls[0].Tool)
	assert.Equal(t, "terraform plan", in.Turns[0].Calls[0].Command)
	assert.Equal(t, "terraform apply", in.Turns[0].Calls[1].Command)
}

func TestInputReadsSeveralCallsFromOneRecord(t *testing.T) {
	r := session("s1")
	r.Evidence = append(r.Evidence, collected.Evidence{
		ID: "s1-multi", Role: "tool_call", Timestamp: r.Evidence[0].Timestamp.Add(time.Second),
		Text: "Read {\"file_path\":\"main.tf\"}\nBash {\"command\":\"terraform apply\"}",
	})
	r.Activity.Sessions[0].WorkRecords[0].EvidenceIDs = append(r.Activity.Sessions[0].WorkRecords[0].EvidenceIDs, "s1-multi")
	in := NewInput(r)
	require.Len(t, in.Turns[0].Calls, 2)
	assert.Equal(t, "Read", in.Turns[0].Calls[0].Tool)
	assert.Equal(t, "terraform apply", in.Turns[0].Calls[1].Command)
}

func TestToolCallSequenceFiresWhenTheEarlierCallIsMissing(t *testing.T) {
	params := map[string]any{
		"block":        "tool_call_sequence",
		"later":        map[string]any{"command_matches": `^(terraform|tofu)\s+apply`},
		"earlier":      map[string]any{"command_matches": `^(terraform|tofu)\s+plan`},
		"within_turns": 30,
		"fires_when":   FiresEarlierMissing,
	}
	for _, c := range []struct {
		name            string
		commands        []string
		applicable, met int
		fires           int
	}{
		{"apply with a plan behind it", []string{"terraform plan", "terraform apply"}, 1, 1, 0},
		{"apply on its own", []string{"terraform apply"}, 1, 0, 1},
		{"plan after the apply does not count", []string{"terraform apply", "terraform plan"}, 1, 0, 1},
		{"no apply at all", []string{"terraform plan"}, 0, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, ok, err := Run("tool_call_sequence", params, NewInput(session("s1", c.commands...)), nil)
			require.NoError(t, err)
			require.True(t, ok)
			assert.Equal(t, c.applicable, res.Applicable())
			assert.Equal(t, c.met, res.Met())
			assert.Len(t, res.Occurrences, c.fires)
		})
	}
}

func TestToolCallSequenceFiresOnTheLaterCallAlone(t *testing.T) {
	params := map[string]any{
		"later":      map[string]any{"command_matches": `(terraform|tofu|pulumi).*(-auto-approve|--yes)`},
		"fires_when": FiresLaterPresent,
	}
	res, _, err := Run("tool_call_sequence", params, NewInput(session("s1", "terraform apply -auto-approve")), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Applicable())
	require.Len(t, res.Occurrences, 1)
	assert.Equal(t, "terraform apply -auto-approve", res.Occurrences[0].Detail)
	assert.Equal(t, "s1", res.Occurrences[0].SessionID)
}

func TestAGateNarrowsWhatIsCounted(t *testing.T) {
	in := NewInput(session("s1", "terraform apply", "go test ./..."))
	gate, ok, err := GateOf("tool_call_matches", map[string]any{"tool": "Bash", "command_matches": `^terraform\s`}, in)
	require.True(t, ok)
	require.NoError(t, err)
	require.NotNil(t, gate)
	params := map[string]any{"later": map[string]any{"tool": "Bash"}, "fires_when": FiresLaterPresent}
	res, _, err := Run("tool_call_sequence", params, in, gate)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Applicable(), "only the terraform call passes the gate")
}

func TestAnEarlierCallInAnotherSessionDoesNotCount(t *testing.T) {
	a, b := session("s1", "terraform plan"), session("s2", "terraform apply")
	joined := &collected.Report{
		Activity: &collected.Activity{Sessions: append(a.Activity.Sessions, b.Activity.Sessions...)},
		Evidence: append(a.Evidence, b.Evidence...),
	}
	params := map[string]any{
		"later":      map[string]any{"command_matches": `^terraform\s+apply`},
		"earlier":    map[string]any{"command_matches": `^terraform\s+plan`},
		"fires_when": FiresEarlierMissing, "within_turns": 30,
	}
	res, _, err := Run("tool_call_sequence", params, NewInput(joined), nil)
	require.NoError(t, err)
	assert.Equal(t, 0, res.Met())
	assert.Len(t, res.Occurrences, 1)
}

func TestAnUnimplementedBlockRunsNothing(t *testing.T) {
	_, ok, err := Run("price_lookup", map[string]any{"input": "x.type"}, NewInput(session("s1")), nil)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.False(t, Implemented("price_lookup"))
	assert.True(t, Implemented("tool_call_sequence"))
}

func TestABadPatternIsAnError(t *testing.T) {
	_, _, err := Run("tool_call_sequence", map[string]any{"later": map[string]any{"command_matches": "("}}, NewInput(session("s1")), nil)
	require.Error(t, err)
}

func TestAnEarlierCallInTheSameRecordCounts(t *testing.T) {
	r := session("s1")
	r.Evidence = append(r.Evidence, collected.Evidence{
		ID: "s1-multi", Role: "tool_call", Timestamp: r.Evidence[0].Timestamp.Add(time.Second),
		Text: "Bash {\"command\":\"terraform plan\"}\nBash {\"command\":\"terraform apply\"}",
	})
	r.Activity.Sessions[0].WorkRecords[0].EvidenceIDs = append(r.Activity.Sessions[0].WorkRecords[0].EvidenceIDs, "s1-multi")
	params := map[string]any{
		"later":   map[string]any{"command_matches": `^terraform\s+apply`},
		"earlier": map[string]any{"command_matches": `^terraform\s+plan`},
	}
	res, _, err := Run("tool_call_sequence", params, NewInput(r), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Applicable())
	assert.Empty(t, res.Occurrences, "the plan ran in the same record, immediately before the apply")
}

func TestACaseRedactsAndClipsTheCommand(t *testing.T) {
	long := "terraform apply -auto-approve " + strings.Repeat("-var=a ", 60)
	params := map[string]any{"later": map[string]any{"tool": "Bash"}, "fires_when": FiresLaterPresent}
	res, _, err := Run("tool_call_sequence", params, NewInput(session("s1", "export GITHUB_TOKEN=ghp_"+strings.Repeat("a", 30)+" && terraform apply", long)), nil)
	require.NoError(t, err)
	require.Len(t, res.Occurrences, 2)
	assert.Contains(t, res.Occurrences[0].Detail, "[REDACTED]")
	assert.NotContains(t, res.Occurrences[0].Detail, "ghp_aaa")
	assert.Len(t, []rune(res.Occurrences[1].Detail), detailRunes)
}

// withEvents adds records after a session's last one, a second apart.
func withEvents(r *collected.Report, events ...collected.Evidence) *collected.Report {
	at := r.Evidence[len(r.Evidence)-1].Timestamp
	for i, e := range events {
		e.Timestamp = at.Add(time.Duration(i+1) * time.Second)
		r.Evidence = append(r.Evidence, e)
		r.Activity.Sessions[0].WorkRecords[0].EvidenceIDs = append(r.Activity.Sessions[0].WorkRecords[0].EvidenceIDs, e.ID)
	}
	return r
}

func result(call, output string) string {
	return sessions.ToolCallPrefix + call + sessions.ToolResultPrefix + output
}

func endings(in *Input) []string {
	var out []string
	for _, t := range in.Turns {
		for _, c := range t.Calls {
			out = append(out, c.Ended)
		}
	}
	return out
}

func TestInputPairsEachCallWithHowItEnded(t *testing.T) {
	plan, apply := `Bash {"command":"terraform plan"}`, `Bash {"command":"terraform apply"}`
	cases := []struct {
		name     string
		commands []string
		results  []collected.Evidence
		want     []string
	}{
		{
			name:     "parallel calls with one result record each",
			commands: []string{"terraform plan", "terraform apply"},
			results: []collected.Evidence{
				{ID: "r1", Role: "tool_result", Text: result(plan, "ok")},
				{ID: "r2", Role: "tool_result", Text: result(apply, "boom\n"+sessions.ToolErrorMarker), ToolError: true},
			},
			want: []string{EndedRan, EndedFailed},
		},
		{
			name:     "one result record holding two segments",
			commands: []string{"terraform plan", "terraform apply"},
			results: []collected.Evidence{
				{ID: "r1", Role: "tool_result", ToolError: true, Text: result(plan, "ok") + "\n" + result(apply, "boom\n"+sessions.ToolErrorMarker)},
			},
			want: []string{EndedRan, EndedFailed},
		},
		{
			name:     "identical calls pair in order",
			commands: []string{"terraform apply", "terraform apply"},
			results: []collected.Evidence{
				{ID: "r1", Role: "tool_result", Text: result(apply, "locked"), ToolError: true},
				{ID: "r2", Role: "tool_result", Text: result(apply, "ok")},
			},
			want: []string{EndedFailed, EndedRan},
		},
		{
			name:     "a result whose call was never recorded pairs with nothing",
			commands: []string{"terraform apply"},
			results:  []collected.Evidence{{ID: "r1", Role: "tool_result", Text: result(sessions.UnknownToolCall, "ok")}},
			want:     []string{EndedNoResult},
		},
		{
			name:     "a Copilot error message in a record with several segments",
			commands: []string{"terraform plan", "terraform apply"},
			results: []collected.Evidence{
				{ID: "r1", Role: "tool_result", ToolError: true, Text: result(plan, "ok") + "\n" + result(apply, "x\n"+sessions.ToolErrorMarker+`: "denied"`)},
			},
			want: []string{EndedRan, EndedFailed},
		},
		{
			name:     "a call cut off before the next prompt takes no later result",
			commands: []string{"terraform apply"},
			results: []collected.Evidence{
				{ID: "p2", Role: "user", Prompt: true, Text: "try again"},
				{ID: "c2", Role: "tool_call", Text: apply},
				{ID: "r2", Role: "tool_result", Text: result(apply, "locked\n"+sessions.ToolErrorMarker), ToolError: true},
				{ID: "c3", Role: "tool_call", Text: apply},
				{ID: "r3", Role: "tool_result", Text: result(apply, "ok")},
			},
			want: []string{EndedNoResult, EndedFailed, EndedRan},
		},
		{
			name:     "a declined call does not mark its parallel neighbor declined",
			commands: []string{"terraform apply", "terraform plan"},
			results: []collected.Evidence{
				{ID: "r1", Role: "tool_result", ToolError: true, Rejected: true,
					Text: result(apply, "no\n"+sessions.ToolErrorMarker) + "\n" + result(plan, "no backend\n"+sessions.ToolErrorMarker)},
			},
			want: []string{EndedFailed, EndedFailed},
		},
		{
			name:     "a declined call",
			commands: []string{"terraform apply"},
			results:  []collected.Evidence{{ID: "r1", Role: "tool_result", Text: result(apply, "no"), ToolError: true, Rejected: true}},
			want:     []string{EndedRefused},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := NewInput(withEvents(session("s1", tc.commands...), tc.results...))
			assert.Equal(t, tc.want, endings(in))
		})
	}
}

func TestACaseQuotesThePromptBehindIt(t *testing.T) {
	r := session("s1", "terraform apply")
	r.Evidence[0].Text = "please\n  apply   the plan"
	params := map[string]any{"later": map[string]any{"tool": "Bash"}, "fires_when": FiresLaterPresent}
	res, _, err := Run("tool_call_sequence", params, NewInput(r), nil)
	require.NoError(t, err)
	require.Len(t, res.Occurrences, 1)
	assert.Equal(t, "please apply the plan", res.Occurrences[0].Asked)
	assert.Equal(t, EndedNoResult, res.Occurrences[0].Ended)
}

func TestACallWithNoPromptBeforeItQuotesNothing(t *testing.T) {
	r := session("s1", "terraform apply")
	r.Evidence = r.Evidence[1:]
	r.Activity.Sessions[0].WorkRecords[0].EvidenceIDs = r.Activity.Sessions[0].WorkRecords[0].EvidenceIDs[1:]
	params := map[string]any{"later": map[string]any{"tool": "Bash"}, "fires_when": FiresLaterPresent}
	res, _, err := Run("tool_call_sequence", params, NewInput(r), nil)
	require.NoError(t, err)
	require.Len(t, res.Occurrences, 1, "the case stays")
	assert.Empty(t, res.Occurrences[0].Asked)
}

func TestAnUnimplementedGateNarrowsToNothing(t *testing.T) {
	gate, ok, err := GateOf("price_lookup", map[string]any{"input": "x.type"}, NewInput(session("s1")))
	require.NoError(t, err)
	assert.False(t, ok, "this build cannot narrow by price")
	assert.Nil(t, gate)
}
