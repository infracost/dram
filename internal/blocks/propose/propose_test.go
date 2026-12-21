package propose

import (
	"context"
	"errors"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/pipeline"
	"github.com/infracost/dram/internal/review"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infracost/dram/internal/blocks/history"
)

// fakeRunner answers every call the same way and keeps the requests.
type fakeRunner struct {
	answer string
	err    error
	calls  []agent.Request
}

func (f *fakeRunner) Run(_ context.Context, r agent.Request) (agent.Response, error) {
	f.calls = append(f.calls, r)
	return agent.Response{Output: []byte(f.answer), Model: r.Model, Tokens: collected.CallTokens{Known: true, Input: 50_000, Output: 2_000}}, f.err
}

const oneProposal = `{"infracost.recommend":[{"same_as":"","kind":"script","title":"A prs script","problem":"p","change":"Write ~/bin/prs","existing":"","effect":"removes-turns","from_model":"","to_model":"","citations":["S1:p3","S2:p3","S3:p3"],"signal":{"type":"shell","value":"gh pr view","project":""}}]}`

// propose plans, allots and sends one target's call on its own, unpaced, as
// a refresh of one account does.
func (p *Proposer) propose(ctx context.Context, c *Candidates, s status.Statuses, t proposeTarget, now time.Time, cfgs ...Config) error {
	g, err := newGroup(cfgs)
	if err != nil {
		return err
	}
	pl, ok := p.plan(c, s, t, t.model(), now, g, false)
	if !ok {
		return nil
	}
	p.allot([]*planned{pl}, false, now)
	return p.send(ctx, c, s, pl)
}

func proposer(t *testing.T, usd int64, f *fakeRunner) (*Proposer, *pipeline.Budget) {
	budget, err := pipeline.LoadBudget(t.TempDir(), decimal.NewFromInt(usd))
	if err != nil {
		t.Fatal(err)
	}
	open := func(context.Context, string, agent.Config) (agent.Runner, func(), error) { return f, func() {}, nil }
	return &Proposer{Budget: budget, Open: open}, budget
}

func target() proposeTarget {
	return proposeTarget{agent: "claude", config: agent.Config{ConfigDir: "/home/u/.claude"}, digest: workHistory(), setup: workSetup()}
}

func TestAProposalCallIsBudgetedAndItsProposalsAdded(t *testing.T) {
	f := &fakeRunner{answer: oneProposal}
	p, budget := proposer(t, 100, f)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	if err := p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped()); err != nil {
		t.Fatal(err)
	}
	run := c.Calls[account.Key]
	if run.Status != CallDone || run.Proposed != 1 || run.Model != "claude-opus-5-5" || run.Input == "" || len(c.Items) != 1 {
		t.Fatalf("run %+v items %d", run, len(c.Items))
	}
	if r := f.calls[0]; r.Kind != agent.KindRecommend || r.Effort != "medium" || r.Model != "claude-opus-5-5" || !strings.Contains(r.Prompt, "# HISTORY") {
		t.Fatalf("request %+v", r)
	}
	if calls := budget.Pauses(); len(calls) != 0 {
		t.Fatalf("pauses %v", calls)
	}
	if _, spent := budget.Budget(); !spent.IsPositive() || spent.GreaterThan(decimal.NewFromInt(1)) {
		t.Fatalf("charged %s", spent)
	}
	// The same history and setup again: no call.
	if err := p.propose(context.Background(), c, status.Statuses{}, target(), refreshed.Add(time.Hour), shipped()); err != nil || len(f.calls) != 1 || c.Calls[account.Key].Status != CallUnchanged {
		t.Fatalf("calls %d run %+v %v", len(f.calls), c.Calls[account.Key], err)
	}
}

