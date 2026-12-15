package propose

import (
	"fmt"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"math"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/history/historytest"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/inventory"
	"github.com/shopspring/decimal"
)

func TestCostEffectsAreFiguredFromEveryMatchingPrompt(t *testing.T) {
	d := costHistory()
	firsts, seconds := []string{"S1:p1", "S2:p1", "S3:p1"}, []string{"S1:p2", "S2:p2", "S3:p2"}
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{
		{Kind: kindSkillChange, Title: "Run /explain on Sonnet", Change: "model: claude-sonnet-5-5", Existing: "explain", Effect: effectReprices, FromModel: "claude-opus-5-5", ToModel: "claude-sonnet-5-5", Citations: firsts, Signal: Signal{Type: signalSkill, Value: "explain"}},
		{Kind: kindSetting, Title: "Compact at 200k", Change: `"autoCompactWindow": 200000`, Effect: effectShrinksContext, Citations: seconds, Signal: Signal{Type: signalContext, Value: "200000"}},
		{Kind: kindSetting, Title: "Compact before a break", Change: "idleCompaction", Effect: effectAvoidsRebuilds, Citations: seconds, Signal: Signal{Type: signalCacheRebuild, Value: "idle"}},
		{Kind: kindSetting, Title: "Shrink without a limit", Change: "x", Effect: effectShrinksContext, Citations: seconds, Signal: Signal{Type: signalCacheRebuild}},
		{Kind: kindModel, Title: "To a model nobody prices", Change: "x", Effect: effectReprices, FromModel: "claude-opus-5-5", ToModel: "no-such-model", Citations: firsts, Signal: Signal{Type: signalSkill, Value: "explain"}},
	}, d, status.Statuses{}, shipped())
	c.verify(d, agentSetup{account: inventory.Inventory{Skills: []inventory.Entry{{Name: "explain"}}}}, shipped())
	got := byTitle(c)
	for title, want := range map[string]struct{ usd, basis string }{
		"Run /explain on Sonnet":   {"", "8 calls on claude-opus-5-5 in the 4 prompts or runs the signal matched"},
		"Compact at 200k":          {"4.29", "The input above 200000 tokens in 4 calls"},
		"Compact before a break":   {"3.43", "What 4 priced cache rebuilds"},
		"Shrink without a limit":   {"", "needs a context signal"},
		"To a model nobody prices": {"", "no-such-model is not in the price catalog"},
	} {
		x := got[title]
		if !x.Verified || !strings.Contains(x.Item.Savings.Basis, want.basis) {
			t.Errorf("%s: verified %v %s %s", title, x.Verified, x.Rejection, x.Item.Savings.Basis)
			continue
		}
		if usd := x.Item.Savings.USDPerMonth; want.usd != "" && (usd == nil || usd.String() != want.usd) {
			t.Errorf("%s: usd %v", title, usd)
		}
	}
}

func TestSavingsUnderTheThresholdsShowNoFigure(t *testing.T) {
	i, four, small := &store.Recommendation{}, 4, historytest.USD("0.99")
	i.Savings = &store.Savings{MinutesPerMonth: &four, USDPerMonth: &small, Basis: "basis."}
	showSavings(i)
	if i.Savings.MinutesPerMonth != nil || i.Savings.USDPerMonth != nil || i.Savings.Basis != "basis. Too small to show a figure." {
		t.Fatalf("%+v", i.Savings)
	}
	five, dollar := 5, historytest.USD("1.004")
	i.Savings = &store.Savings{MinutesPerMonth: &five, USDPerMonth: &dollar, Basis: "basis."}
	showSavings(i)
	if *i.Savings.MinutesPerMonth != 5 || i.Savings.USDPerMonth.String() != "1" {
		t.Fatalf("%+v", i.Savings)
	}
}

