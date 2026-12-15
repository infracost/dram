package propose

import (
	"fmt"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/inventory"
)

// The window verification is tested over: 14 days, scaled to 30.
var (
	windowStart = time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	refreshed   = time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	since       = time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	account     = history.AccountOf(collected.SessionMeta{Source: "claude", Root: "/home/u/.claude"})
)

// workHistory is four sessions in cli-ai, each running /review and then
// fixing its findings, and asking for PR status that takes four minutes to
// answer; plus a nightly job on Opus.
func workHistory() *history.Digest {
	h := historytest.New()
	for i := range 4 {
		s := h.SessionOf(fmt.Sprintf("claude:s%d", i), 18+i, historytest.Attended("cli-ai"))
		s.Command(0, "review").Answer(1).
			Prompt(2, "fix 1 and 3").Tool(2.5, `Edit {"file_path":"a.go"}`).Answer(3).
			Prompt(10, "which of my PRs are approved?").Tool(11, `Bash {"command":"gh pr view 12"}`).Answer(14)
	}
	for i := range 3 {
		h.SessionOf(fmt.Sprintf("claude:job%d", i), 20+i, historytest.Job("costdev")).Prompt(0, "Refresh the catalog").CallOf(1, true, "claude-opus-5-5", "0.04")
	}
	return history.NewDigest(history.IndexReport(h.R), account, windowStart)
}

func workSetup() agentSetup {
	return agentSetup{account: inventory.Inventory{Skills: []inventory.Entry{{Name: "review", Description: "Review changes", Body: "Report findings."}}}}
}

func proposals() []proposal {
	return []proposal{
		{Kind: kindSkillChange, Title: "Make /review fix what it finds", Change: "Add a fix step", Existing: "review", Effect: effectReducesWork,
			Citations: []string{"S1:p2", "S2:p2", "S3:p2", "S9:p9"}, Signal: Signal{Type: signalFollowUpChangesFiles, Value: "review"}},
		{Kind: kindSkillChange, Title: "Move fixing into /review", Change: "Fix findings in the skill", Existing: "review", Effect: effectRemovesTurns,
			Citations: []string{"S1:p2", "S2:p2", "S3:p2"}, Signal: Signal{Type: SignalTool, Value: "Edit"}},
		{Kind: kindScript, Title: "A prs script", Change: "Write ~/bin/prs", Effect: effectRemovesTurns,
			Citations: []string{"S1:p3", "S2:p3", "S3:p3", "S4:p3"}, Signal: Signal{Type: signalShell, Value: "gh pr view"}},
		{Kind: kindModel, Title: "Run the catalog job on Sonnet", Change: "Set --model claude-sonnet-5-5", Effect: effectReprices, ToModel: "claude-sonnet-5-5",
			Citations: []string{"J1"}, Signal: Signal{Type: signalJob, Value: "J1"}, FromModel: "claude-opus-5-5"},
		{Kind: kindInstructions, Title: "Thin evidence", Change: "x", Effect: effectReducesWork, Citations: []string{"S1:p1", "S1:p2"}, Signal: Signal{Type: SignalNone}},
		{Kind: kindSkillChange, Title: "Change a skill they lack", Change: "x", Existing: "deploy", Effect: effectReducesWork, Citations: []string{"S1:p1", "S2:p1", "S3:p1"}, Signal: Signal{Type: signalSkill, Value: "review"}},
		{Kind: kindHook, Title: "A signal that never matches", Change: "x", Effect: effectReducesWork, Citations: []string{"S1:p1", "S2:p1", "S3:p1"}, Signal: Signal{Type: SignalTool, Value: "WebFetch"}},
		{Kind: kindHook, Title: "A signal that misses its citations", Change: "x", Effect: effectReducesWork, Citations: []string{"S1:p1", "S2:p1", "S3:p1"}, Signal: Signal{Type: signalShell, Value: "gh pr view"}},
	}
}

func byTitle(c *Candidates) map[string]*Candidate {
	out := map[string]*Candidate{}
	for _, x := range c.Items {
		out[x.Proposal.Title] = x
	}
	return out
}

