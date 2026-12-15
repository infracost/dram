package history

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/tasks"
	"github.com/shopspring/decimal"
)

// Window is how much history recommendations are proposed from.
const Window = 14 * 24 * time.Hour

// Account is one agent account: a source and its history directory. key
// identifies it without naming the directory; label is how it is shown.
type Account struct {
	Key, Label string
}

// AccountOf is the account a session belongs to. Its label is the history
// directory's name without its dot (claude, claude-work, codex), else the source.
func AccountOf(meta collected.SessionMeta) Account {
	label, root := meta.Source, filepath.Clean(meta.Root)
	if base := strings.TrimPrefix(filepath.Base(root), "."); meta.Root != "" && base != "" && base != string(filepath.Separator) {
		label = base
		if !strings.HasPrefix(base, meta.Source) {
			label = meta.Source + "-" + base
		}
	}
	key := label
	if meta.Root != "" {
		key += "-" + collected.Hash([]byte(root))[:8]
	}
	return Account{Key: key, Label: label}
}

// Digest is one account's history over the window: attended sessions turn by
// turn, jobs grouped by opening request, command-only sessions, labeled S3, J2, C1.
type Digest struct {
	Account  Account
	Since    time.Time
	Until    time.Time
	Sessions []*Session
	JobList  []*Job

	// CommandOnly are the sessions that only ran one built-in command,
	// grouped by command and project and labeled C1, C2.
	CommandOnly []*CommandGroup

	turns map[string]*Turn
	jobs  map[string]*Job
	cmds  map[string]*CommandGroup
	// Fit is the speed fitted from the window's calls; it has no calls when
	// they give none.
	Fit  Speed
	runs map[string]*JobRun
	rows map[string]*collected.CostRow
	// Rates are the published rates each model was priced at.
	Rates map[string]*collected.Rate
}

// Session is one attended session.
type Session struct {
	Label     string
	SessionID string
	Project   string
	// Dir is the working directory, which the setup's projects are keyed by.
	Dir   string
	Start time.Time
	Turns []*Turn
	// Commands are the slash commands the session ran, built-in ones such as
	// /clear included.
	Commands []string
	// Episodes are the stretches of turns the digest renders together.
	Episodes []*Episode
	// complete is set when every turn of the session is in the window and
	// in this one file. inherited is set when the session carried on another's
	// context: a Codex fork, a session opening on a summary of an earlier one,
	// or one that copied another session's records. cutShort is set when it
	// has records after the window.
	complete, inherited, cutShort bool
	// ended is the session's last record in the window, which can come after
	// its last turn ends: work after a task notification is in no turn.
	ended time.Time
}

// Turn is one prompt and the agent's answer, as structure: the
// person's words are the prompt and the reply excerpt, nothing else.
type Turn struct {
	Label   string
	Session *Session
	Parsed  *ParsedTurn
	// Context is the largest request the turn's own calls sent, in input
	// tokens.
	Context int64
	Models  []string
	// Switched is set when the turn's first call used another model than
	// the session's previous call.
	Switched  bool
	Compacted bool
	Changes   bool
	// Invocations are the skills and commands the turn ran, and an
	// Artifact publish as "artifact".
	Invocations []string
	Tools       map[string]int
	Argv        [][]string
	// ErrorCalls are the calls that failed, and DeclinedCalls those the
	// person declined at a permission prompt.
	ErrorCalls    []string
	DeclinedCalls []string
	// Unseen is how long each background task that finished before this
	// prompt sat first.
	Unseen []time.Duration
	Reply  string
	// CacheRebuilds are the turn's calls that sent the context again instead of
	// reading it from the cache.
	CacheRebuilds []collected.CacheRebuild
	// CdChains are shell calls that cd'd then ran something else in the same
	// call; InlineScripts those that ran a script written into the call.
	CdChains, InlineScripts int
}

// invocationArtifact is an Artifact publish among a turn's invocations.
const invocationArtifact = "artifact"