func TestRepricingFiguresBothSidesAtTheCatalogsRates(t *testing.T) {
	d := costHistory()
	explain := Signal{Type: signalSkill, Value: "explain"}
	if s := reprice(d, explain, occurrencesOf(d, explain, defaultThresholds()), "claude-opus-5-5", "claude-sonnet-5-5"); s.USDPerMonth == nil || !s.USDPerMonth.IsPositive() || !strings.HasPrefix(s.Basis, "8 calls on claude-opus-5-5") {
		t.Fatalf("%+v", s)
	}
	if s := reprice(d, explain, occurrencesOf(d, explain, defaultThresholds()), "claude-sonnet-5-5", "claude-opus-5-5"); s.USDPerMonth != nil || !strings.Contains(s.Basis, "no calls on claude-sonnet-5-5") {
		t.Fatalf("no calls: %+v", s)
	}
	// A model signal names the model the change moves from.
	opus := Signal{Type: signalModel, Value: "claude-opus-5-5"}
	if s := reprice(d, opus, occurrencesOf(d, opus, defaultThresholds()), "", "claude-sonnet-5-5"); s.USDPerMonth == nil || !strings.Contains(s.Basis, "calls on claude-opus-5-5") {
		t.Fatalf("model signal: %+v", s)
	}
	if s := reprice(d, Signal{Type: SignalNone}, nil, "claude-opus-5-5", "claude-sonnet-5-5"); s.USDPerMonth != nil || !strings.Contains(s.Basis, "needs a signal") {
		t.Fatalf("no signal: %+v", s)
	}
}

func TestRemovedPromptsCountTheirOwnCallsAndCitedJobRuns(t *testing.T) {
	h := historytest.New()
	for i := range 3 {
		s := h.SessionOf(fmt.Sprintf("claude:s%d", i), 18+i, historytest.Attended("cli-ai"))
		s.Prompt(0, "start research").Tool(0.5, "Agent {}").Answer(1).
			Prompt(10, "status?").Answer(11)
		// The subagent's late calls land in the status prompt's turn.
		h.SessionOf(fmt.Sprintf("claude:s%d:agent", i), 18+i, collected.SessionMeta{Source: "claude", Subagent: true}).CallOf(10.5, true, "claude-opus-5-5", "5.00")
		h.SessionOf(fmt.Sprintf("claude:j%d", i), 18+i, historytest.Job("costdev")).Prompt(0, "nightly").CallOf(1, false, "claude-opus-5-5", "")
	}
	d := history.NewDigest(history.IndexReport(h.R), account, windowStart)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{
		{Kind: kindScript, Title: "Status", Change: "x", Effect: effectRemovesTurns, Citations: []string{"S1:p2", "S2:p2", "S3:p2"}, Signal: Signal{Type: signalProject, Value: "cli-ai"}},
		{Kind: kindHook, Title: "Drop the job", Change: "x", Effect: effectRemovesTurns, Citations: []string{"J1"}, Signal: Signal{Type: signalJob, Value: "J1"}},
		{Kind: kindHook, Title: "An unknown job", Change: "x", Effect: effectReducesWork, Citations: []string{"S1:p1", "S2:p1", "S3:p1"}, Signal: Signal{Type: signalJob, Value: "J7"}},
	}, d, status.Statuses{}, shipped())
	c.verify(d, agentSetup{}, shipped())
	got := byTitle(c)
	status := got["Status"].Item.Savings
	if status.USDPerMonth != nil || !strings.Contains(status.Basis, "all the wait and spend of 3 cited prompts whose answer did no work") || strings.Contains(status.Basis, "No spend") {
		t.Fatalf("status %+v", status)
	}
	if job := got["Drop the job"].Item.Savings; !strings.Contains(job.Basis, "3 job runs") || !strings.Contains(job.Basis, "No spend is shown: 3 calls had no price.") || job.USDPerMonth != nil {
		t.Fatalf("job %+v", job)
	}
	if unknown := got["An unknown job"]; unknown.Verified || unknown.Item.Signal.Value != "" || !strings.Contains(unknown.Rejection, "needs a value") {
		t.Fatalf("unknown job %+v", unknown)
	}
}