func TestVerifyShowsOnlyGroundedProposalsAndComputesTheirFigures(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace(proposals(), d, status.Statuses{}, shipped())
	c.verify(d, workSetup(), shipped())
	got := byTitle(c)

	if moved := got["Move fixing into /review"]; !moved.Verified || moved.Item.Savings.MinutesPerMonth != nil || !strings.Contains(moved.Item.Savings.Basis, "the first model call of 3 cited prompts whose work would move rather than stop") {
		t.Fatalf("moved work %+v", moved.Item.Savings)
	}
	review := got["Make /review fix what it finds"]
	if !review.Verified || review.Item.Existing != "review" || len(review.Citations) != 3 || review.Item.Rate == nil || review.Item.Rate.Occurrences != 4 || review.Item.Rate.Sessions != 4 {
		t.Fatalf("review %+v rate %+v", review, review.Item.Rate)
	}
	if e := review.Item.Evidence; e.Count != 3 || e.Sessions != 3 {
		t.Fatalf("evidence counts the cited prompts, not every signal match: %+v", e)
	}
	if !strings.Contains(review.Item.Text[store.SlotFixPrompt], "This edits review.") {
		t.Fatalf("prompt %q", review.Item.Text[store.SlotFixPrompt])
	}
	// Four prompts, each a four-minute wait plus two minutes of replying
	// (capped from seven), over 14 days scaled to 30.
	prs := got["A prs script"]
	if !prs.Verified || prs.Item.Savings.MinutesPerMonth == nil || *prs.Item.Savings.MinutesPerMonth != 51 || prs.Item.Savings.USDPerMonth == nil || prs.Item.Savings.USDPerMonth.String() != "1.71" {
		t.Fatalf("prs %+v savings %+v", prs, prs.Item.Savings)
	}
	job := got["Run the catalog job on Sonnet"]
	if !job.Verified || job.Item.Signal.Value != d.JobList[0].Key || !strings.Contains(job.Item.Savings.Basis, "3 calls on claude-opus-5-5 in the 3 prompts or runs") || !strings.Contains(job.Item.Savings.Basis, "Too small to show a figure") {
		t.Fatalf("job %+v savings %+v", job, job.Item.Savings)
	}
	for title, reason := range map[string]string{
		"Thin evidence":                      "2 occurrences in 1 session;",
		"Change a skill they lack":           "changes deploy, which is not set up",
		"A signal that never matches":        "its signal matched 0 times",
		"A signal that misses its citations": "its signal matched 0 of the cited prompts or runs",
	} {
		if x := got[title]; x.Verified || !strings.Contains(x.Rejection, reason) {
			t.Errorf("%s: verified %v rejection %q", title, x.Verified, x.Rejection)
		}
	}
	if items := c.Verified(shipped()); len(items) != 4 || items[0].Name != "A prs script" {
		t.Fatalf("verified %+v", items)
	}
}

func TestAProposalOfTheSameThingKeepsItsID(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	first := proposal{Kind: kindScript, Title: "A prs script", Change: "x", Effect: effectRemovesTurns, Citations: []string{"S1:p3", "S2:p3", "S3:p3"}, Signal: Signal{Type: signalShell, Value: "gh pr view"}}
	c.replace([]proposal{first}, d, status.Statuses{}, shipped())
	id := byTitle(c)["A prs script"].Item.ItemID
	again := first
	again.Title, again.Signal.Value, again.Citations = "One command for PR status", "gh pr view", []string{"S3:p3"}
	c.replace([]proposal{again}, d, status.Statuses{}, shipped())
	if x := c.Items[itemKey(shipped(), id)]; len(c.Items) != 1 || x == nil || x.Proposal.Title != "One command for PR status" || len(x.Citations) != 1 {
		t.Fatalf("reworded %+v", c.Items)
	}
	// A proposal that names the item refines it whatever its signal.
	named := proposal{SameAs: id, Kind: kindScript, Title: "prs", Change: "y", Effect: effectRemovesTurns, Signal: Signal{Type: SignalNone}}
	c.replace([]proposal{named}, d, status.Statuses{}, shipped())
	if len(c.Items) != 1 || c.Items[itemKey(shipped(), id)] == nil || c.Items[itemKey(shipped(), id)].Proposal.Title != "prs" {
		t.Fatalf("named %+v", c.Items)
	}
	// Once a call leaves it out, only an item the person acted on can be named.
	c.replace(nil, d, status.Statuses{}, shipped())
	c.replace([]proposal{named}, d, status.Statuses{}, shipped())
	if c.Items[itemKey(shipped(), id)] != nil {
		t.Fatal("a dropped item came back under its ID")
	}
	c.replace([]proposal{named}, d, status.Statuses{status.Key(store.Recommendation{PackID: shipped().PackID, PatternID: shipped().PatternID, ItemID: id}): {Status: status.Dismissed, Item: store.Recommendation{ItemID: id, AccountKey: account.Key}}}, shipped())
	if len(c.Items) != 1 || c.Items[itemKey(shipped(), id)] == nil {
		t.Fatalf("acted on %+v", c.Items)
	}
}