// Job is an unattended job: runs with the same opening request.
type Job struct {
	Label   string
	Key     string
	Request string
	Project string
	// Dir is the working directory, which the setup's projects are keyed by.
	Dir  string
	Runs []*JobRun
	// Spend is the priced Spend by model, and unpriced how many calls have
	// no price.
	Spend    map[string]decimal.Decimal
	Unpriced int
}

// JobRun is one run of a job, with its subagents' calls.
type JobRun struct {
	SessionID string
	At        time.Time
	Usage     []*collected.Usage
	// Spend is the run's priced Spend; priced is false when a call has no
	// price.
	Spend  decimal.Decimal
	Priced bool
}

// Turn returns the turn a label (S3:p5) or prompt evidence ID names.
func (d *Digest) Turn(ref string) (*Turn, bool) {
	t, ok := d.turns[ref]
	return t, ok
}

// Job returns the job a label (J2) or key names.
func (d *Digest) Job(ref string) (*Job, bool) {
	j, ok := d.jobs[ref]
	return j, ok
}

// Run returns the job run a session ID names.
func (d *Digest) Run(sessionID string) (*JobRun, bool) {
	r, ok := d.runs[sessionID]
	return r, ok
}

// NewDigest builds account's digest of an indexed report from since on.
func NewDigest(x *Index, account Account, since time.Time) *Digest {
	d := &Digest{Account: account, Since: since, turns: map[string]*Turn{}, jobs: map[string]*Job{}, runs: map[string]*JobRun{}, cmds: map[string]*CommandGroup{}, rows: x.rows, Rates: x.rates}
	r := x.report
	if r == nil || r.Activity == nil {
		return d
	}
	d.Until = r.Activity.Window.End
	jobs := map[string]*Job{}
	seen := map[string]bool{}
	// files counts each session ID's entries: a resumed session can span
	// files, and only the first one's turns are indexed.
	files := map[string]int{}
	for _, s := range r.Activity.Sessions {
		files[s.Meta.SessionID]++
	}
	for _, s := range x.events {
		meta := s.Session.Meta
		if meta.Subagent || seen[meta.SessionID] || AccountOf(meta) != account {
			continue
		}
		seen[meta.SessionID] = true
		if tasks.Headless(meta) {
			d.addJobRun(jobs, meta, s.Events, x.owned[meta.SessionID])
			continue
		}
		// A session that started before the window keeps the turns in it.
		ts := slices.DeleteFunc(slices.Clone(x.turns[meta.SessionID]), func(t *ParsedTurn) bool { return t.At.Before(since) })
		if len(ts) > 0 {
			ds := d.newSession(meta, s.Events, ts)
			ds.complete = !s.Session.StartsBeforeWindow && files[meta.SessionID] == 1 && len(ts) == len(x.turns[meta.SessionID])
			ds.inherited = meta.Source == "codex" && tasks.CodexParent(meta) != "" || s.Session.SharesRecords || opensOnSummary(s.Events)
			ds.cutShort = s.Session.EndsAfterWindow
			ds.ended = ds.LastTurn()
			for _, e := range s.Events {
				if e.Timestamp.After(ds.ended) {
					ds.ended = e.Timestamp
				}
			}
			d.Sessions = append(d.Sessions, ds)
		}
	}
	slices.SortStableFunc(d.Sessions, func(a, b *Session) int { return a.Start.Compare(b.Start) })
	d.attachRebuilds(r)
	for i, s := range d.Sessions {
		s.Label = fmt.Sprintf("S%d", i+1)
		for n, t := range s.Turns {
			t.Label = fmt.Sprintf("%s:p%d", s.Label, n+1)
			d.turns[t.Label], d.turns[t.Parsed.Prompt.ID] = t, t
		}
	}
	d.addCommandOnly(r.Activity.CommandOnly)
	d.JobList = slices.Collect(maps.Values(jobs))
	slices.SortFunc(d.JobList, func(a, b *Job) int {
		return cmp.Or(cmp.Compare(len(b.Runs), len(a.Runs)), cmp.Compare(a.Key, b.Key))
	})
	for i, j := range d.JobList {
		j.Label = fmt.Sprintf("J%d", i+1)
		d.jobs[j.Label], d.jobs[j.Key] = j, j
		slices.SortFunc(j.Runs, func(a, b *JobRun) int { return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.SessionID, b.SessionID)) })
	}
	d.Fit = fitSpeed(d.Sessions)
	return d
}

