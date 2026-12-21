package propose

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// second is a second built-in model pattern in recommend's pack, with its
// own judge prompt under testdata.
var second = sync.OnceValue(func() Config {
	body, err := os.ReadFile(filepath.Join("testdata", "second", "judge.md"))
	if err != nil {
		panic(err)
	}
	c := shipped()
	c.PatternID, c.Prompt, c.Agents = "infracost/second", string(body), ""
	return c
})

const scriptItem = `{"same_as":"","kind":"script","title":"A prs script","problem":"p","change":"Write ~/bin/prs","existing":"","effect":"removes-turns","from_model":"","to_model":"","citations":["S1:p3","S2:p3","S3:p3"],"signal":{"type":"shell","value":"gh pr view","project":""}}`

const bothEmpty = `{"infracost.recommend":[],"infracost.second":[]}`

// recorder answers every call the same way and keeps the prompts. Calls
// for several accounts may run at once.
type recorder struct {
	answer  string
	mu      sync.Mutex
	prompts []string
}

func (r *recorder) Run(_ context.Context, req agent.Request) (agent.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prompts = append(r.prompts, req.Prompt)
	return agent.Response{Output: []byte(r.answer), Model: req.Model}, nil
}

func emptyCandidates() *Candidates {
	return &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
}

// addedSecond is the second pattern shipped by an allowed pack.
func addedSecond() Config {
	c := second()
	c.PackID, c.PackTrust = "acme/scripts", "allowed"
	return c
}

func TestAnAddedPatternSkippedForBudgetKeepsItsOwnKey(t *testing.T) {
	p, _ := proposer(t, 30, &fakeRunner{})
	g, err := newGroup([]Config{addedSecond()})
	require.NoError(t, err)
	pl := &planned{req: request{cfgs: g}, fixed: usd("1.50"), full: usd("9"), allot: usd("1"), priced: true}
	req, _, err := p.sampled(pl)
	var skip *skipError
	require.ErrorAs(t, err, &skip)
	assert.Equal(t, addedSecond().callKey("acc"), req.cfgs.callKey("acc"))
}

func TestAGroupWithNoEffortLeavesTheAgentDefault(t *testing.T) {
	c := second()
	c.Effort = ""
	assert.Empty(t, group{c}.effort())
	assert.Equal(t, second().Effort, group{c, second()}.effort())
}

func TestBuiltInPatternsShareOneCallPerAccount(t *testing.T) {
	h := historytest.New()
	for _, root := range []string{"/home/u/.claude", "/home/u/.claude-work"} {
		h.SessionOf("claude:"+root, 18, collected.SessionMeta{Source: "claude", Root: root, Cwd: "/work/cli-ai"}).Prompt(0, "go").Answer(1)
	}
	rec := &recorder{answer: bothEmpty}
	p, _ := proposer(t, 100, nil)
	p.Open = func(context.Context, string, agent.Config) (agent.Runner, func(), error) { return rec, func() {}, nil }
	model := func(string, string) (agent.Config, string) { return agent.Config{}, "claude-opus-5-5" }
	c, err := Refresh(context.Background(), t.TempDir(), h.R, RefreshOptions{Proposer: p, Configs: []Config{second(), shipped()}, AgentFor: model, Now: refreshed})
	require.NoError(t, err)
	require.Len(t, rec.prompts, 2, "one call per account")
	for _, prompt := range rec.prompts {
		assert.Equal(t, 1, strings.Count(prompt, frameRole))
		assert.Equal(t, 1, strings.Count(prompt, "\nYou get:\n"))
		assert.Equal(t, 2, strings.Count(prompt, "\n# PATTERN "))
		assert.Less(t, strings.Index(prompt, "# PATTERN infracost/recommend"), strings.Index(prompt, "# PATTERN infracost/second"), "sections in pattern id order")
		assert.Contains(t, prompt, "Find work the person does by hand")
	}
	require.Len(t, c.Calls, 2)
	for key, call := range c.Calls {
		assert.NotContains(t, key, "\x00", "the shared call is keyed by the account")
		assert.Equal(t, CallDone, call.Status)
		assert.Len(t, call.Patterns, 2)
	}
}

func TestEachPatternsListBecomesItsOwnItems(t *testing.T) {
	f := &fakeRunner{answer: `{"infracost.recommend":[` + scriptItem + `],"infracost.second":[` + scriptItem + `]}`}
	p, _ := proposer(t, 100, f)
	c := emptyCandidates()
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped(), second()))
	for _, cfg := range []Config{shipped(), second()} {
		n := 0
		for _, x := range c.Items {
			if cfg.owns(x.Item) {
				n++
			}
		}
		assert.Equal(t, 1, n, cfg.PatternID)
	}
	assert.Equal(t, 2, c.Calls[account.Key].Proposed)
}