func TestProposalsWithOneIDInOneAnswerAreOneItem(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	first := proposal{Kind: kindScript, Title: "A prs script", Change: "x", Effect: effectRemovesTurns, Citations: []string{"S1:p3", "S2:p3"}, Signal: Signal{Type: signalShell, Value: "gh pr view"}}
	second := first
	second.Title, second.Citations = "One command for PR status", []string{"S2:p3", "S3:p3"}
	if n := c.replace([]proposal{first, second}, d, status.Statuses{}, shipped()); n != 1 || len(c.Items) != 1 {
		t.Fatalf("%d items %+v", n, c.Items)
	}
	if x := byTitle(c)["A prs script"]; x == nil || len(x.Citations) != 3 {
		t.Fatalf("merged %+v", c.Items)
	}
}

func TestItemsThePersonActedOnOutliveACallThatLeavesThemOut(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace(proposals(), d, status.Statuses{}, shipped())
	c.verify(d, workSetup(), shipped())
	x, y := byTitle(c)["A prs script"], byTitle(c)["Run the catalog job on Sonnet"]
	s := status.Statuses{
		status.Key(x.Item): {Status: status.InProgress, At: windowStart, Item: x.Item},
		status.Key(y.Item): {Status: status.Dismissed, At: windowStart, Item: y.Item},
	}
	c.replace(nil, d, s, shipped())
	c.verify(d, workSetup(), shipped())
	if !confirm(s, d, refreshed, shipped()) || s[status.Key(x.Item)].Status != status.Open {
		t.Fatalf("not reopened: %+v", s[status.Key(x.Item)])
	}
	views := map[string]Rec{}
	// As a refresh records it; a list never refreshed would list neither item as open, so restore neither.
	for _, v := range Listed(c.Verified(shipped()), s, &refreshed, refreshed, shippedConfigs()).Items {
		views[status.Key(v.Recommendation)] = v
	}
	if len(c.Items) != 2 || views[status.Key(x.Item)].Status != status.Open || !views[status.Key(y.Item)].Restorable {
		t.Fatalf("items %d views %+v", len(c.Items), views)
	}
}

func TestAProposalCannotTakeOverAnotherAccountsItem(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{itemKey(shipped(), "rec-other"): {Item: store.Recommendation{PackID: shipped().PackID, PatternID: shipped().PatternID, ItemID: "rec-other", AccountKey: "codex-1", Name: "Theirs"}}}, Calls: map[string]Call{}}
	c.replace([]proposal{{SameAs: "rec-other", Kind: kindScript, Title: "Mine", Change: "x", Signal: Signal{Type: SignalNone}}}, d, status.Statuses{}, shipped())
	if c.Items[itemKey(shipped(), "rec-other")].Item.Name != "Theirs" || len(c.Items) != 2 {
		t.Fatalf("items %+v", c.Items)
	}
}

func TestEquivalentSignalsShareAnID(t *testing.T) {
	for _, pair := range [][2]Signal{
		{{Type: signalShortPrompt}, {Type: signalShortPrompt, Value: "2"}},
		{{Type: signalShortPrompt, Value: "02"}, {Type: signalShortPrompt, Value: "+2"}},
		{{Type: signalCommandOnly, Value: "//usage"}, {Type: signalCommandOnly, Value: "/usage"}},
		{{Type: signalContext}, {Type: signalContext, Value: "150000"}},
		{{Type: signalCompaction}, {Type: signalCompaction, Value: "stray"}},
		{{Type: signalShell, Value: "gh  pr view"}, {Type: signalShell, Value: " gh pr view"}},
		{{Type: signalSkill, Value: "/review"}, {Type: signalSkill, Value: "review"}},
	} {
		a, aerr := normalized(pair[0], defaultThresholds())
		b, berr := normalized(pair[1], defaultThresholds())
		if aerr != nil || berr != nil || candidateID("a", kindHook, a, "", "x") != candidateID("a", kindHook, b, "", "y") {
			t.Fatalf("%+v and %+v have different IDs", pair[0], pair[1])
		}
	}
}

func TestAnEditToSomethingNotSetUpIsNotNamedInTheFixPrompt(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{{Kind: kindInstructions, Title: "Say it once", Change: "x", Existing: "~/.claude/CLAUDE.md", Effect: effectReducesWork, Citations: []string{"S1:p3", "S2:p3", "S3:p3"}, Signal: Signal{Type: signalShell, Value: "gh pr view"}}}, d, status.Statuses{}, shipped())
	c.verify(d, workSetup(), shipped())
	x := byTitle(c)["Say it once"]
	if !x.Verified || x.Item.Existing != "" || strings.Contains(x.Item.Text[store.SlotFixPrompt], "This edits") || x.Proposal.Existing == "" {
		t.Fatalf("%+v", x)
	}
	setup := workSetup()
	setup.account.Instructions = []inventory.File{{Path: "~/.claude/CLAUDE.md"}}
	c.verify(d, setup, shipped())
	if x.Item.Existing == "" || !strings.Contains(x.Item.Text[store.SlotFixPrompt], "This edits ~/.claude/CLAUDE.md") {
		t.Fatalf("once set up %+v", x.Item)
	}
}