// addJobRun files an unattended session under the job its opening request
// names.
func (d *Digest) addJobRun(jobs map[string]*Job, meta collected.SessionMeta, events []*collected.Evidence, usage []*collected.Usage) {
	i := slices.IndexFunc(events, func(e *collected.Evidence) bool { return e.Prompt })
	if i < 0 || events[i].Timestamp.Before(d.Since) {
		return
	}
	request := oneLine(events[i].Text)
	key := "job:" + collected.Hash([]byte(d.Account.Key + "\x00" + meta.Cwd + "\x00" + request))[:16]
	j := jobs[key]
	if j == nil {
		j = &Job{Key: key, Request: Clean(request, 200), Project: Project(meta.Cwd), Dir: meta.Cwd, Spend: map[string]decimal.Decimal{}}
		jobs[key] = j
	}
	run := &JobRun{SessionID: meta.SessionID, At: events[i].Timestamp, Usage: usage, Priced: true}
	for _, u := range usage {
		if usd, ok := d.Priced(u); ok {
			run.Spend = run.Spend.Add(usd)
			m := Clean(u.Model, 80)
			j.Spend[m] = j.Spend[m].Add(usd)
		} else {
			run.Priced = false
			j.Unpriced++
		}
	}
	j.Runs = append(j.Runs, run)
	d.runs[run.SessionID] = run
}

func (d *Digest) newSession(meta collected.SessionMeta, events []*collected.Evidence, turns []*ParsedTurn) *Session {
	ds := &Session{SessionID: meta.SessionID, Project: Project(meta.Cwd), Dir: meta.Cwd, Start: turns[0].At, Commands: meta.Commands}
	prevModel := ""
	for _, t := range turns {
		dt := &Turn{Session: ds, Parsed: t, Tools: map[string]int{}, Changes: tasks.ChangesFiles(t.Events)}
		models := map[string]bool{}
		for n, u := range t.Usage {
			if n == 0 && prevModel != "" && u.Model != prevModel {
				dt.Switched = true
			}
			prevModel = u.Model
			models[Clean(u.Model, 80)] = true
			if n := u.Tokens.InputTokens; n != nil {
				dt.Context = max(dt.Context, *n)
			}
		}
		dt.Models = slices.Sorted(maps.Keys(models))
		if t.Prompt.Invocation != "" {
			dt.Invocations = append(dt.Invocations, Clean(t.Prompt.Invocation, 80))
		}
		for _, e := range t.Events {
			switch e.Role {
			case "tool_call":
				name, args, _ := strings.Cut(strings.TrimSpace(e.Text), " ")
				dt.Tools[Clean(name, 60)]++
				argv := tasks.ShellArgv(e.Text)
				dt.Argv = append(dt.Argv, argv...)
				dt.CdChains += boolCount(cdChain(argv))
				dt.InlineScripts += boolCount(inlineScript(argv))
				if e.Invocation != "" {
					dt.Invocations = append(dt.Invocations, Clean(e.Invocation, 80))
				}
				if name == "Artifact" && publishes(args) {
					dt.Invocations = append(dt.Invocations, invocationArtifact)
				}
			case "tool_result":
				switch call := sessions.ResultCall(e.Text); {
				case e.Rejected:
					dt.DeclinedCalls = append(dt.DeclinedCalls, call)
				case e.ToolError:
					dt.ErrorCalls = append(dt.ErrorCalls, call)
				}
			case "context_event":
				dt.Compacted = dt.Compacted || e.ContextSignal != nil && e.ContextSignal.Kind == collected.Compaction
			case "assistant":
				if text := strings.TrimSpace(e.Text); text != "" {
					dt.Reply = text
				}
			}
		}
		ds.Turns = append(ds.Turns, dt)
	}
	// Background work that finished before a prompt, and how long it sat.
	for _, e := range events {
		if e.Task == nil || e.Task.Status != "completed" && e.Task.Status != "failed" {
			continue
		}
		if i := slices.IndexFunc(ds.Turns, func(dt *Turn) bool { return dt.Parsed.At.After(e.Timestamp) }); i >= 0 {
			ds.Turns[i].Unseen = append(ds.Turns[i].Unseen, ds.Turns[i].Parsed.At.Sub(e.Timestamp))
		}
	}
	ds.splitEpisodes()
	return ds
}