func TestOnePatternsMissingListKeepsItsItemsAndIsTriedAgainADayLater(t *testing.T) {
	kept := &Candidate{Verified: true, Item: store.Recommendation{PackID: second().PackID, PatternID: second().PatternID, ItemID: "rec-kept", AccountKey: account.Key, Kind: kindHook, Name: "kept", Signal: &Signal{Type: SignalNone}}}
	c := emptyCandidates()
	c.Items[itemKey(second(), "rec-kept")] = kept
	f := &fakeRunner{answer: `{"infracost.recommend":[` + scriptItem + `]}`}
	p, _ := proposer(t, 100, f)
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped(), second()))
	assert.Same(t, kept, c.Items[itemKey(second(), "rec-kept")], "a missing list is not an empty one")
	assert.Len(t, c.Items, 2, "recommend's list was read")
	call := c.Calls[account.Key]
	assert.Equal(t, CallDone, call.Status)
	assert.Equal(t, CallDone, call.Patterns[shipped().PatternID].Status)
	assert.Equal(t, CallFailed, call.Patterns[second().PatternID].Status)
	assert.Contains(t, call.Problem, "no list for infracost/second")

	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed.Add(time.Hour), shipped(), second()))
	assert.Len(t, f.calls, 1, "the same input waits a day")
	assert.Equal(t, CallDone, c.Calls[account.Key].Status, "not recorded as unchanged")

	f.answer = bothEmpty
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed.Add(25*time.Hour), shipped(), second()))
	assert.Len(t, f.calls, 2)
	assert.True(t, c.Calls[account.Key].allDone())
	assert.Empty(t, c.Calls[account.Key].Problem)
}

func TestEditingOnePatternsPromptRerunsTheSharedCall(t *testing.T) {
	f := &fakeRunner{answer: bothEmpty}
	p, _ := proposer(t, 100, f)
	c := emptyCandidates()
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped(), second()))
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed.Add(time.Hour), shipped(), second()))
	assert.Len(t, f.calls, 1)
	assert.Equal(t, CallUnchanged, c.Calls[account.Key].Status)
	assert.Len(t, c.Calls[account.Key].Patterns, 2, "an unchanged call keeps each pattern's outcome")

	edited := second()
	edited.Prompt += "\nPrefer scripts over hooks.\n"
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed.Add(2*time.Hour), shipped(), edited))
	assert.Len(t, f.calls, 2)
}

func TestAnAddedPatternKeepsItsOwnCall(t *testing.T) {
	f := &fakeRunner{answer: `{"infracost.second":[]}`}
	p, budget := proposer(t, 100, f)
	p.AddedPercent = 100
	c := emptyCandidates()
	c.Calls[account.Key] = Call{Status: CallDone, Input: "shared"}
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, addedSecond()))
	require.Len(t, f.calls, 1)
	assert.Equal(t, 1, strings.Count(f.calls[0].Prompt, "\n# PATTERN "))
	assert.Equal(t, CallDone, c.Calls[addedSecond().callKey(account.Key)].Status)
	assert.Equal(t, "shared", c.Calls[account.Key].Input, "the shared call's record is untouched")
	assert.True(t, budget.AddedSpent().IsPositive(), "the added pack's call is charged to its share")
}

func TestAFailedAddedPatternsLineNamesThePattern(t *testing.T) {
	p, _ := proposer(t, 100, &fakeRunner{answer: "not json"})
	p.AddedPercent = 100
	c := emptyCandidates()
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, addedSecond()))
	got := c.Calls[addedSecond().callKey(account.Key)]
	assert.Equal(t, CallFailed, got.Status)
	assert.True(t, strings.HasPrefix(got.Problem, account.Label+": "+addedSecond().PatternID+": the last refresh couldn't propose: "), got.Problem)
}

func TestTheSharedCallTakesOverThePatternsOwnRecords(t *testing.T) {
	dir := t.TempDir()
	key := accounts(prsHistory())[0].account.Key
	full := refreshed.Add(-48 * time.Hour)
	if err := SaveCandidates(dir, &Candidates{Calls: map[string]Call{
		shipped().callKey(key):     {Status: CallDone, Input: "old", CompleteAt: full},
		addedSecond().callKey(key): {Status: CallDone, Input: "theirs"},
	}}); err != nil {
		t.Fatal(err)
	}
	c, err := LoadCandidates(dir)
	require.NoError(t, err)
	p, _ := proposer(t, 100, &fakeRunner{answer: prsProposal})
	tg := targets(prsHistory(), group{shipped()}, RefreshOptions{AgentFor: anyTarget})[0]
	pl, ok := p.plan(c, status.Statuses{}, tg, tg.model(), refreshed, group{shipped()}, true)
	require.True(t, ok)
	assert.True(t, pl.call.CompleteAt.Equal(full), "a sample still reads sessions newer than the old full read first")

	got, err := Refresh(context.Background(), dir, prsHistory(), RefreshOptions{Proposer: p, Configs: []Config{shipped()}, AgentFor: anyTarget, Now: refreshed})
	require.NoError(t, err)
	assert.NotContains(t, got.Calls, shipped().callKey(key))
	assert.Equal(t, "theirs", got.Calls[addedSecond().callKey(key)].Input, "an added pattern's record is not the shared call's")
	assert.Equal(t, CallDone, got.Calls[key].Status)
}

