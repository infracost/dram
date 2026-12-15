package propose

import (
	"context"
	"errors"
	"github.com/infracost/dram/internal/store"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/review"
)

// unsettled is a ledger whose writes fail once a call has run.
type unsettled struct{ ledger }

type ledger = review.Budget

func (unsettled) Settle(string, collected.ReviewCall) error { return errors.New("disk full") }

const prsProposal = `{"infracost.recommend":[{"same_as":"","kind":"script","title":"A prs script","problem":"p","change":"x","existing":"","effect":"removes-turns","from_model":"","to_model":"","citations":["S1:p1","S2:p1","S3:p1"],"signal":{"type":"shell","value":"gh pr view","project":""}}]}`

// prsHistory is three sessions asking for PR status.
func prsHistory() *collected.Report {
	h := historytest.New()
	for i := range 3 {
		h.SessionOf("claude:s"+string(rune('a'+i)), 18+i, historytest.Attended("cli-ai")).
			Prompt(0, "status?").Tool(1, `Bash {"command":"gh pr view 12"}`).Answer(2)
	}
	return h.R
}

func anyTarget(string, string) (agent.Config, string) { return agent.Config{}, "" }

func TestARefreshDropsAccountsWithNoHistoryAndShowsWhatItsCallProposed(t *testing.T) {
	dir := t.TempDir()
	old := &Candidates{
		Items: map[string]*Candidate{"rec-gone": {Verified: true, Item: store.Recommendation{PackID: shipped().PackID, PatternID: shipped().PatternID, ItemID: "rec-gone", AccountKey: "codex-old"}}},
		Calls: map[string]Call{"codex-old": {Status: CallFailed}},
	}
	if err := SaveCandidates(dir, old); err != nil {
		t.Fatal(err)
	}
	p, _ := proposer(t, 100, &fakeRunner{answer: prsProposal})
	c, err := Refresh(context.Background(), dir, prsHistory(), RefreshOptions{Proposer: p, Configs: []Config{shipped()}, AgentFor: anyTarget, Now: refreshed})
	if err != nil {
		t.Fatal(err)
	}
	if c.Items[itemKey(shipped(), "rec-gone")] != nil || len(c.Calls) != 1 || len(c.Verified(shipped())) != 1 || c.Verified(shipped())[0].Name != "A prs script" || c.RefreshedAt == nil {
		t.Fatalf("items %+v calls %+v", c.Items, c.Calls)
	}
	if u := p.Usage(); u.Calls != 1 || u.EstimatedCalls != 0 || u.Input != 50_000 || u.Output != 2_000 || !u.ChargedUSD.IsPositive() {
		t.Fatalf("usage %+v", u)
	}
	// Nothing to confirm writes no status file.
	if _, err := os.Stat(filepath.Join(dir, "recommendation-statuses.json")); !os.IsNotExist(err) {
		t.Fatalf("status file: %v", err)
	}
}

func TestALedgerThatCantBeWrittenStillSavesWhatWasProposed(t *testing.T) {
	dir := t.TempDir()
	p, _ := proposer(t, 100, &fakeRunner{answer: prsProposal})
	p.Budget = unsettled{p.Budget}
	if _, err := Refresh(context.Background(), dir, prsHistory(), RefreshOptions{Proposer: p, Configs: []Config{shipped()}, AgentFor: anyTarget, Now: refreshed}); err == nil {
		t.Fatal("the ledger error is returned")
	}
	c, err := LoadCandidates(dir)
	if err != nil || c.RefreshedAt == nil || len(c.Calls) != 0 {
		t.Fatalf("saved %+v %v", c, err)
	}
}

// barrier answers only once n calls are running at once, and fails a call
// left waiting alone.
type barrier struct {
	arrived chan struct{}
	n       int
}

func (b *barrier) Run(_ context.Context, r agent.Request) (agent.Response, error) {
	b.arrived <- struct{}{}
	deadline := time.After(5 * time.Second)
	for len(b.arrived) < b.n {
		select {
		case <-deadline:
			return agent.Response{}, errors.New("ran alone")
		case <-time.After(time.Millisecond):
		}
	}
	return agent.Response{Output: []byte(`{"infracost.recommend":[]}`), Model: r.Model}, nil
}

func TestEachAccountsCallRunsAtOnce(t *testing.T) {
	h := historytest.New()
	for _, root := range []string{"/home/u/.claude", "/home/u/.claude-work"} {
		h.SessionOf("claude:"+root, 18, collected.SessionMeta{Source: "claude", Root: root, Cwd: "/work/cli-ai"}).Prompt(0, "go").Answer(1)
	}
	b := &barrier{arrived: make(chan struct{}, 2), n: 2}
	p, _ := proposer(t, 100, nil)
	p.Open = func(context.Context, string, agent.Config) (agent.Runner, func(), error) { return b, func() {}, nil }
	target := func(string, string) (agent.Config, string) { return agent.Config{}, "claude-opus-5-5" }
	c, err := Refresh(context.Background(), t.TempDir(), h.R, RefreshOptions{Proposer: p, Configs: []Config{shipped()}, AgentFor: target, Now: refreshed})
	if err != nil {
		t.Fatal(err)
	}
	for key, run := range c.Calls {
		if run.Status != CallDone {
			t.Fatalf("%s: %+v", key, run)
		}
	}
	if len(c.Calls) != 2 {
		t.Fatalf("runs %+v", c.Calls)
	}
}