func TestAProposalCallStopsForAPauseOrASpentBudget(t *testing.T) {
	f := &fakeRunner{answer: oneProposal}
	p, budget := proposer(t, 100, f)
	tg := target()
	if err := budget.Pause(review.AccountID("claude", tg.config), &agent.LimitError{Agent: "claude", ResetsAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	if err := p.propose(context.Background(), c, status.Statuses{}, tg, refreshed, shipped()); err != nil || len(f.calls) != 0 || c.Calls[account.Key].Status != CallSkipped || c.Calls[account.Key].Input != "" || c.Calls[account.Key].Problem != "" {
		t.Fatalf("paused: calls %d run %+v %v", len(f.calls), c.Calls[account.Key], err)
	}
	p, _ = proposer(t, 0, f)
	if err := p.propose(context.Background(), c, status.Statuses{}, tg, refreshed, shipped()); err != nil || len(f.calls) != 0 || !strings.Contains(c.Calls[account.Key].Error, "AI budget has $0.00 left") || !strings.Contains(c.Calls[account.Key].Action, "config set budget.usd_30d") || !strings.HasPrefix(c.Calls[account.Key].Problem, account.Label+": the last refresh didn't propose: ") {
		t.Fatalf("budget: calls %d run %+v %v", len(f.calls), c.Calls[account.Key], err)
	}
	if got := c.Calls[account.Key].Budget; got != budgetOff {
		t.Fatalf("a $0 budget is %q, not off", got)
	}
}

func TestABudgetSkipSaysWhichBudgetStoppedIt(t *testing.T) {
	cases := []struct {
		name        string
		limit       int64
		allot, want string
		paced       bool
	}{
		{name: "30-day budget", limit: 1, allot: "100", want: budgetTotal},
		{name: "zero 30-day budget", limit: 0, allot: "100", want: budgetOff},
		{name: "allotment unpaced", limit: 100, allot: "1", want: budgetTotal},
		{name: "allotment paced", limit: 100, allot: "1", paced: true, want: budgetPace},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := proposer(t, tc.limit, &fakeRunner{})
			_, err := p.reserve(call("", builtin, "5"), usd(tc.allot), tc.paced)
			var skip *skipError
			require.ErrorAs(t, err, &skip)
			assert.Equal(t, tc.want, skip.budget)
		})
	}
}

func TestASampleSkipAtAZeroBudgetIsOff(t *testing.T) {
	for _, paced := range []bool{false, true} {
		p, _ := proposer(t, 0, &fakeRunner{})
		pl := &planned{fixed: usd("1.50"), full: usd("9"), priced: true}
		p.allot([]*planned{pl}, paced, time.Now())
		require.True(t, pl.off)
		_, _, err := p.sampled(pl)
		var skip *skipError
		require.ErrorAs(t, err, &skip)
		assert.Equal(t, budgetOff, skip.budget, "paced %v", paced)
	}
}

func TestARefusedCallIsRefundedAndPausesTheAccount(t *testing.T) {
	f := &fakeRunner{err: &agent.LimitError{Agent: "claude", ResetsAt: time.Now().Add(2 * time.Hour)}}
	p, budget := proposer(t, 100, f)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	if err := p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped()); err != nil {
		t.Fatal(err)
	}
	if _, spent := budget.Budget(); !spent.IsZero() || budget.Paused(review.AccountID("claude", target().config)) == nil || c.Calls[account.Key].Status != CallSkipped {
		t.Fatalf("spent %s run %+v", spent, c.Calls[account.Key])
	}
}

func TestAFailedCallWaitsADayBeforeTheSameInputIsAskedAgain(t *testing.T) {
	f := &fakeRunner{answer: "not json"}
	p, _ := proposer(t, 100, f)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	for _, at := range []time.Time{refreshed, refreshed.Add(time.Hour), refreshed.Add(25 * time.Hour)} {
		if err := p.propose(context.Background(), c, status.Statuses{}, target(), at, shipped()); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.calls) != 2 || c.Calls[account.Key].Status != CallFailed || !strings.Contains(c.Calls[account.Key].Error, "not the expected JSON") || !strings.HasPrefix(c.Calls[account.Key].Problem, account.Label+": the last refresh couldn't propose: ") {
		t.Fatalf("calls %d run %+v", len(f.calls), c.Calls[account.Key])
	}
	f.err = errors.New("boom")
	if err := p.propose(context.Background(), c, status.Statuses{}, target(), refreshed.Add(50*time.Hour), shipped()); err != nil || !strings.Contains(c.Calls[account.Key].Error, "boom") {
		t.Fatalf("run %+v %v", c.Calls[account.Key], err)
	}
}

