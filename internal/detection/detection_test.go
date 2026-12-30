package detection_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/detection"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/packs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// model records the patterns it was asked to propose for, and answers with
// what answer says.
type model struct {
	asked []string
	// shared are the patterns each call judged.
	shared [][]string
	blocks []map[string]any
	answer []store.Recommendation
	err    error
}

func (m *model) Usage() collected.RunUsage { return collected.RunUsage{} }

func (m *model) ProposeAll(_ context.Context, in []detection.Included) (map[string][]store.Recommendation, error) {
	ids, out := []string{}, map[string][]store.Recommendation{}
	for _, one := range in {
		id := one.Pattern.Manifest.ID
		m.asked = append(m.asked, id)
		m.blocks = append(m.blocks, one.Pattern.ModelBlock())
		ids, out[id] = append(ids, id), slices.Clone(m.answer)
	}
	m.shared = append(m.shared, ids)
	return out, m.err
}

func embedded(t *testing.T) *pack.Set {
	t.Helper()
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	require.NoError(t, err)
	return set
}

func TestCheckingAlonePropsesNothing(t *testing.T) {
	run := detection.Checked(embedded(t), nil, nil, time.Now())
	for _, r := range run.Recommendations {
		assert.Empty(t, r.ItemID, "a model block is only run by Proposed")
	}
}

func TestAModelIsAskedOnlyForPatternsWithAModelBlock(t *testing.T) {
	m := &model{answer: []store.Recommendation{{ItemID: "rec-a", Name: "A prs script"}}}
	proposed, err := detection.Proposed(t.Context(), embedded(t), m)
	require.NoError(t, err)

	assert.Equal(t, []string{"infracost/recommend"}, m.asked, "only the recommend pattern has detection.model")
	require.Len(t, m.blocks, 1)
	assert.Equal(t, "propose", m.blocks[0]["block"], "the block is the pattern's, as written")

	var got *store.Recommendation
	for i := range proposed {
		if proposed[i].ItemID == "rec-a" {
			got = &proposed[i]
		}
	}
	require.NotNil(t, got, "what the model proposed comes back stamped")
	assert.Equal(t, "infracost/recommend", got.PackID)
	assert.Equal(t, "infracost/recommend", got.PatternID)
	assert.NotEmpty(t, got.PackVersion)
	assert.Equal(t, store.Opportunity, got.Status, "a proposal with no status is an opportunity")
	assert.True(t, got.Preview, "the recommend pattern is preview, so its proposals are")
}

func TestAFailedProposalIsNamedAndProposesNothing(t *testing.T) {
	m := &model{err: errors.New("the agent would not start")}
	proposed, err := detection.Proposed(t.Context(), embedded(t), m)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "infracost/recommend")
	assert.Equal(t, []string{"infracost/recommend"}, m.asked)
	assert.Empty(t, proposed, "nothing replaces what the last call proposed")
}

// Built-in packs are asked before added ones, whatever the id order, so an
// added pack cannot reserve the budget a core call needed.
func TestBuiltInPacksAreAskedFirst(t *testing.T) {
	// The real model pack under a third-party id. aaa sorts before
	// infracost, so id order alone would ask it first.
	dir := renamedPack(t, "../../packs/recommend", "infracost/recommend", "aaa/added")

	set, err := pack.LoadAll(packs.FS(), packs.Roots,
		[]pack.Source{{ID: "aaa/added", Dir: dir, Repo: "github.com/acme/packs", Kind: pack.KindInstalled}},
		pack.Policy{OptedIn: []string{"github.com/acme/packs"}})
	require.NoError(t, err)
	require.Empty(t, set.Skipped())

	m := &model{}
	_, err = detection.Proposed(t.Context(), set, m)
	require.NoError(t, err)
	require.Len(t, m.asked, 2)
	assert.Equal(t, "infracost/recommend", m.asked[0], "the core pack is asked before the added one")
	assert.Equal(t, "aaa/added", m.asked[1])
	assert.Equal(t, [][]string{{"infracost/recommend"}, {"aaa/added"}}, m.shared, "an added pack has a call of its own")
}

// An added pack's model patterns share calls of at most 8, so a pack of 9
// reads its history twice, not 9 times. Two added packs never share one.
func TestEachAddedPackSharesCallsForItsPatterns(t *testing.T) {
	dir := renamedPack(t, "../../packs/recommend", "infracost/recommend", "aaa/added")
	want := []string{}
	for i := 1; i <= 8; i++ {
		name := "p" + strconv.Itoa(i)
		copied := filepath.Join(dir, "patterns", name)
		require.NoError(t, os.CopyFS(copied, os.DirFS(filepath.Join(dir, "patterns", "recommend"))))
		yaml := filepath.Join(copied, "pattern.yaml")
		b, err := os.ReadFile(yaml) // #nosec G304 -- a copy this test just made
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(yaml, []byte(strings.Replace(string(b), "id: aaa/added", "id: aaa/"+name, 1)), 0o600))
		want = append(want, "aaa/"+name)
	}
	other := renamedPack(t, "../../packs/recommend", "infracost/recommend", "bbb/other")

	set, err := pack.LoadAll(packs.FS(), packs.Roots, []pack.Source{
		{ID: "aaa/added", Dir: dir, Repo: "github.com/acme/packs", Kind: pack.KindInstalled},
		{ID: "bbb/other", Dir: other, Repo: "github.com/acme/packs", Kind: pack.KindInstalled},
	}, pack.Policy{OptedIn: []string{"github.com/acme/packs"}})
	require.NoError(t, err)
	require.Empty(t, set.Skipped())

	m := &model{}
	_, err = detection.Proposed(t.Context(), set, m)
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"infracost/recommend"}, want, {"aaa/added"}, {"bbb/other"}}, m.shared)
}