func TestUnpricedRebuildsAndAnEmptyWindowGiveNoFigure(t *testing.T) {
	h := historytest.New()
	h.R.Activity.CacheRebuilds = &collected.CacheRebuilds{}
	for i := range 3 {
		s := h.SessionOf(fmt.Sprintf("claude:s%d", i), 18+i, historytest.Attended("cli-ai"))
		s.Prompt(0, "back").Answer(1)
		last := h.R.Usage[len(h.R.Usage)-1]
		h.R.Activity.CacheRebuilds.Rebuilds = append(h.R.Activity.CacheRebuilds.Rebuilds, collected.CacheRebuild{UsageID: last.ID, Cause: collected.RebuildIdle})
	}
	d := history.NewDigest(history.IndexReport(h.R), account, windowStart)
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{{Kind: kindSetting, Title: "Idle", Change: "x", Effect: effectAvoidsRebuilds, Citations: []string{"S1:p1", "S2:p1", "S3:p1"}, Signal: Signal{Type: signalCacheRebuild}}}, d, status.Statuses{}, shipped())
	c.verify(d, agentSetup{}, shipped())
	if s := byTitle(c)["Idle"].Item.Savings; s.Basis != "No saving: the matched cache rebuilds have no price." {
		t.Fatalf("%+v", s)
	}
	if scale := monthScale(history.NewDigest(history.IndexReport(nil), account, windowStart)); !scale.Equal(historytest.USD("1")) {
		t.Fatalf("scale %s", scale)
	}
}

func TestAnEstimatedShareOfTheCitedWorkIsCounted(t *testing.T) {
	d := workHistory()
	cite := []string{"S1:p3", "S2:p3", "S3:p3", "S4:p3"}
	shell := Signal{Type: signalShell, Value: "gh pr view"}
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{
		{Kind: kindScript, Title: "All of it", Change: "x", Effect: effectRemovesTurns, Citations: cite, Signal: shell},
		{Kind: kindInstructions, Title: "Half of it", Change: "x", Effect: effectReducesWork, Share: 50, Citations: cite, Signal: shell},
		{Kind: kindHook, Title: "None of it", Change: "x", Effect: effectReducesWork, Citations: cite, Signal: shell},
	}, d, status.Statuses{}, shipped())
	c.verify(d, agentSetup{}, shipped())
	got := byTitle(c)
	all, half := got["All of it"].Item.Savings, got["Half of it"].Item.Savings
	// Half of four four-minute waits, scaled; the reply time is only counted for a prompt removed outright.
	if all.MinutesPerMonth == nil || half.MinutesPerMonth == nil || *all.MinutesPerMonth != 51 || *half.MinutesPerMonth != 17 {
		t.Fatalf("all %+v half %+v", all, half)
	}
	if !strings.Contains(half.Basis, "50% of the wait and spend of 4 cited prompts") || !strings.Contains(half.Basis, "50% is the proposal's estimate") {
		t.Fatalf("basis %q", half.Basis)
	}
	if none := got["None of it"].Item.Savings; none.MinutesPerMonth != nil || !strings.Contains(none.Basis, "removes none of the cited work") {
		t.Fatalf("none %+v", none)
	}
}