// A narrower pattern is told where its window starts, and a citation before
// it is still dropped when the model cites one anyway.
func TestEachPatternIsVerifiedOverItsOwnWindow(t *testing.T) {
	narrow := second()
	narrow.WindowDays = 12
	item := strings.TrimSuffix(strings.TrimPrefix(prsProposal, `{"infracost.recommend":[`), `]}`)
	f := &fakeRunner{answer: `{"infracost.recommend":[` + item + `],"infracost.second":[` + item + `]}`}
	p, _ := proposer(t, 100, f)
	c, err := Refresh(context.Background(), t.TempDir(), prsHistory(), RefreshOptions{Proposer: p, Configs: []Config{shipped(), narrow}, AgentFor: anyTarget, Now: refreshed})
	require.NoError(t, err)
	require.Len(t, f.calls, 1)
	assert.Contains(t, f.calls[0].Prompt, "# PATTERN infracost/second\nWrite this pattern's items under \"infracost.second\", using only its kinds.\nThis pattern reads only the last 12 days: cite only prompts and job runs from 2026-10-19 on.\n")
	assert.NotContains(t, f.calls[0].Prompt, "reads only the last 14 days", "the widest pattern reads the whole history")
	assert.Len(t, c.Verified(shipped()), 1, "three sessions in recommend's 14 days")
	assert.Empty(t, c.Verified(narrow), "two in the narrow pattern's 12")
	for _, x := range c.Items {
		if narrow.owns(x.Item) {
			assert.Len(t, x.Citations, 2, "the citation outside its window is dropped")
		}
	}
}

func TestAnAnswerNoPatternCanReadIsAFailedCall(t *testing.T) {
	f := &fakeRunner{answer: `{"items":[` + scriptItem + `]}`}
	p, _ := proposer(t, 100, f)
	c := emptyCandidates()
	require.NoError(t, p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped(), second()))
	call := c.Calls[account.Key]
	assert.Equal(t, CallFailed, call.Status)
	assert.True(t, call.CompleteAt.IsZero(), "no pattern judged the sessions")
	assert.Contains(t, call.Error, "no list for infracost/recommend")
	assert.Empty(t, c.Items)
}

func TestOnlyBuiltInPatternsShareACall(t *testing.T) {
	_, err := newGroup([]Config{shipped(), addedSecond()})
	assert.ErrorContains(t, err, "built-in patterns only")
	_, err = newGroup(nil)
	assert.Error(t, err)
	// A pattern with no recorded trust is not the shared call, so its record
	// can't overwrite the shared one.
	unknown := second()
	unknown.PackTrust = ""
	g, err := newGroup([]Config{unknown})
	require.NoError(t, err)
	assert.Equal(t, unknown.callKey(account.Key), g.callKey(account.Key))
}

// An account read this run but given no call keeps its old per-pattern
// record, so its complete_at isn't lost before the shared call can carry it.
func TestAnAccountWithNoCallKeepsItsOldRecord(t *testing.T) {
	dir := t.TempDir()
	h := historytest.New()
	h.SessionOf("claude:quiet", 2, collected.SessionMeta{Source: "claude", Root: "/home/u/.claude-quiet", Cwd: "/work/cli-ai"}).Prompt(0, "go").Answer(1)
	quiet := accounts(h.R)[0].account.Key
	full := refreshed.Add(-20 * 24 * time.Hour)
	require.NoError(t, SaveCandidates(dir, &Candidates{Calls: map[string]Call{shipped().callKey(quiet): {Status: CallDone, CompleteAt: full}}}))
	p, _ := proposer(t, 100, &fakeRunner{answer: prsProposal})
	c, err := Refresh(context.Background(), dir, h.R, RefreshOptions{Proposer: p, Configs: []Config{shipped()}, AgentFor: anyTarget, Now: refreshed})
	require.NoError(t, err)
	assert.NotContains(t, c.Calls, quiet, "no call was planned")
	assert.True(t, c.Calls[shipped().callKey(quiet)].CompleteAt.Equal(full))
}

func TestAnEvalAnswerRecordedForOnePatternStillParses(t *testing.T) {
	got, err := second().parse([]byte(`{"items":[` + scriptItem + `]}`))
	require.NoError(t, err)
	assert.Len(t, got, 1)
	got, err = second().parse([]byte(`{"infracost.second":[` + scriptItem + `]}`))
	require.NoError(t, err)
	assert.Len(t, got, 1)
	_, err = second().parse([]byte(`{"infracost.recommend":[]}`))
	assert.ErrorContains(t, err, "no list for infracost/second")
	_, err = second().parse([]byte(`{"infracost.second":null}`))
	assert.ErrorContains(t, err, "no list for infracost/second")
}
