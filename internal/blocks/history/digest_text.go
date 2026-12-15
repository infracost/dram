package history

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/text"
	"github.com/shopspring/decimal"
)

// Caps on the text of each prompt and reply in a digest, and the size past
// which a digest summarizes, shortens and then leaves out history.
const (
	digestPrompt      = 400
	digestReply       = 200
	digestShortPrompt = 200
	digestMaxBytes    = 600_000
)

// Text is the digest as the proposal call reads it, fitted to
// digestMaxBytes as Fitted says.
func (d *Digest) Text() string {
	text, _ := d.Fitted()
	return text
}

// Fitted is the digest's text and how much of the window it holds. It
// renders every prompt in full if that fits; else it keeps notable prompts
// in full and collapses each run of ordinary ones into a summary line; else
// it also shortens the notable prompts and leaves out replies; else it
// leaves out the episodes that cost least, saying how many.
func (d *Digest) Fitted() (string, Coverage) { return d.FittedTo(nil, digestMaxBytes) }

// FittedTo is Fitted over the sessions in keep, every session when keep is
// nil, in at most maxBytes or digestMaxBytes, whichever is less. Labels,
// totals and Coverage.Sessions still cover the whole window.
func (d *Digest) FittedTo(keep map[*Session]bool, maxBytes int) (string, Coverage) {
	r := d.renderer()
	var all map[*Episode]bool
	kept := d.Episodes()
	note := ""
	if keep != nil {
		all = map[*Episode]bool{}
		kept = slices.DeleteFunc(kept, func(e *Episode) bool { return !keep[e.Session] })
		for _, e := range kept {
			all[e] = true
		}
		note = fmt.Sprintf("\n(%s not sampled, to fit the AI budget)\n", text.Plural(len(d.Sessions)-len(keep), "session"))
	}
	limit := min(maxBytes, digestMaxBytes) - len(note)
	fitted := func(out string, c Coverage) (string, Coverage) {
		if keep != nil {
			out += note
			c.Bytes, c.Sampled = len(out), true
		}
		return out, c
	}
	if text, c := r.render(all, style{prompt: digestPrompt, reply: digestReply}); len(text) <= limit {
		return fitted(text, c)
	}
	notable := notable(d.Sessions)
	if text, c := r.render(all, style{prompt: digestPrompt, reply: digestReply, notable: notable}); len(text) <= limit {
		return fitted(text, c)
	}
	short := style{prompt: digestShortPrompt, notable: notable}
	text, c := r.render(all, short)
	slices.SortStableFunc(kept, func(a, b *Episode) int { return spendOrder(b.Turns, a.Turns) })
	for len(text) > limit && len(kept) > 0 {
		kept = kept[:len(kept)*9/10]
		shown := map[*Episode]bool{}
		for _, e := range kept {
			shown[e] = true
		}
		text, c = r.render(shown, short)
		text += leftOut(d.Sessions, keep, shown)
		c.Bytes = len(text)
	}
	return fitted(text, c)
}