func TestARedoSignalCountsEveryRepeatInFull(t *testing.T) {
	h := historytest.New()
	for i := range 3 {
		s := h.SessionOf(fmt.Sprintf("claude:s%d", i), 18+i, historytest.Attended("cli-ai"))
		s.Command(0, "pr").Tool(0.5, `Bash {"command":"gh pr create --title x"}`).Answer(1).
			Prompt(2, "simpler").Tool(2.5, `Bash {"command":"gh pr edit 7 --body y"}`).Answer(3).
			Prompt(5, "more human").Tool(5.5, `Bash {"command":"gh pr edit 7 --body z"}`).Answer(6)
	}
	d := history.NewDigest(history.IndexReport(h.R), account, windowStart)
	if n := len(occurrencesOf(d, Signal{Type: signalRedo, Value: "gh pr edit"}, defaultThresholds())); n != 3 {
		t.Fatalf("a first edit is not a redo: %d", n)
	}
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{{Kind: kindSkillChange, Existing: "pr", Title: "Short PR bodies", Change: "x", Effect: effectRemovesTurns,
		Citations: []string{"S1:p3", "S2:p3", "S3:p3"}, Signal: Signal{Type: signalRedo, Value: "gh pr edit"}}}, d, status.Statuses{}, shipped())
	c.verify(d, agentSetup{account: inventory.Inventory{Skills: []inventory.Entry{{Name: "pr"}}}}, shipped())
	got := byTitle(c)["Short PR bodies"]
	// Three redos, each a one-minute wait after two minutes of replying, over 14 days, scaled to 30.
	if s := got.Item.Savings; !got.Verified || s.MinutesPerMonth == nil || *s.MinutesPerMonth != 19 || !strings.Contains(s.Basis, "3 prompts whose answer redid gh pr edit") {
		t.Fatalf("%+v %+v", got, s)
	}
}

// forkHistory is three sessions running /review, each five calls that send
// 300k tokens of context read from the cache at $5 a million, with a
// subagent per session for each of subagents' first-call inputs.
func forkHistory(subagents ...int64) *history.Digest {
	h := historytest.New()
	read := historytest.USD("5")
	h.R.Activity.APICost.Models = map[string]collected.ModelCost{"claude / claude-opus-5-5": {Model: "claude-opus-5-5", Rate: &collected.Rate{USDPerMillion: collected.TokenPrices{CacheRead: &read}}}}
	for i := range 3 {
		s := h.SessionOf(fmt.Sprintf("claude:s%d", i), 18+i, historytest.Attended("cli-ai"))
		s.Command(0, "review")
		for c := range 4 {
			s.Tool(0.1+float64(c)/10, `Read {"file_path":"a.go"}`).Tokens(300_000)
		}
		s.Answer(1).Tokens(300_000)
	}
	for i, first := range subagents {
		// Only a subagent's first call is its starting context.
		h.SessionOf(fmt.Sprintf("claude:s%d:agent", i), 18+i, collected.SessionMeta{Source: "claude", Subagent: true}).
			Call(0.5, true).Tokens(first).Call(0.6, true).Tokens(5_000_000)
	}
	return history.NewDigest(history.IndexReport(h.R), account, windowStart)
}

func TestForkingASkillSavesTheSessionContextItsCallsReadAgain(t *testing.T) {
	d := forkHistory()
	s, ok := forkSaving(d, "/review")
	if !ok || s.USDPerMonth == nil || !s.USDPerMonth.IsPositive() || !strings.Contains(s.Basis, "Forking /review: its 15 calls in 3 runs") || !strings.Contains(s.Basis, "30,000 tokens, as no subagent in the window shows it") {
		t.Fatalf("%+v %v", s, ok)
	}
	// 270k tokens a call at $5 a million read from the cache.
	if want := historytest.USD("1.35").Mul(historytest.USD("15")).Mul(monthScale(d)).Round(2); !s.USDPerMonth.Round(2).Equal(want) {
		t.Fatalf("usd %s, want %s", s.USDPerMonth, want)
	}
	if _, ok := forkSaving(d, "deploy"); ok {
		t.Fatal("a skill never run saves nothing")
	}
}

func TestAForkedSubagentStartsWithTheMedianFirstCallOfThePersonsSubagents(t *testing.T) {
	d := forkHistory(10_000, 90_000, 50_000)
	s, ok := forkSaving(d, "review")
	if !ok || !strings.Contains(s.Basis, "(50,000 tokens, the median first call of your subagents)") {
		t.Fatalf("%+v %v", s, ok)
	}
	// 250k tokens a call at $5 a million read from the cache.
	if want := historytest.USD("1.25").Mul(historytest.USD("15")).Mul(monthScale(d)).Round(2); s.USDPerMonth == nil || !s.USDPerMonth.Round(2).Equal(want) {
		t.Fatalf("usd %s, want %s", s.USDPerMonth, want)
	}
}