// opensOnSummary reports whether a summary of an earlier conversation comes
// before the session's first prompt.
func opensOnSummary(events []*collected.Evidence) bool {
	for _, e := range events {
		switch {
		case e.Role == "context_summary":
			return true
		case e.Prompt:
			return false
		}
	}
	return false
}

// publishes reports whether an Artifact call's input publishes a page, as
// opposed to reading, listing or deleting one, or uploading an asset.
func publishes(args string) bool {
	var in struct {
		Action string `json:"action"`
		Asset  bool   `json:"asset"`
	}
	return json.Unmarshal([]byte(args), &in) == nil && (in.Action == "" || in.Action == "publish") && !in.Asset
}

// attachRebuilds gives each turn the cache rebuilds among its own calls; a
// subagent's rebuild is its own context, not the turn's.
func (d *Digest) attachRebuilds(r *collected.Report) {
	if r.Activity.CacheRebuilds == nil {
		return
	}
	byUsage := map[string]*Turn{}
	for _, s := range d.Sessions {
		for _, t := range s.Turns {
			for _, u := range t.Parsed.Usage {
				byUsage[u.ID] = t
			}
		}
	}
	for _, rb := range r.Activity.CacheRebuilds.Rebuilds {
		if t := byUsage[rb.UsageID]; t != nil {
			t.CacheRebuilds = append(t.CacheRebuilds, rb)
		}
	}
}

func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Occurrence is one time a signal matched: a prompt or a job run.
type Occurrence struct {
	At        time.Time
	SessionID string
	// Ref names it as a later digest does: a prompt's ID, a job run's
	// session ID, or a command group's key, day and number.
	Ref string
}

// CommandGroup is the sessions in one project that only ran one built-in
// command, such as a script running /usage over and over.
type CommandGroup struct {
	Label string
	// Command is the Command's name without its slash.
	Command string
	Cwd     string
	Project string
	// Sessions is how many there were in the window, and days how many on
	// each UTC day of it.
	Sessions int
	Days     map[time.Time]int
	Last     time.Time
}

// Occurrences are the group's sessions on days that end after since, one
// each, named by the group's key, day and number.
func (g *CommandGroup) Occurrences(since time.Time) []Occurrence {
	out := []Occurrence{}
	for _, day := range slices.SortedFunc(maps.Keys(g.Days), time.Time.Compare) {
		if !DayEndsAfter(day, since) {
			continue
		}
		for i := range g.Days[day] {
			ref := fmt.Sprintf("%s#%s#%d", g.Key(), day.Format(time.DateOnly), i)
			out = append(out, Occurrence{At: day, SessionID: ref, Ref: ref})
		}
	}
	return out
}

// DayEndsAfter reports whether a command group's day, stamped at its midnight,
// ends after since.
func DayEndsAfter(day, since time.Time) bool { return day.Add(24 * time.Hour).After(since) }

// Command returns the group a label (C1) or key names.
func (d *Digest) Command(ref string) (*CommandGroup, bool) {
	g, ok := d.cmds[ref]
	return g, ok
}

// Ref is what a label or key names, as a later digest names it again: a
// prompt's evidence ID, a job's key or a command group's key.
func (d *Digest) Ref(label string) (string, bool) {
	if t, ok := d.turns[label]; ok {
		return t.Parsed.Prompt.ID, true
	}
	if j, ok := d.jobs[label]; ok {
		return j.Key, true
	}
	if g, ok := d.cmds[label]; ok {
		return g.Key(), true
	}
	return "", false
}

// Key names a group as a later digest names it again: by command and
// project, not by its label.
func (g *CommandGroup) Key() string { return "cmd:" + g.Command + "@" + g.Cwd }

