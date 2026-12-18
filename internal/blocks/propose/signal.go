package propose

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/tasks"
	"github.com/infracost/dram/internal/text"
)

// Signal is a structural test for a recommendation's problem, counted from
// a history without reading what anyone wrote.
type Signal = store.Signal

// Signal types; signalTypes says what each counts.
const (
	SignalNone                 = "none"
	signalSkill                = "skill"
	SignalTool                 = "tool"
	signalShell                = "shell"
	signalToolError            = "tool-error"
	signalDeclined             = "declined"
	signalBackgroundUnseen     = "background-unseen"
	signalFollowUpChangesFiles = "followup-changes-files"
	signalModel                = "model"
	signalModelSwitch          = "model-switch"
	signalContext              = "context"
	signalCompaction           = "compaction"
	signalCacheRebuild         = "cache-rebuild"
	signalJob                  = "job"
	signalProject              = "project"
	signalShortPrompt          = "short-prompt"
	signalCommandOnly          = "command-only"
	signalRedo                 = "redo"
)

// SignalTypes are the signal types a proposal may name, and none.
func SignalTypes() []string {
	out := make([]string, 0, 1+len(signalTypes))
	out = append(out, SignalNone)
	for _, t := range signalTypes {
		out = append(out, t.name)
	}
	return out
}

// valueKind is what a signal type takes as its value.
type valueKind int

const (
	valueNone valueKind = iota
	valueRequired
	valueOptional
	valueCount
	valueRebuildCause
)

// signalType describes a signal type: its help for the proposal prompt, the
// value it takes, the threshold it is tuned by, and how its value is written
// the one way it is compared.
type signalType struct {
	name, help string
	value      valueKind
	// tuned is the threshold that fills the help's %d. For a count type it
	// is also the value a signal given none takes. param is the may_cite
	// parameter that sets it, if a pack may.
	tuned func(*Thresholds) *int
	param string
	trim  func(string) string
}

// Thresholds are what the checks count by. A pattern tunes them through the
// parameters on its may_cite entries. ShortWords is not tunable: HISTORY
// marks short prompts by the CLI's count, and the signal must match what the
// model was shown.
type Thresholds struct {
	UnseenAfterMinutes int
	FollowUpWithin     int
	RedoWithin         int
	ContextTokens      int
	ShortWords         int
}

func defaultThresholds() Thresholds {
	return Thresholds{
		UnseenAfterMinutes: 10,
		FollowUpWithin:     history.PriorPrompts,
		RedoWithin:         history.PriorPrompts,
		ContextTokens:      150_000,
		ShortWords:         history.ShortPromptWords,
	}
}

func dropSlash(s string) string { return strings.TrimLeft(s, "/") }

// signalTypes describes each type, in the order the proposal prompt lists
// them.
var signalTypes = []signalType{
	{signalSkill, "prompts that run a skill or slash command; value: its name", valueRequired, nil, "", dropSlash},
	{SignalTool, "prompts whose answer calls a tool; value: the tool name", valueRequired, nil, "", nil},
	{signalShell, `prompts whose answer runs a shell command starting with these words; value: e.g. "gh pr view"`, valueRequired, nil, "", oneLine},
	{signalToolError, "prompts whose answer has a failed tool call; value: empty, a tool name or a shell command prefix", valueOptional, nil, "", oneLine},
	{signalDeclined, "prompts where the person declined a tool call at a permission prompt; value: empty or a tool name", valueOptional, nil, "", oneLine},
	{signalBackgroundUnseen, "prompts typed after background work had sat finished for %d+ minutes; no value", valueNone, func(t *Thresholds) *int { return &t.UnseenAfterMinutes }, "after_minutes", nil},
	{signalFollowUpChangesFiles, "prompts whose answer changes files, within %d prompts after the nearest earlier skill run, when that run changed none; value: the skill", valueRequired, func(t *Thresholds) *int { return &t.FollowUpWithin }, "within_prompts", dropSlash},
	{signalModel, "prompts or job runs using a model; value: the model ID", valueRequired, nil, "", nil},
	{signalModelSwitch, "prompts where the session switched model; no value", valueNone, nil, "", nil},
	{signalContext, "prompts whose answer sent at least this many input tokens; value: tokens, %d if empty", valueCount, func(t *Thresholds) *int { return &t.ContextTokens }, "default_tokens", nil},
	{signalCompaction, "prompts during which the context was compacted; no value", valueNone, nil, "", nil},
	{signalCacheRebuild, "prompts whose answer sent the context again instead of reading it from the cache; value: idle (after a break longer than the cache lasts), model_switch, or empty for either", valueRebuildCause, nil, "", nil},
	{signalJob, "runs of an unattended job; value: its label, e.g. J2", valueRequired, nil, "", nil},
	{signalProject, "prompts in a project; value: the project name", valueRequired, nil, "", nil},
	{signalShortPrompt, "prompts of at most this many words that run no command; value: the word count, %d if empty", valueCount, func(t *Thresholds) *int { return &t.ShortWords }, "", nil},
	{signalCommandOnly, "sessions that only ran a built-in command, as the C1, C2 lines list them; value: the command, e.g. /usage", valueRequired, nil, "", dropSlash},
	{signalRedo, `prompts whose answer runs a shell command starting with these words, or a tool, that one of the %d prompts before it in the session also ran: work done again; value: e.g. "gh pr edit"`, valueRequired, func(t *Thresholds) *int { return &t.RedoWithin }, "within_prompts", oneLine},
	{SignalNone, "no structural test exists; the item can only be closed by hand", valueNone, nil, "", nil},
}