func TestACallOnAnUnpricedModelOrACancelledRefreshIsSkipped(t *testing.T) {
	f := &fakeRunner{answer: oneProposal}
	p, _ := proposer(t, 100, f)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	tg := target()
	tg.modelChoice = "no-such-model"
	if err := p.propose(context.Background(), c, status.Statuses{}, tg, refreshed, shipped()); err != nil || len(f.calls) != 0 || c.Calls[account.Key].Status != CallSkipped || !strings.Contains(c.Calls[account.Key].Error, "no price for no-such-model") {
		t.Fatalf("unpriced: calls %d run %+v %v", len(f.calls), c.Calls[account.Key], err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.err = context.Canceled
	if err := p.propose(ctx, c, status.Statuses{}, target(), refreshed, shipped()); err != nil || c.Calls[account.Key].Status != CallSkipped {
		t.Fatalf("cancelled: run %+v %v", c.Calls[account.Key], err)
	}
}

// cancellingRunner answers, then cancels the refresh it ran under.
type cancellingRunner struct {
	fakeRunner
	cancel context.CancelFunc
}

func (f *cancellingRunner) Run(ctx context.Context, r agent.Request) (agent.Response, error) {
	defer f.cancel()
	return f.fakeRunner.Run(ctx, r)
}

func TestAnAnswerThatArrivesAsTheRefreshEndsIsKept(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &cancellingRunner{fakeRunner: fakeRunner{answer: oneProposal}, cancel: cancel}
	budget, err := pipeline.LoadBudget(t.TempDir(), decimal.NewFromInt(100))
	if err != nil {
		t.Fatal(err)
	}
	p := &Proposer{Budget: budget, Open: func(context.Context, string, agent.Config) (agent.Runner, func(), error) { return f, func() {}, nil }}
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	if err := p.propose(ctx, c, status.Statuses{}, target(), refreshed, shipped()); err != nil || c.Calls[account.Key].Status != CallDone || len(c.Items) != 1 {
		t.Fatalf("run %+v items %d %v", c.Calls[account.Key], len(c.Items), err)
	}
}

func TestADoneCallReplacesItsAccountsItemsAndAFailedOneKeepsThem(t *testing.T) {
	open := func(id, key string) *Candidate {
		return &Candidate{Verified: true, Item: store.Recommendation{PackID: shipped().PackID, PatternID: shipped().PatternID, ItemID: id, AccountKey: key, Kind: kindHook, Name: id, Signal: &Signal{Type: SignalNone}}}
	}
	at := refreshed.Add(-time.Hour)
	c := &Candidates{RefreshedAt: &at, Items: map[string]*Candidate{itemKey(shipped(), "rec-mine"): open("rec-mine", account.Key), itemKey(shipped(), "rec-theirs"): open("rec-theirs", "codex-1")}, Calls: map[string]Call{}}
	f := &fakeRunner{answer: "not json"}
	p, _ := proposer(t, 100, f)
	if err := p.propose(context.Background(), c, status.Statuses{}, target(), refreshed, shipped()); err != nil || c.Items[itemKey(shipped(), "rec-mine")] == nil || len(c.Items) != 2 {
		t.Fatalf("a failed call keeps them: items %v %v", slices.Collect(maps.Keys(c.Items)), err)
	}
	// The call is shown its own account's items, not another's.
	if prompt := f.calls[0].Prompt; !strings.Contains(prompt, `"id": "rec-mine"`) || strings.Contains(prompt, "rec-theirs") {
		t.Fatal("the current list is the account's own items")
	}
	f.answer = oneProposal
	if err := p.propose(context.Background(), c, status.Statuses{}, target(), refreshed.Add(25*time.Hour), shipped()); err != nil {
		t.Fatal(err)
	}
	if len(c.Items) != 2 || c.Items[itemKey(shipped(), "rec-mine")] != nil || c.Items[itemKey(shipped(), "rec-theirs")] == nil {
		t.Fatalf("items %v", slices.Collect(maps.Keys(c.Items)))
	}
}

// overlapping is a ledger whose budget, once read, is returned only when a
// second caller has read it too, or after a pause: two calls that check the
// budget at once both see it as it was before either reserved.
type overlapping struct {
	ledger
	reading chan struct{}
}

func (o overlapping) Budget() (decimal.Decimal, decimal.Decimal) {
	limit, spent := o.ledger.Budget()
	o.reading <- struct{}{}
	deadline := time.After(200 * time.Millisecond)
	for len(o.reading) < cap(o.reading) {
		select {
		case <-deadline:
			return limit, spent
		case <-time.After(time.Millisecond):
		}
	}
	return limit, spent
}

// emptyRunner proposes nothing.
type emptyRunner struct{}

func (emptyRunner) Run(_ context.Context, r agent.Request) (agent.Response, error) {
	return agent.Response{Output: []byte(`{"infracost.recommend":[]}`), Model: r.Model}, nil
}

func TestCallsAtOnceCannotBothSpendTheLastOfTheBudget(t *testing.T) {
	h := historytest.New()
	roots, metas := []string{"/home/u/.claude", "/home/u/.claude-work"}, []collected.SessionMeta{}
	for _, root := range roots {
		metas = append(metas, collected.SessionMeta{Source: "claude", Root: root, Cwd: "/work/cli-ai"})
		h.SessionOf("claude:"+root, 18, metas[len(metas)-1]).Prompt(0, "go").Answer(1)
	}
	idx := history.IndexReport(h.R)
	targets, most := []proposeTarget{}, decimal.Zero
	for i, root := range roots {
		tg := proposeTarget{agent: "claude", config: agent.Config{ConfigDir: root}, digest: history.NewDigest(idx, history.AccountOf(metas[i]), windowStart)}
		estimate, _ := review.Estimate(tg.agent, tg.model(), len(newRequest(tg, []Rec{}, group{shipped()}).input())+len(group{shipped()}.proposalSchema()), proposeOutput)
		targets, most = append(targets, tg), decimal.Max(most, estimate)
	}
	// Enough for either call, not both.
	budget, err := pipeline.LoadBudget(t.TempDir(), most.Mul(decimal.NewFromFloat(1.5)))
	if err != nil {
		t.Fatal(err)
	}
	p := &Proposer{Budget: budget, Open: func(context.Context, string, agent.Config) (agent.Runner, func(), error) {
		return emptyRunner{}, func() {}, nil
	}}
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	// Each is allotted on its own, so only the ledger check stands between
	// them; the budget reads that check makes are the only ones that overlap.
	plans := []*planned{}
	for _, tg := range targets {
		pl, ok := p.plan(c, status.Statuses{}, tg, tg.model(), refreshed, group{shipped()}, false)
		if !ok {
			t.Fatal("not planned")
		}
		p.allot([]*planned{pl}, false, refreshed)
		plans = append(plans, pl)
	}
	p.Budget = overlapping{ledger: budget, reading: make(chan struct{}, 2)}
	var wg sync.WaitGroup
	for _, pl := range plans {
		wg.Go(func() {
			if err := p.send(context.Background(), c, status.Statuses{}, pl); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	statuses := map[string]int{}
	for _, run := range c.Calls {
		statuses[run.Status]++
		if run.Status == CallSkipped && (!strings.Contains(run.Error, "the AI budget has $") || !strings.Contains(run.Action, "config set budget.usd_30d")) {
			t.Errorf("skipped %+v", run)
		}
	}
	if statuses[CallDone] != 1 || statuses[CallSkipped] != 1 {
		t.Fatalf("runs %+v", c.Calls)
	}
	if _, spent := budget.Budget(); !spent.IsPositive() || spent.GreaterThan(most) {
		t.Fatalf("spent %s of one call's %s", spent, most)
	}
}

// Each sent call is tallied by how it ended, so a refresh that proposed
// nothing can say whether the budget, a limit or a failure stopped it.
func TestEachCallIsTalliedByHowItEnded(t *testing.T) {
	fresh := func() *Candidates { return &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}} }
	send := func(p *Proposer, tg proposeTarget, ctx context.Context) Outcomes {
		t.Helper()
		if err := p.propose(ctx, fresh(), status.Statuses{}, tg, refreshed, shipped()); err != nil {
			t.Fatal(err)
		}
		return p.Outcomes()
	}
	f := &fakeRunner{answer: oneProposal}
	p, budget := proposer(t, 100, f)
	if got := send(p, target(), context.Background()); got != (Outcomes{Done: 1}) {
		t.Errorf("done: %+v", got)
	}
	if err := budget.Pause(review.AccountID("claude", target().config), &agent.LimitError{Agent: "claude", ResetsAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got := send(p, target(), context.Background()); got != (Outcomes{Done: 1, SkippedLimit: 1}) {
		t.Errorf("paused: %+v", got)
	}
	p, _ = proposer(t, 100, &fakeRunner{err: &agent.LimitError{Agent: "claude"}})
	if got := send(p, target(), context.Background()); got != (Outcomes{SkippedLimit: 1}) {
		t.Errorf("refused: %+v", got)
	}
	p, _ = proposer(t, 0, f)
	if got := send(p, target(), context.Background()); got != (Outcomes{SkippedBudget: 1}) {
		t.Errorf("no budget: %+v", got)
	}
	p, _ = proposer(t, 100, &fakeRunner{answer: "not json"})
	if got := send(p, target(), context.Background()); got != (Outcomes{Failed: 1}) {
		t.Errorf("unreadable answer: %+v", got)
	}
	p, _ = proposer(t, 100, f)
	p.Open = func(context.Context, string, agent.Config) (agent.Runner, func(), error) {
		return nil, nil, agent.ErrUnavailable
	}
	if got := send(p, target(), context.Background()); got != (Outcomes{SkippedUnavailable: 1}) {
		t.Errorf("unavailable: %+v", got)
	}
	p, _ = proposer(t, 100, f)
	unpriced := target()
	unpriced.modelChoice = "no-such-model"
	if got := send(p, unpriced, context.Background()); got != (Outcomes{SkippedOther: 1}) {
		t.Errorf("unpriced: %+v", got)
	}
}