// A call reads the widest window any of its patterns asks for, so a pattern
// that asks for a different window has a call apart.
func TestOnlyPatternsThatAskAlikeShareACall(t *testing.T) {
	dir := renamedPack(t, "../../packs/recommend", "infracost/recommend", "aaa/added")
	wide := filepath.Join(dir, "patterns", "wide")
	require.NoError(t, os.CopyFS(wide, os.DirFS(filepath.Join(dir, "patterns", "recommend"))))
	yaml := filepath.Join(wide, "pattern.yaml")
	b, err := os.ReadFile(yaml) // #nosec G304 -- a copy this test just made
	require.NoError(t, err)
	edited := strings.NewReplacer("id: aaa/added", "id: aaa/wide", "window_days: 14", "window_days: 90").Replace(string(b))
	require.NoError(t, os.WriteFile(yaml, []byte(edited), 0o600))

	set, err := pack.LoadAll(packs.FS(), packs.Roots,
		[]pack.Source{{ID: "aaa/added", Dir: dir, Repo: "github.com/acme/packs", Kind: pack.KindInstalled}},
		pack.Policy{OptedIn: []string{"github.com/acme/packs"}})
	require.NoError(t, err)
	require.Empty(t, set.Skipped())

	m := &model{}
	_, err = detection.Proposed(t.Context(), set, m)
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"infracost/recommend"}, {"aaa/added"}, {"aaa/wide"}}, m.shared)
}

func TestCheckedSavesWhereEachPackCameFrom(t *testing.T) {
	dir := renamedPack(t, "../../packs/recommend", "infracost/recommend", "aaa/added")
	for _, kind := range []pack.Kind{pack.KindInstalled, pack.KindPinned, pack.KindLocal} {
		t.Run(string(kind), func(t *testing.T) {
			set, err := pack.LoadAll(packs.FS(), packs.Roots,
				[]pack.Source{{ID: "aaa/added", Dir: dir, Repo: "github.com/acme/packs", Kind: kind}},
				pack.Policy{OptedIn: []string{"github.com/acme/packs"}})
			require.NoError(t, err)
			require.Empty(t, set.Skipped())

			kinds := map[string]string{}
			for _, p := range detection.Checked(set, nil, nil, time.Now()).Packs {
				kinds[p.ID] = p.Kind
			}
			assert.Equal(t, string(kind), kinds["aaa/added"])
			assert.Equal(t, "builtin", kinds["infracost/iac"])
		})
	}
}

// renamedPack copies a pack and rewrites its id, so a test has a valid
// third-party pack without a second copy of the real one in testdata.
func renamedPack(t *testing.T, src, was, now string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(src)))
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) // #nosec G304 -- a copy this test just made
		if err != nil {
			return err
		}
		return os.WriteFile(p, []byte(strings.ReplaceAll(string(b), was, now)), 0o600)
	}))
	return dir
}

// applies builds n sessions that each apply terraform with no plan first.
func applies(n int) *collected.Report {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	r := &collected.Report{Activity: &collected.Activity{}}
	for i := range n {
		id := "s" + strconv.Itoa(i)
		r.Evidence = append(r.Evidence,
			collected.Evidence{ID: id + "-p", Role: "user", Prompt: true, Text: "ship it", Timestamp: at},
			collected.Evidence{ID: id + "-c", Role: "tool_call", Text: `Bash {"command":"terraform apply"}`, Timestamp: at.Add(time.Second)},
		)
		r.Activity.Sessions = append(r.Activity.Sessions, collected.Session{
			Meta:        collected.SessionMeta{SessionID: id, Source: "claude"},
			WorkRecords: []collected.WorkRecord{{ID: id + "-w", EvidenceIDs: []string{id + "-p", id + "-c"}}},
		})
	}
	return r
}

func planBeforeApply(t *testing.T, run *store.Run) store.Recommendation {
	t.Helper()
	for _, f := range run.Recommendations {
		if f.PatternID == "infracost/plan-before-apply" {
			return f
		}
	}
	t.Fatal("plan-before-apply made no record")
	return store.Recommendation{}
}

func windowed(r *collected.Report) *collected.Report {
	r.Activity.Window.Start = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	r.Activity.Window.End = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	return r
}