func TestVerifyAddsAForkSavingToTheItemsOwn(t *testing.T) {
	d := forkHistory()
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{{Kind: kindSkillChange, Title: "Fork /review", Change: "context: fork", Existing: "review", Forks: "review", Effect: effectRemovesTurns,
		Citations: []string{"S1:p1", "S2:p1", "S3:p1"}, Signal: Signal{Type: signalSkill, Value: "review"}}}, d, status.Statuses{}, shipped())
	c.verify(d, agentSetup{account: inventory.Inventory{Skills: []inventory.Entry{{Name: "review"}}}}, shipped())
	x := byTitle(c)["Fork /review"]
	fork, ok := forkSaving(d, "review")
	if !x.Verified || !ok {
		t.Fatalf("%+v %v", x, ok)
	}
	// The effect saves each cited prompt's first call, $0.10, and the fork
	// every call's inherited context.
	s := x.Item.Savings
	if want := historytest.USD("0.30").Mul(monthScale(d)).Add(*fork.USDPerMonth).Round(2); s.USDPerMonth == nil || !s.USDPerMonth.Equal(want) {
		t.Fatalf("usd %v, want %s: %s", s.USDPerMonth, want, s.Basis)
	}
	if !strings.Contains(s.Basis, "the first model call of 3 cited prompts") || !strings.Contains(s.Basis, ". Also: Forking /review: its 15 calls") {
		t.Fatalf("basis %q", s.Basis)
	}
}

func TestACallAboveAnInputTierReadsTheCacheAtTheTiersPrice(t *testing.T) {
	d := costHistory()
	big := Signal{Type: signalContext, Value: "200000"}
	base, tier, top := historytest.USD("5"), historytest.USD("10"), historytest.USD("20")
	d.Rates["claude-opus-5-5"] = &collected.Rate{USDPerMillion: collected.TokenPrices{CacheRead: &base}, InputTiers: []collected.RateTier{
		{AboveInputTokens: 200_000, USDPerMillion: collected.TokenPrices{CacheRead: &tier}},
		{AboveInputTokens: 1_000_000, USDPerMillion: collected.TokenPrices{CacheRead: &top}},
	}}
	// Four 300k calls, each 100k above the signal at $10 a million.
	if s := shrink(d, big, occurrencesOf(d, big, defaultThresholds())); s.USDPerMonth == nil || !s.USDPerMonth.Equal(historytest.USD("4").Mul(monthScale(d))) {
		t.Fatalf("%+v", s)
	}
	if read, ok := readPrice(d, "claude-opus-5-5", 200_000); !ok || !read.Equal(base) {
		t.Fatalf("at the tier's bound: %s %v", read, ok)
	}
	d.Rates["claude-opus-5-5"] = &collected.Rate{USDPerMillion: collected.TokenPrices{CacheRead: &base}, InputTiersUnknown: true}
	if s := shrink(d, big, occurrencesOf(d, big, defaultThresholds())); s.USDPerMonth != nil || s.Basis != "No saving: claude-opus-5-5 has no cache-read price." {
		t.Fatalf("unknown tiers: %+v", s)
	}
}

// costHistory is the cost fixture, digested.
func costHistory() *history.Digest {
	return history.NewDigest(history.IndexReport(historytest.CostHistory().R), account, windowStart)
}