// leftOut is the line that says how many of sessions shown leaves out
// whole, and how many episodes it leaves out of the sessions it keeps part
// of, or "" when it leaves out none. Sessions outside a non-nil keep are not
// counted: they were not sampled.
func leftOut(sessions []*Session, keep map[*Session]bool, shown map[*Episode]bool) string {
	whole, episodes := 0, 0
	for _, s := range sessions {
		if keep != nil && !keep[s] {
			continue
		}
		dropped := 0
		for _, e := range s.Episodes {
			dropped += boolCount(!shown[e])
		}
		if dropped == len(s.Episodes) {
			whole++
		} else {
			episodes += dropped
		}
	}
	parts := []string{}
	if whole > 0 {
		parts = append(parts, text.Plural(whole, "cheaper session"))
	}
	if episodes > 0 {
		parts = append(parts, text.Plural(episodes, "cheaper episode"))
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("\n(%s left out for size)\n", strings.Join(parts, " and "))
}

// Coverage is how much of the window's attended history a proposal call
// read: its sessions and prompts, how many of each the history held, how
// many prompts it read only as part of a summary line, and whether prompts
// were shortened and replies left out to fit.
type Coverage struct {
	Sessions      int `json:"sessions"`
	SessionsShown int `json:"sessions_shown"`
	Prompts       int `json:"prompts"`
	// PromptsShown are the prompts rendered one by one, and
	// PromptsSummarised those rendered only in a summary line.
	PromptsShown      int  `json:"prompts_shown"`
	PromptsSummarised int  `json:"prompts_summarised,omitempty"`
	Shortened         bool `json:"shortened,omitempty"`
	Bytes             int  `json:"bytes"`
	// Sampled is set when the budget covered only some sessions: AllotmentUSD
	// is what the call could spend, FullReadUSD what reading them all costs,
	// and Paced is set when the 7-day pace, not the 30-day budget, set it.
	Sampled      bool            `json:"sampled,omitempty"`
	Paced        bool            `json:"paced,omitempty"`
	AllotmentUSD decimal.Decimal `json:"allotment_usd,omitzero"`
	FullReadUSD  decimal.Decimal `json:"full_read_usd,omitzero"`
}

// Complete reports whether the call read every prompt one by one and in
// full.
func (c Coverage) Complete() bool {
	return c.SessionsShown == c.Sessions && c.PromptsShown == c.Prompts && !c.Shortened
}

// spend is what turns cost, their subagents' calls included, and whether
// every call had a price.
func spend(turns []*Turn) (decimal.Decimal, bool) {
	out, priced := decimal.Zero, true
	for _, t := range turns {
		out, priced = out.Add(t.Parsed.SpendHighUSD), priced && t.Parsed.Priced
	}
	return out, priced
}

// peak is the largest request turns sent, in input tokens.
func peak(turns []*Turn) int64 {
	out := int64(0)
	for _, t := range turns {
		out = max(out, t.Context)
	}
	return out
}

// spendOrder orders turns by what they cost.
func spendOrder(a, b []*Turn) int {
	x, _ := spend(a)
	y, _ := spend(b)
	return x.Cmp(y)
}

// bySpend orders sessions by what they cost.
func bySpend(a, b *Session) int { return spendOrder(a.Turns, b.Turns) }

// style is how the digest renders prompts: the runes of each prompt and
// reply it keeps, and, when notable is set, which prompts it renders one by
// one, collapsing each run of two or more others into a summary line.
type style struct {
	prompt, reply int
	notable       map[*Turn]bool
}

// renderer renders a digest more than once, as fitted tries each stage:
// it writes the heading, totals and behavior once, and cleans each prompt
// and reply once for each cap it is rendered at.
type renderer struct {
	d    *Digest
	head string
	// cleaned are prompts and replies as clean returns them.
	cleaned map[cleanKey]string
	// maxFlags, when set, caps a turn's flags and background-task lines, so
	// one turn's line has a bounded size.
	maxFlags int
}

// cleanKey names one turn's prompt or reply at a cap.
type cleanKey struct {
	turn  *Turn
	reply bool
	runes int
}

func (d *Digest) renderer() *renderer {
	var b strings.Builder
	fmt.Fprintf(&b, "# Account %s, %s to %s\n", d.Account.Label, d.Since.Format(time.DateOnly), d.Until.Format(time.DateOnly))
	d.renderTotals(&b)
	d.renderBehaviour(&b)
	return &renderer{d: d, head: b.String(), cleaned: map[cleanKey]string{}}
}

// clean is clean(text, runes) for a turn's prompt or reply, from the cache
// when this renderer has cleaned it at that cap before.
func (r *renderer) clean(t *Turn, reply bool, runes int) string {
	k := cleanKey{t, reply, runes}
	if out, ok := r.cleaned[k]; ok {
		return out
	}
	text := t.Parsed.Prompt.Text
	if reply {
		text = t.Reply
	}
	r.cleaned[k] = Clean(text, runes)
	return r.cleaned[k]
}

// render is the digest with the episodes shown, every episode when shown is
// nil, in session order, and how much of the window that holds.
func (r *renderer) render(shown map[*Episode]bool, st style) (string, Coverage) {
	d := r.d
	c := Coverage{Sessions: len(d.Sessions), Shortened: st.prompt < digestPrompt || st.reply < digestReply}
	var b strings.Builder
	b.WriteString(r.head)
	for _, s := range d.Sessions {
		c.Prompts += len(s.Turns)
		episodes := slices.DeleteFunc(slices.Clone(s.Episodes), func(e *Episode) bool { return shown != nil && !shown[e] })
		if len(episodes) == 0 {
			continue
		}
		c.SessionsShown++
		individual, summarized := r.renderSession(&b, s, episodes, st)
		c.PromptsShown, c.PromptsSummarised = c.PromptsShown+individual, c.PromptsSummarised+summarized
	}
	if len(d.JobList) > 0 {
		b.WriteString("\n# Unattended jobs, grouped by identical opening request\n")
		for _, j := range d.JobList {
			days := map[string]bool{}
			for _, r := range j.Runs {
				days[r.At.Format(time.DateOnly)] = true
			}
			spent := []string{}
			for _, m := range slices.Sorted(maps.Keys(j.Spend)) {
				spent = append(spent, text.Dollars(j.Spend[m])+" "+m)
			}
			if j.Unpriced > 0 {
				spent = append(spent, fmt.Sprintf("%d unpriced calls", j.Unpriced))
			}
			fmt.Fprintf(&b, "- %s %d runs on %d days | project %s | %s\n  > %s\n", j.Label, len(j.Runs), len(days), j.Project, strings.Join(spent, ", "), j.Request)
		}
	}
	c.Bytes = b.Len()
	return b.String(), c
}

// renderSession writes a session's header and episodes, and returns how many
// prompts it rendered one by one and how many only in a summary line.
func (r *renderer) renderSession(b *strings.Builder, s *Session, episodes []*Episode, st style) (individual, summarized int) {
	renderSessionHeader(b, s.Label, s)
	for _, e := range episodes {
		if e.N > 0 {
			renderEpisodeHeader(b, s.Label, e)
		}
		i, n := r.renderTurns(b, e.Turns, st)
		individual, summarized = individual+i, summarized+n
	}
	return individual, summarized
}

// renderSessionHeader writes a session's header under title, its label in a
// digest.
func renderSessionHeader(b *strings.Builder, title string, s *Session) {
	switches, compactions := 0, 0
	models := map[string]bool{}
	for _, t := range s.Turns {
		switches += boolCount(t.Switched)
		compactions += boolCount(t.Compacted)
		for _, m := range t.Models {
			models[m] = true
		}
	}
	fmt.Fprintf(b, "\n## %s | project %s | %s | %d prompts | %s | models %s", title, s.Project, s.Start.Format("2006-01-02 15:04"), len(s.Turns), money(spend(s.Turns)), strings.Join(slices.Sorted(maps.Keys(models)), ","))
	if switches > 0 {
		fmt.Fprintf(b, " | %d model switches", switches)
	}
	if compactions > 0 {
		fmt.Fprintf(b, " | %d compactions", compactions)
	}
	if p := peak(s.Turns); p > 0 {
		fmt.Fprintf(b, " | peak context %dk", p/1000)
	}
	b.WriteString("\n")
}

// renderEpisodeHeader writes an episode's sub-header: its times, its start
// dated when it starts on another day than its session and its end when it
// ends on another day than it starts, its prompts, spend and peak context.
func renderEpisodeHeader(b *strings.Builder, title string, e *Episode) {
	first, last := e.Turns[0].Parsed, e.Turns[len(e.Turns)-1].Parsed
	clock := func(at, day time.Time) string {
		if at.Format(time.DateOnly) != day.Format(time.DateOnly) {
			return at.Format("2006-01-02 15:04")
		}
		return at.Format("15:04")
	}
	fmt.Fprintf(b, "\n### %s episode %d | %s-%s | %s | %s", title, e.N, clock(first.At, e.Session.Start), clock(last.Ended, first.At), text.Plural(len(e.Turns), "prompt"), money(spend(e.Turns)))
	if p := peak(e.Turns); p > 0 {
		fmt.Fprintf(b, " | peak context %dk", p/1000)
	}
	b.WriteString("\n")
}

// renderTurns writes turns as st says, and how many it rendered one by one
// and how many only in summary lines.
func (r *renderer) renderTurns(b *strings.Builder, turns []*Turn, st style) (individual, summarized int) {
	for i := 0; i < len(turns); {
		if st.notable == nil || st.notable[turns[i]] {
			r.renderTurn(b, turns[i], promptLabel(turns[i]), st.prompt, st.reply)
			individual, i = individual+1, i+1
			continue
		}
		j := i + 1
		for j < len(turns) && !st.notable[turns[j]] {
			j++
		}
		if j-i == 1 {
			r.renderTurn(b, turns[i], promptLabel(turns[i]), st.prompt, st.reply)
			individual++
		} else {
			renderSummary(b, turns[i:j])
			summarized += j - i
		}
		i = j
	}
	return individual, summarized
}

// renderSummary writes a run of ordinary prompts as one line: their range,
// how many there were, how long the person waited for them in all, what
// they cost, and the tools and commands their answers ran.
func renderSummary(b *strings.Builder, turns []*Turn) {
	wait := time.Duration(0)
	tools, argv := map[string]int{}, [][]string{}
	for _, t := range turns {
		wait += t.Parsed.Wait()
		for name, n := range t.Tools {
			tools[name] += n
		}
		argv = append(argv, t.Argv...)
	}
	_, first, _ := strings.Cut(turns[0].Label, ":")
	_, last, _ := strings.Cut(turns[len(turns)-1].Label, ":")
	fmt.Fprintf(b, "- %s-%s: %s, waited %s, %s", first, last, text.Plural(len(turns), "prompt"), duration(wait), money(spend(turns)))
	if len(tools) > 0 {
		fmt.Fprintf(b, ", tools %s", counted(tools, 8))
	}
	if heads := commandHeads(argv); len(heads) > 0 {
		fmt.Fprintf(b, "; cmds %s", counted(heads, 8))
	}
	b.WriteString("\n")
}

// duration is a wait to the minute, or to the second under a minute.
func duration(d time.Duration) string {
	if d < time.Minute {
		return d.Round(time.Second).String()
	}
	return strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
}

// promptLabel is a turn's label within its session: p5 of S3:p5.
func promptLabel(t *Turn) string {
	_, n, _ := strings.Cut(t.Label, ":")
	return n
}

// renderTurn writes a turn's line under label, then its prompt and reply.
func (r *renderer) renderTurn(b *strings.Builder, t *Turn, label string, promptRunes, replyRunes int) {
	unseen := 0
	for _, u := range t.Unseen {
		if u < time.Minute {
			continue
		}
		if unseen++; r.maxFlags == 0 || unseen <= r.maxFlags {
			fmt.Fprintf(b, "  (background task finished %s before this prompt)\n", u.Round(time.Minute))
		}
	}
	if r.maxFlags > 0 && unseen > r.maxFlags {
		fmt.Fprintf(b, "  (%d more background tasks finished before this prompt)\n", unseen-r.maxFlags)
	}
	fmt.Fprintf(b, "- %s %s wait %s %s", label, t.Parsed.At.Format("15:04"), t.Parsed.Wait().Round(time.Second), money(t.Parsed.SpendHighUSD, t.Parsed.Priced))
	if t.Context > 0 {
		fmt.Fprintf(b, " ctx %dk", t.Context/1000)
	}
	flags := []string{}
	if t.Switched {
		flags = append(flags, "model-switch")
	}
	if t.Compacted {
		flags = append(flags, "compaction")
	}
	for i, inv := range t.Invocations {
		if i == 0 && t.Parsed.Prompt.Invocation != "" {
			flags = append(flags, "invokes "+inv)
		} else {
			flags = append(flags, "ran "+inv)
		}
	}
	if t.Changes {
		flags = append(flags, "changes-files")
	}
	for _, rb := range t.CacheRebuilds {
		flags = append(flags, rebuildFlag(rb))
	}
	if n := len(t.ErrorCalls); n > 0 {
		flags = append(flags, fmt.Sprintf("tool-error %d", n))
	}
	if n := len(t.DeclinedCalls); n > 0 {
		flags = append(flags, fmt.Sprintf("declined %d", n))
	}
	if r.maxFlags > 0 && len(flags) > r.maxFlags {
		flags = append(flags[:r.maxFlags], fmt.Sprintf("%d more", len(flags)-r.maxFlags))
	}
	if len(flags) > 0 {
		fmt.Fprintf(b, " [%s]", strings.Join(flags, "] ["))
	}
	fmt.Fprintf(b, " tools[%s] cmds[%s]\n", counted(t.Tools, 8), counted(commandHeads(t.Argv), 8))
	fmt.Fprintf(b, "  > %s\n", r.clean(t, false, promptRunes))
	if replyRunes > 0 && t.Reply != "" {
		fmt.Fprintf(b, "  < %s\n", r.clean(t, true, replyRunes))
	}
}

// Clean is text on one line, redacted and then capped for the proposal
// call, reading a little past the cap so nothing that crosses it leaks.
func Clean(s string, n int) string {
	return sessions.ClipPersonal(oneLine(s), n)
}

// Project names a working directory by its last element, as the proposal
// call sees it.
func Project(cwd string) string {
	if cwd == "" {
		return "-"
	}
	if fsutil.Tilde(cwd) == "~" {
		return "~"
	}
	return Clean(filepath.Base(cwd), 60)
}

// commandHeads are the commands a turn ran, by their program's name, with
// the second word when it is a subcommand such as gh's pr.
func commandHeads(argv [][]string) map[string]int {
	out := map[string]int{}
	for _, a := range argv {
		head := filepath.Base(a[0])
		if len(a) > 1 && subcommand.MatchString(a[1]) {
			head += " " + a[1]
		}
		out[Clean(head, 40)]++
	}
	return out
}

// subcommand is a word that can name a subcommand: lower case, no value.
var subcommand = regexp.MustCompile(`^[a-z][a-z0-9-]{0,19}$`)

// money is a priced amount, marked when some of what it covers had no
// price.
func money(v decimal.Decimal, priced bool) string {
	switch {
	case priced:
		return text.Dollars(v)
	case v.IsZero():
		return "unpriced"
	}
	return text.Dollars(v) + " + unpriced"
}

// renderBehaviour writes how the window's sessions went, counted from their
// structure: tool calls by name, shell commands and their shapes, prompts
// and sessions, and sessions that only ran a built-in command.
func (d *Digest) renderBehaviour(b *strings.Builder) {
	tools, heads, short := map[string]int{}, map[string]int{}, map[string]int{}
	prompts, shortPrompts, cdChains, scripts, declined, failed, compacted, clears := 0, 0, 0, 0, 0, 0, 0, 0
	type length struct {
		label   string
		prompts int
	}
	longest := make([]length, 0, len(d.Sessions))
	for _, s := range d.Sessions {
		longest = append(longest, length{s.Label, len(s.Turns)})
		clears += boolCount(slices.Contains(s.Commands, "clear"))
		for _, t := range s.Turns {
			prompts++
			for name, n := range t.Tools {
				tools[name] += n
			}
			for head, n := range commandHeads(t.Argv) {
				heads[head] += n
			}
			cdChains, scripts = cdChains+t.CdChains, scripts+t.InlineScripts
			declined, failed = declined+len(t.DeclinedCalls), failed+len(t.ErrorCalls)
			compacted += boolCount(t.Compacted)
			if t.Short(ShortPromptWords) {
				shortPrompts++
				short[Clean(strings.ToLower(t.Parsed.Prompt.Text), 30)]++
			}
		}
	}
	if prompts == 0 && len(d.CommandOnly) == 0 {
		return
	}
	b.WriteString("\n# How the sessions went, counted from their structure\n")
	fmt.Fprintf(b, "- %d attended sessions, %d prompts; %d prompts compacted the context; %d sessions used /clear\n", len(d.Sessions), prompts, compacted, clears)
	slices.SortStableFunc(longest, func(a, b length) int { return cmp.Compare(b.prompts, a.prompts) })
	if len(longest) > 0 {
		parts := []string{}
		for _, l := range longest[:min(5, len(longest))] {
			parts = append(parts, fmt.Sprintf("%s %d", l.label, l.prompts))
		}
		fmt.Fprintf(b, "- Longest sessions by prompts: %s\n", strings.Join(parts, ", "))
	}
	if len(tools) > 0 {
		fmt.Fprintf(b, "- Tool calls by name: %s\n", counted(tools, 15))
	}
	if len(heads) > 0 {
		fmt.Fprintf(b, "- Shell commands by name: %s\n", counted(heads, 20))
	}
	fmt.Fprintf(b, "- Shell calls that changed directory and then ran more in the same call: %d; that ran an inline script (python -, node -e, bash -c): %d\n", cdChains, scripts)
	fmt.Fprintf(b, "- Tool calls that failed: %d; that the person declined: %d\n", failed, declined)
	if shortPrompts > 0 {
		fmt.Fprintf(b, "- Prompts of %d words or fewer: %d; most often: %s\n", ShortPromptWords, shortPrompts, counted(short, 8))
	}
	for _, g := range d.CommandOnly {
		fmt.Fprintf(b, "- %s: %d sessions in project %s ran only /%s, the last %s\n", g.Label, g.Sessions, g.Project, g.Command, g.Last.Format(time.DateOnly))
	}
}

// counted lists names with their counts, most first, at most n.
func counted(m map[string]int, n int) string {
	names := slices.SortedFunc(maps.Keys(m), func(a, b string) int { return cmp.Or(cmp.Compare(m[b], m[a]), cmp.Compare(a, b)) })
	parts := make([]string, 0, min(n, len(names)))
	for _, k := range names[:min(n, len(names))] {
		parts = append(parts, fmt.Sprintf("%s ×%d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

// sizeBucket is a range of request sizes, in input tokens.
type sizeBucket struct {
	label string
	below int64
}

// sizeBuckets are the request sizes the totals group calls by.
var sizeBuckets = []sizeBucket{{"under 100k", 100_000}, {"100k-200k", 200_000}, {"200k-400k", 400_000}, {"400k and over", 1 << 62}}

// Caps on how many rows each part of the totals lists.
const (
	topSessions = 5
	topSkills   = 12
	topRows     = 8
)

// tally is priced spend and a count.
type tally struct {
	usd   decimal.Decimal
	count int
}

type tallies map[string]*tally

func (m tallies) add(key string, usd decimal.Decimal) {
	if m[key] == nil {
		m[key] = &tally{}
	}
	m[key].usd = m[key].usd.Add(usd)
	m[key].count++
}

// byUSD lists the keys most spend first.
func (m tallies) byUSD() []string {
	return slices.SortedFunc(maps.Keys(m), func(a, b string) int { return cmp.Or(m[b].usd.Cmp(m[a].usd), cmp.Compare(a, b)) })
}

func (m tallies) total() decimal.Decimal {
	out := decimal.Zero
	for _, t := range m {
		out = out.Add(t.usd)
	}
	return out
}

// skillTally is what one skill's runs cost, by model.
type skillTally struct {
	runs, changes int
	models        tallies
}

// renderTotals writes the window's totals: spend by model, project, request
// size and skill, the costliest sessions and the cache rebuilds.
func (d *Digest) renderTotals(b *strings.Builder) {
	models, projects, sizes, rebuilds := tallies{}, tallies{}, tallies{}, tallies{}
	skills := map[string]*skillTally{}
	unpriced := 0
	call := func(u *collected.Usage) (decimal.Decimal, bool) {
		usd, ok := d.Priced(u)
		if !ok {
			unpriced++
			return usd, false
		}
		models.add(Clean(u.Model, 80), usd)
		if n := u.Tokens.InputTokens; n != nil {
			i := slices.IndexFunc(sizeBuckets, func(s sizeBucket) bool { return *n < s.below })
			sizes.add(sizeBuckets[i].label, usd)
		}
		return usd, true
	}
	for _, s := range d.Sessions {
		for _, t := range s.Turns {
			for _, rb := range t.CacheRebuilds {
				if rb.ExtraUSD != nil {
					rebuilds.add(rb.Cause, *rb.ExtraUSD)
				}
			}
			runs := slices.Compact(slices.Sorted(slices.Values(t.Skills())))
			for _, name := range runs {
				if skills[name] == nil {
					skills[name] = &skillTally{models: tallies{}}
				}
				skills[name].runs++
				skills[name].changes += boolCount(t.Changes)
			}
			for _, u := range t.Parsed.Calls() {
				usd, ok := call(u)
				if !ok {
					continue
				}
				projects.add(s.Project, usd)
				for _, name := range runs {
					skills[name].models.add(Clean(u.Model, 80), usd)
				}
			}
		}
	}
	for _, j := range d.JobList {
		for _, r := range j.Runs {
			for _, u := range r.Usage {
				if usd, ok := call(u); ok {
					projects.add(j.Project+" (jobs)", usd)
				}
			}
		}
	}
	b.WriteString("\n# Totals for the sessions and jobs below\n")
	line := func(title string, m tallies, order []string, unit string) {
		if len(order) == 0 {
			return
		}
		parts := []string{}
		for _, k := range order {
			parts = append(parts, fmt.Sprintf("%s %s (%d %s)", k, text.Dollars(m[k].usd), m[k].count, unit))
		}
		fmt.Fprintf(b, "- %s: %s\n", title, strings.Join(parts, ", "))
	}
	top := func(order []string, n int) []string { return order[:min(n, len(order))] }
	line("Spend by model", models, top(models.byUSD(), topRows), "calls")
	line("Spend by project", projects, top(projects.byUSD(), topRows), "calls")
	order := []string{}
	for _, s := range sizeBuckets {
		if sizes[s.label] != nil {
			order = append(order, s.label)
		}
	}
	line("Spend by request size in input tokens", sizes, order, "calls")
	line("Cache rebuilds by cause, extra cost over reading the cache", rebuilds, rebuilds.byUSD(), "rebuilds")
	if unpriced > 0 {
		fmt.Fprintf(b, "- Unpriced calls: %d\n", unpriced)
	}
	names := slices.SortedFunc(maps.Keys(skills), func(a, b string) int {
		return cmp.Or(skills[b].models.total().Cmp(skills[a].models.total()), cmp.Compare(a, b))
	})
	if len(names) > 0 {
		b.WriteString("- Skills by spend of the prompts that ran them (their own calls and subagents'):\n")
		for _, name := range top(names, topSkills) {
			sk := skills[name]
			parts := []string{}
			for _, m := range sk.models.byUSD() {
				parts = append(parts, text.Dollars(sk.models[m].usd)+" "+m)
			}
			fmt.Fprintf(b, "  - %s: %d runs, %d changed files, %s\n", name, sk.runs, sk.changes, cmp.Or(strings.Join(parts, ", "), "-"))
		}
	}
	costliest := slices.Clone(d.Sessions)
	slices.SortStableFunc(costliest, func(a, b *Session) int { return bySpend(b, a) })
	if len(costliest) > 0 {
		parts := make([]string, 0, topSessions)
		for _, s := range costliest[:min(topSessions, len(costliest))] {
			usd, priced := spend(s.Turns)
			parts = append(parts, fmt.Sprintf("%s %s peak %dk", s.Label, money(usd, priced), peak(s.Turns)/1000))
		}
		fmt.Fprintf(b, "- Costliest sessions: %s\n", strings.Join(parts, ", "))
	}
}

// rebuildFlag describes a cache rebuild on a prompt's line.
func rebuildFlag(rb collected.CacheRebuild) string {
	cost := ""
	if rb.ExtraUSD != nil {
		cost = " +" + text.Dollars(*rb.ExtraUSD)
	}
	switch rb.Cause {
	case collected.RebuildIdle:
		return fmt.Sprintf("cache-rebuild after %dm idle%s", rb.IdleMinutes, cost)
	case collected.RebuildModelSwitch:
		return "cache-rebuild model-switch" + cost
	}
	return "cache-rebuild" + cost
}