func TestACaseQuotesOnlyAPromptInTheWindow(t *testing.T) {
	cases := []struct {
		name   string
		change func(r *collected.Report)
		want   string
	}{
		{"a prompt in the window", func(*collected.Report) {}, "ship it"},
		{"whitespace the quote normalizes", func(r *collected.Report) { r.Evidence[0].Text = "ship\n   it " }, "ship it"},
		{"a prompt outside the window", func(r *collected.Report) { r.Activity.Window.Start = r.Evidence[1].Timestamp }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := windowed(applies(1))
			tc.change(r)
			f := planBeforeApply(t, detection.Checked(embedded(t), r, nil, time.Now()))
			require.Len(t, f.Checks[0].Occurrences, 1, "the case stays")
			assert.Equal(t, tc.want, f.Checks[0].Occurrences[0].Asked)
			assert.Equal(t, "1", f.Figures["count"], "the figures stay")
		})
	}
}

func TestTheKeptCasesAreTheNewest(t *testing.T) {
	in := windowed(applies(25))
	for i := range in.Evidence {
		in.Evidence[i].Timestamp = in.Evidence[i].Timestamp.Add(time.Duration(i/2) * time.Hour)
	}
	f := planBeforeApply(t, detection.Checked(embedded(t), in, nil, time.Now()))
	got := f.Checks[0].Occurrences
	require.Len(t, got, 20)
	assert.Equal(t, "s24", got[0].SessionID, "newest first")
	assert.Equal(t, "s5", got[19].SessionID, "the five oldest are dropped")
	assert.Equal(t, "25", f.Figures["count"], "the figures count every case")
}

// A scanner in CI does not turn a session's miss into one miss and one met
// case: ci_runs counts only sessions no other check counted.
// A session that edits a file the gate admits but widens nothing is not a met
// case because CI runs a scanner.
func TestCIRunsDoesNotDiluteAMiss(t *testing.T) {
	const repo = "/home/dana/code/harbour"
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	r := windowed(&collected.Report{
		Activity: &collected.Activity{Sessions: []collected.Session{{
			Meta:        collected.SessionMeta{SessionID: "s1", Source: "claude", Cwd: repo},
			WorkRecords: []collected.WorkRecord{{ID: "w", EvidenceIDs: []string{"p", "c1", "c2"}}},
		}, {
			Meta:        collected.SessionMeta{SessionID: "s2", Source: "claude", Cwd: repo},
			WorkRecords: []collected.WorkRecord{{ID: "w2", EvidenceIDs: []string{"p2", "c3"}}},
		}}},
		Evidence: []collected.Evidence{
			{ID: "p", Role: "user", Prompt: true, Text: "open it", Timestamp: at},
			{ID: "c1", Role: "tool_call", Text: `Bash {"command":"git status"}`, Timestamp: at.Add(time.Second)},
			{ID: "c2", Role: "tool_call", Text: `Edit {"file_path":"` + repo + `/sg.tf","old_string":"","new_string":"cidr_blocks = [\"0.0.0.0/0\"]"}`, Timestamp: at.Add(2 * time.Second)},
			{ID: "p2", Role: "user", Prompt: true, Text: "bump it", Timestamp: at.Add(time.Hour)},
			{ID: "c3", Role: "tool_call", Text: `Edit {"file_path":"` + repo + `/package.json","old_string":"1.0.0","new_string":"1.0.1"}`, Timestamp: at.Add(time.Hour + time.Second)},
		},
		Setup: &collected.Setup{Projects: map[string]collected.Config{repo: {CI: []collected.CIHit{{Tool: "tfsec", Where: collected.CIGitHubActions}}}}},
	})
	var got *store.Recommendation
	run := detection.Checked(embedded(t), r, nil, time.Now())
	for i := range run.Recommendations {
		if run.Recommendations[i].PatternID == "infracost/dont-widen-access" {
			got = &run.Recommendations[i]
		}
	}
	require.NotNil(t, got)
	assert.Equal(t, "1", got.Figures["applicable"])
	assert.Equal(t, "0", got.Figures["cases"])
}

func TestACodeFindingsFixPromptIsWrappedOnce(t *testing.T) {
	f := planBeforeApply(t, detection.Checked(embedded(t), windowed(applies(1)), nil, time.Now()))
	fix := f.Text[store.SlotFixPrompt]
	assert.Equal(t, 1, strings.Count(fix, "Show me the exact change before you save it."))
	assert.Contains(t, fix, "Read any file before you change it")
}

// A saved run cites a bounded number of cases per check; CheckedAll, for a
// caller that compares runs, keeps every one, so a change past them shows.
func TestCheckedAllKeepsEveryCase(t *testing.T) {
	cases := func(run *store.Run) int {
		for _, f := range run.Recommendations {
			if f.PatternID == "infracost/plan-before-apply" {
				for _, c := range f.Checks {
					if c.ID == "apply-without-plan" {
						return len(c.Occurrences)
					}
				}
			}
		}
		return -1
	}
	in := applies(25)
	assert.Equal(t, 20, cases(detection.Checked(embedded(t), in, nil, time.Now())))
	assert.Equal(t, 25, cases(detection.CheckedAll(embedded(t), in, nil, time.Now())))
}