func TestContextAndRebuildSavingsTakeTheTimeTheirTokensAdd(t *testing.T) {
	h := historytest.New()
	historytest.TimedCalls(h)
	read, extra := historytest.USD("5"), historytest.USD("0.40")
	h.R.Activity.APICost.Models = map[string]collected.ModelCost{"claude / claude-opus-5-5": {Model: "claude-opus-5-5", Rate: &collected.Rate{USDPerMillion: collected.TokenPrices{CacheRead: &read}}}}
	h.R.Activity.CacheRebuilds = &collected.CacheRebuilds{}
	// Three calls reading 6.2M tokens from the cache, timed as the fit has it.
	const big = 6_200_000
	for i := range 3 {
		h.SessionOf(fmt.Sprintf("claude:big%d", i), 18+i, historytest.Attended("cli-ai")).Prompt(0, "go on").Answer((2 + 0.01*big/1000) / 60)
		u := &h.R.Usage[len(h.R.Usage)-1]
		in, cached := int64(big), int64(big)
		u.Tokens.InputTokens, u.Tokens.CachedInputTokens = &in, &cached
		h.R.Activity.CacheRebuilds.Rebuilds = append(h.R.Activity.CacheRebuilds.Rebuilds, collected.CacheRebuild{UsageID: u.ID, SessionID: u.SessionID, Cause: collected.RebuildIdle, Tokens: big, ExtraUSD: &extra})
	}
	d := history.NewDigest(history.IndexReport(h.R), account, windowStart)
	cite := []string{}
	for _, s := range d.Sessions {
		for _, turn := range s.Turns {
			if strings.HasPrefix(s.SessionID, "claude:big") {
				cite = append(cite, turn.Label)
			}
		}
	}
	c := &Candidates{Items: map[string]*Candidate{}, Calls: map[string]Call{}}
	c.replace([]proposal{
		{Kind: kindSetting, Title: "Compact at 200k", Change: "x", Effect: effectShrinksContext, Citations: cite, Signal: Signal{Type: signalContext, Value: "200000"}},
		{Kind: kindSetting, Title: "Compact before a break", Change: "x", Effect: effectAvoidsRebuilds, Citations: cite, Signal: Signal{Type: signalCacheRebuild, Value: "idle"}},
	}, d, status.Statuses{}, shipped())
	c.verify(d, agentSetup{}, shipped())
	scale := monthScale(d).InexactFloat64()
	got := byTitle(c)
	for title, seconds := range map[string]float64{
		// 6M tokens above the signal in each call, read from the cache.
		"Compact at 200k": d.Fit.Cached * 3 * (big - 200_000),
		// Each rebuild sent its context uncached instead of reading it.
		"Compact before a break": (d.Fit.Uncached - d.Fit.Cached) * 3 * big,
	} {
		s := got[title].Item.Savings
		if want := int(math.Round(seconds * scale / 60)); s.MinutesPerMonth == nil || *s.MinutesPerMonth != want || want < minMinutes {
			t.Errorf("%s: minutes %v, want %d", title, s.MinutesPerMonth, want)
		}
		if !strings.Contains(s.Basis, "The time is the wait those tokens add at the speed your own 43 timed calls show") {
			t.Errorf("%s: basis %q", title, s.Basis)
		}
	}
}

// TestAMonthlySavingIsScaledAndNamesTheFittedSpeed holds monthly()'s minutes
// and its basis sentence, which the speed fixture's 40 timed calls set.
func TestAMonthlySavingIsScaledAndNamesTheFittedSpeed(t *testing.T) {
	h := historytest.New()
	historytest.TimedCalls(h)
	d := history.NewDigest(history.IndexReport(h.R), account, windowStart)
	scale := monthScale(d)
	s := monthly(d, historytest.USD("1"), func(s history.Speed) float64 { return s.Uncached * 3_000_000 }, "basis")
	wantMinutes := int(decimal.NewFromInt(600).Mul(scale).Div(decimal.NewFromInt(60)).Round(0).IntPart())
	if s.MinutesPerMonth == nil || *s.MinutesPerMonth != wantMinutes || !s.USDPerMonth.Equal(scale) {
		t.Fatalf("%+v, want %d minutes and $%s", s, wantMinutes, scale)
	}
	if !strings.HasPrefix(s.Basis, "basis, scaled to a month. The time is the wait those tokens add at the speed your own 40 timed calls show (20.0s per 100k tokens sent uncached") {
		t.Fatalf("basis %q", s.Basis)
	}
}