// addCommandOnly keeps the account's command-only groups in the window.
func (d *Digest) addCommandOnly(groups []collected.CommandOnly) {
	for _, g := range groups {
		if AccountOf(collected.SessionMeta{Source: g.Source, Root: g.Root}) != d.Account {
			continue
		}
		cg := &CommandGroup{Command: strings.TrimPrefix(g.Command, "/"), Cwd: g.Cwd, Project: Project(g.Cwd), Days: map[time.Time]int{}, Last: g.Last}
		for s, n := range g.Days {
			if day, err := time.Parse(time.DateOnly, s); err == nil && DayEndsAfter(day, d.Since) {
				cg.Days[day] += n
				cg.Sessions += n
			}
		}
		if cg.Sessions > 0 {
			d.CommandOnly = append(d.CommandOnly, cg)
		}
	}
	slices.SortStableFunc(d.CommandOnly, func(a, b *CommandGroup) int { return cmp.Compare(b.Sessions, a.Sessions) })
	for i, g := range d.CommandOnly {
		g.Label = fmt.Sprintf("C%d", i+1)
		d.cmds[g.Label], d.cmds[g.Key()] = g, g
	}
}

// cdChain reports whether a shell call changed directory and then ran
// something else in the same call.
func cdChain(argv [][]string) bool {
	return len(argv) > 1 && len(argv[0]) > 0 && argv[0][0] == "cd"
}

// scriptRunners run a script given on their command line or standard input.
var scriptRunners = map[string][]string{"python": {"-", "-c"}, "python3": {"-", "-c"}, "node": {"-", "-e"}, "ruby": {"-", "-e"}, "perl": {"-", "-e"}, "bash": {"-c", "-s"}, "sh": {"-c", "-s"}}

// inlineScript reports whether a shell call ran a script written into the
// call rather than one saved in a file.
func inlineScript(argv [][]string) bool {
	return slices.ContainsFunc(argv, func(a []string) bool {
		if len(a) == 0 {
			return false
		}
		flags, ok := scriptRunners[filepath.Base(a[0])]
		return ok && (len(a) == 1 || slices.Contains(flags, a[1]))
	})
}

// Short reports whether the prompt ran no command and has at most n words.
func (t *Turn) Short(n int) bool {
	return t.Parsed.Prompt.Invocation == "" && len(strings.Fields(t.Parsed.Prompt.Text)) <= n
}

// ShortPromptWords is the most words a prompt can have to count as short.
const ShortPromptWords = 2

// Priced is a call's high estimate, if it has one.
func (d *Digest) Priced(u *collected.Usage) (decimal.Decimal, bool) { return price(d.rows, u) }

// oneLine is s with every run of whitespace collapsed to one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// PriorPrompts is how many prompts after a skill a follow-up counts.
const PriorPrompts = 3

// Ran reports whether the turn's answer called a tool of this name or ran
// a shell command starting with these words.
func (t *Turn) Ran(value string) bool {
	return t.Tools[value] > 0 || slices.ContainsFunc(t.Argv, func(a []string) bool { return HasPrefix(a, strings.Fields(value)) })
}

// HasPrefix reports whether argv starts with words.
func HasPrefix(argv, words []string) bool {
	return len(words) > 0 && len(argv) >= len(words) && slices.Equal(argv[:len(words)], words)
}

// Skills are the skills and commands the turn ran, without an Artifact publish.
func (t *Turn) Skills() []string {
	return slices.DeleteFunc(slices.Clone(t.Invocations), func(inv string) bool { return inv == invocationArtifact })
}

// Rebuilds are the turn's avoidable cache rebuilds of a cause, or of
// either avoidable cause when cause is empty.
func (t *Turn) Rebuilds(cause string) []collected.CacheRebuild {
	out := []collected.CacheRebuild{}
	for _, rb := range t.CacheRebuilds {
		if rb.Cause == cause || cause == "" && rb.Cause != collected.RebuildOther {
			out = append(out, rb)
		}
	}
	return out
}