// sentence is what the prompt says about t under th, so the model reads the
// same threshold the count uses.
func (t signalType) sentence(th Thresholds) string {
	if t.tuned == nil {
		return t.help
	}
	return fmt.Sprintf(t.help, *t.tuned(&th))
}

// normalized is s written the one way it is compared: its value and project
// trimmed, a value its type takes none of cleared, and a missing count
// filled in from th. It is an error when the signal can't be counted.
func normalized(s Signal, th Thresholds) (Signal, error) {
	i := slices.IndexFunc(signalTypes, func(t signalType) bool { return t.name == s.Type })
	if i < 0 {
		return s, fmt.Errorf("unknown signal type %q", s.Type)
	}
	t := signalTypes[i]
	s.Value, s.Project = strings.TrimSpace(s.Value), strings.TrimSpace(s.Project)
	if t.trim != nil {
		s.Value = t.trim(s.Value)
	}
	switch t.value {
	case valueNone:
		s.Value = ""
	case valueRequired:
		if s.Value == "" {
			return s, fmt.Errorf("signal %s needs a value", s.Type)
		}
	case valueCount:
		n, err := strconv.ParseInt(cmp.Or(s.Value, strconv.Itoa(*t.tuned(&th))), 10, 64)
		if err != nil || n <= 0 {
			return s, fmt.Errorf("%s signal value %q is not a count", s.Type, s.Value)
		}
		s.Value = strconv.FormatInt(n, 10)
	case valueRebuildCause:
		if s.Value != "" && s.Value != collected.RebuildIdle && s.Value != collected.RebuildModelSwitch {
			return s, fmt.Errorf("cache-rebuild signal value %q is not idle or model_switch", s.Value)
		}
	}
	return s, nil
}