func TestMovedWorkCountsTheProposalsShareWhenItBeatsTheFirstCall(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{{Kind: kindSkillChange, Title: "Move fixing into /review", Change: "x", Existing: "review", Effect: effectRemovesTurns, Share: 90,
		Citations: []string{"S1:p2", "S2:p2", "S3:p2"}, Signal: Signal{Type: SignalTool, Value: "Edit"}}}, d, status.Statuses{}, shipped())
	c.verify(d, workSetup(), shipped())
	// 90% of three one-minute waits and $0.20 of calls, over 14 days, scaled
	// to 30; the first call alone is half a minute and $0.10.
	s := byTitle(c)["Move fixing into /review"].Item.Savings
	if s.MinutesPerMonth == nil || *s.MinutesPerMonth != 6 || s.USDPerMonth == nil || s.USDPerMonth.String() != "1.16" {
		t.Fatalf("%+v", s)
	}
	if !strings.Contains(s.Basis, "Counted 90% of the wait and spend of 3 cited prompts") || !strings.Contains(s.Basis, "90% is the proposal's estimate") {
		t.Fatalf("basis %q", s.Basis)
	}
}

func TestAModelItemCitesItsTurnsAndRunsAsCases(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace(proposals(), d, status.Statuses{}, shipped())
	c.verify(d, workSetup(), shipped())
	got := byTitle(c)

	prs := got["A prs script"].Item
	if len(prs.Checks) != 1 || prs.Checks[0].Block != "propose" || len(prs.Checks[0].Occurrences) != 4 {
		t.Fatalf("prs checks %+v", prs.Checks)
	}
	cases := prs.Checks[0].Occurrences
	for i, o := range cases {
		if o.Asked != "which of my PRs are approved?" || o.Detail != "" || o.Ended != "" || o.EvidenceID == "" {
			t.Errorf("turn case %d %+v", i, o)
		}
		if i > 0 && o.At.After(cases[i-1].At) {
			t.Errorf("case %d is newer than the one before it", i)
		}
	}
	job := got["Run the catalog job on Sonnet"].Item
	if len(job.Checks) != 1 || len(job.Checks[0].Occurrences) != 3 {
		t.Fatalf("job checks %+v", job.Checks)
	}
	for i, o := range job.Checks[0].Occurrences {
		if o.Asked != "" || o.Detail != "unattended run in costdev" || o.SessionID == "" {
			t.Errorf("run case %d %+v", i, o)
		}
	}
	if fix := prs.Text[store.SlotFixPrompt]; strings.Count(fix, "Show me the exact change before you save it.") != 1 {
		t.Fatalf("fix prompt is wrapped once: %q", fix)
	}
}

func TestAProposalThatGradesThePersonIsRejected(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	p := proposals()[2]
	p.Problem = "Your setup scores 40% on automation."
	c.replace([]proposal{p}, d, status.Statuses{}, shipped())
	c.verify(d, workSetup(), shipped())
	x := byTitle(c)["A prs script"]
	if x.Verified || !strings.Contains(x.Rejection, `grades the person with "40%"`) {
		t.Fatalf("verified %v rejection %q", x.Verified, x.Rejection)
	}
}

// A change can hold shell, whose % is not a percentage.
func TestAChangeWithAShellPercentIsNotRejected(t *testing.T) {
	d := workHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	p := proposals()[2]
	p.Change = "Write ~/bin/prs, which prints `date +%F` and the approved PRs."
	c.replace([]proposal{p}, d, status.Statuses{}, shipped())
	c.verify(d, workSetup(), shipped())
	if x := byTitle(c)["A prs script"]; !x.Verified {
		t.Fatalf("rejection %q", x.Rejection)
	}
}

func TestAModelItemDropsAQuoteThatIsNotAPersonsPrompt(t *testing.T) {
	d := workHistory()
	turn, ok := d.Turn("S1:p3")
	if !ok {
		t.Fatal("no S1:p3")
	}
	turn.Parsed.Prompt.Prompt = false
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace(proposals(), d, status.Statuses{}, shipped())
	c.verify(d, workSetup(), shipped())
	cases := byTitle(c)["A prs script"].Item.Checks[0].Occurrences
	if len(cases) != 4 {
		t.Fatalf("every case stays: %+v", cases)
	}
	empty := 0
	for _, o := range cases {
		if o.Asked == "" {
			empty++
		}
	}
	if empty != 1 {
		t.Fatalf("%d quotes cleared, want 1: %+v", empty, cases)
	}
}