// occurrences are where the signal matches in the digest under th, in time
// order. A none signal matches nowhere.
func occurrencesOf(d *history.Digest, s Signal, th Thresholds) []history.Occurrence {
	out := []history.Occurrence{}
	s, err := normalized(s, th)
	if err != nil || s.Type == SignalNone {
		return out
	}
	for _, g := range commandGroups(d, s) {
		out = append(out, g.Occurrences(d.Since)...)
	}
	for j, r := range jobRuns(d, s) {
		if s.Type == signalJob && (j.Key == s.Value || j.Label == s.Value) || s.Type == signalModel && slices.ContainsFunc(r.Usage, func(u *collected.Usage) bool { return u.Model == s.Value }) {
			out = append(out, history.Occurrence{At: r.At, SessionID: r.SessionID, Ref: r.SessionID})
		}
	}
	for _, sess := range d.Sessions {
		if s.Project != "" && sess.Project != s.Project {
			continue
		}
		for i, t := range sess.Turns {
			if matches(s, sess, i, t, th) {
				out = append(out, history.Occurrence{At: t.Parsed.At, SessionID: sess.SessionID, Ref: t.Parsed.Prompt.ID})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b history.Occurrence) int { return a.At.Compare(b.At) })
	return out
}

func matches(s Signal, sess *history.Session, i int, t *history.Turn, th Thresholds) bool {
	switch s.Type {
	case signalSkill:
		return slices.ContainsFunc(t.Skills(), func(inv string) bool { return sameSkill(inv, s.Value) })
	case SignalTool:
		return t.Tools[s.Value] > 0
	case signalShell:
		return slices.ContainsFunc(t.Argv, func(a []string) bool { return history.HasPrefix(a, strings.Fields(s.Value)) })
	case signalToolError:
		return slices.ContainsFunc(t.ErrorCalls, func(c string) bool { return callMatches(c, s.Value) })
	case signalDeclined:
		return slices.ContainsFunc(t.DeclinedCalls, func(c string) bool { return callMatches(c, s.Value) })
	case signalBackgroundUnseen:
		after := time.Duration(th.UnseenAfterMinutes) * time.Minute
		return slices.ContainsFunc(t.Unseen, func(u time.Duration) bool { return u >= after })
	case signalFollowUpChangesFiles:
		if !t.Changes {
			return false
		}
		for j := i - 1; j >= max(0, i-th.FollowUpWithin); j-- {
			if prev := sess.Turns[j]; len(prev.Skills()) > 0 {
				return !prev.Changes && slices.ContainsFunc(prev.Skills(), func(inv string) bool { return sameSkill(inv, s.Value) })
			}
		}
		return false
	case signalModel:
		// Its subagents' calls too, as a job run's model match counts them.
		return slices.ContainsFunc(t.Parsed.Calls(), func(u *collected.Usage) bool { return u.Model == s.Value })
	case signalModelSwitch:
		return t.Switched
	case signalContext:
		return t.Context >= signalCount(s)
	case signalCompaction:
		return t.Compacted
	case signalCacheRebuild:
		return len(t.Rebuilds(s.Value)) > 0
	case signalProject:
		return sess.Project == s.Value
	case signalShortPrompt:
		return t.Short(int(signalCount(s)))
	case signalRedo:
		if !t.Ran(s.Value) {
			return false
		}
		for j := i - 1; j >= max(0, i-th.RedoWithin); j-- {
			if sess.Turns[j].Ran(s.Value) {
				return true
			}
		}
	}
	return false
}

// signalCount is a normalized count signal's value.
func signalCount(s Signal) int64 {
	n, _ := strconv.ParseInt(s.Value, 10, 64)
	return n
}

// sameSkill matches an invocation such as pr or plugin:pr to a name given
// as pr, /pr or plugin:pr.
func sameSkill(invocation, name string) bool {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if invocation == name {
		return true
	}
	_, bare, ok := strings.Cut(invocation, ":")
	return ok && bare == name
}

// countsRunsOf reports whether a signal counts runs of the skill or command
// named existing, so a fix to it leaves the rate where it was.
func countsRunsOf(s Signal, existing string) bool {
	if s.Type != signalSkill || existing == "" {
		return false
	}
	return sameSkill(s.Value, existing) || sameSkill(existing, s.Value)
}

// callMatches reports whether a recorded call is to the tool named, or is a
// shell call whose command starts with the words given; empty matches all.
func callMatches(call, value string) bool {
	if value == "" {
		return true
	}
	if name, _, _ := strings.Cut(strings.TrimSpace(call), " "); name == value {
		return true
	}
	return slices.ContainsFunc(tasks.ShellArgv(call), func(a []string) bool { return history.HasPrefix(a, strings.Fields(value)) })
}

// sessionsFor counts where a signal could have matched since a moment:
// sessions with a prompt after it, and for a job or model signal job runs
// after it, in the signal's project if it names one.
func sessionsFor(d *history.Digest, s Signal, since time.Time) int {
	n := 0
	for _, sess := range d.Sessions {
		if (s.Project == "" || sess.Project == s.Project) && slices.ContainsFunc(sess.Turns, func(t *history.Turn) bool { return t.Parsed.At.After(since) }) {
			n++
		}
	}
	for _, g := range commandGroups(d, s) {
		n += len(g.Occurrences(since))
	}
	for _, r := range jobRuns(d, s) {
		n += boolCount(r.At.After(since))
	}
	return n
}

// commandGroups are the command-only groups a command-only signal
// names, in its project if it names one; none for another signal.
func commandGroups(d *history.Digest, s Signal) []*history.CommandGroup {
	if s.Type != signalCommandOnly {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(d.CommandOnly), func(g *history.CommandGroup) bool {
		return g.Command != s.Value || s.Project != "" && g.Project != s.Project
	})
}

// jobRuns are the runs of every job in the signal's project, for a job or
// model signal; none for another signal.
func jobRuns(d *history.Digest, s Signal) iter.Seq2[*history.Job, *history.JobRun] {
	return func(yield func(*history.Job, *history.JobRun) bool) {
		if s.Type != signalJob && s.Type != signalModel {
			return
		}
		for _, j := range d.JobList {
			if s.Project != "" && j.Project != s.Project {
				continue
			}
			for _, r := range j.Runs {
				if !yield(j, r) {
					return
				}
			}
		}
	}
}

// What confirm's note starts with when it closes or reopens a fix.
const (
	NoteConfirmed = "confirmed:"
	NoteNotFixed  = "not fixed yet:"
)

// Confirmed reports whether a refresh, not a person, closed e as fixed. An
// entry saved before Entry.Confirmed existed is read by its note.
func Confirmed(e status.Entry) bool {
	return e.Status == status.Fixed && (e.Confirmed || strings.HasPrefix(e.Note, NoteConfirmed))
}

// confirm checks each fix in progress against a newer digest of its
// account. Once the pattern's after_sessions sessions have run since it
// started, a fix whose signal rate has fallen by the pattern's percentage is
// marked fixed, and one whose rate has not fallen is reopened. Fixes without a signal, or whose signal
// counts runs of the skill or command the fix changes, are left to the
// person. It reports whether it changed s.
func confirm(s status.Statuses, d *history.Digest, now time.Time, cfg Config) bool {
	changed := false
	for id, e := range s {
		i := e.Item
		if e.Status != status.InProgress || !judgeable(i, d, cfg) {
			continue
		}
		after, sessions := countSince(d, i, e.At, cfg)
		if sessions < cfg.AfterSessions {
			continue
		}
		// The rates after/sessions and occurrences/sessions-before, compared
		// without dividing.
		since, before := after*i.Rate.Sessions, i.Rate.Occurrences*sessions
		switch {
		case since*100 <= before*(100-cfg.FallsByPercent):
			e.Confirmed = true
			e.Status, e.Note = status.Fixed, fmt.Sprintf(NoteConfirmed+" seen %s in %s since the fix, down from %s in %s before", text.Plural(after, "time"), text.Plural(sessions, "session"), text.Grouped(i.Rate.Occurrences), text.Grouped(i.Rate.Sessions))
		case since >= before:
			e.Status, e.Note = status.Open, fmt.Sprintf(NoteNotFixed+" seen %s in %s since the fix, against %s in %s before", text.Plural(after, "time"), text.Plural(sessions, "session"), text.Grouped(i.Rate.Occurrences), text.Grouped(i.Rate.Sessions))
		default:
			continue
		}
		e.At = now.UTC()
		s[id] = e
		changed = true
	}
	return changed
}

// judgeable reports whether cfg's signal can judge a fix of i from d.
func judgeable(i store.Recommendation, d *history.Digest, cfg Config) bool {
	return cfg.owns(i) && i.AccountKey == d.Account.Key && i.Signal != nil && i.Signal.Type != SignalNone &&
		i.Rate != nil && i.Rate.Sessions > 0 && !countsRunsOf(*i.Signal, i.Existing)
}

func countSince(d *history.Digest, i store.Recommendation, at time.Time, cfg Config) (after, sessions int) {
	for _, o := range occurrencesOf(d, *i.Signal, cfg.Thresholds) {
		if o.At.After(at) || i.Signal.Type == signalCommandOnly && history.DayEndsAfter(o.At, at) {
			after++
		}
	}
	return after, sessionsFor(d, *i.Signal, at)
}

// MeasureFor is how long after a fix a refresh keeps counting its signal.
const MeasureFor = 90 * 24 * time.Hour

// Measurement is the count of an applied fix's signal since its last status
// change, beside the counts the recommendation was made from.
type Measurement struct {
	Key                   string
	Entry                 status.Entry
	Occurrences, Sessions int
	Config                Config
}

// Measure counts the signal of each fix in progress or fixed that cfg can
// judge, until MeasureFor after its last status change. It changes nothing.
// In key order.
func Measure(s status.Statuses, d *history.Digest, now time.Time, cfg Config) []Measurement {
	out := []Measurement{}
	for _, key := range slices.Sorted(maps.Keys(s)) {
		e := s[key]
		// A status changed now, by this refresh's confirm, has nothing since.
		if e.Status != status.InProgress && e.Status != status.Fixed || !e.At.Before(now) || now.Sub(e.At) > MeasureFor || !judgeable(e.Item, d, cfg) {
			continue
		}
		after, sessions := countSince(d, e.Item, e.At, cfg)
		out = append(out, Measurement{Key: key, Entry: e, Occurrences: after, Sessions: sessions, Config: cfg})
	}
	return out
}
