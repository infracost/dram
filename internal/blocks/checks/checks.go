// Package checks holds the code check blocks a pack's detection.code names.
// A check reads collected history and nothing else, so it runs signed out.
package checks

import (
	"regexp"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/tasks"
)

// Call is one tool call a turn made.
type Call struct {
	Tool       string
	Command    string
	EvidenceID string
	At         time.Time
	// Index is where the call came in its turn. Calls in one record share a
	// timestamp, so it is the only order they have.
	Index int
	// Ended is how the call's result ended: one of the Ended values.
	Ended string
	// Edit is what the call wrote, when it edited a file.
	Edit *Edit
	// Path is the file a non-shell call names, such as a Read's file_path.
	Path string
	line string
}

// Turn is one prompt and the tool calls the agent made answering it. A turn
// opened by a call has no prompt.
type Turn struct {
	SessionID  string
	At         time.Time
	PromptID   string
	PromptText string
	Calls      []Call
}

// How a call ended.
const (
	EndedRan      = "ran"
	EndedFailed   = "failed"
	EndedRefused  = "refused"
	EndedNoResult = "no_result"
)

// Input is the history every check in a run reads, built once.
type Input struct {
	Turns []Turn
	// Sessions is how many sessions the turns came from.
	Sessions int
	projects map[string]project
	// sessions are the top-level sessions in report order, for the checks
	// whose case is a session or a project.
	sessions []sessionFacts
}

// project is the repository one session worked in, and what setup read
// there. Without a setup, dir is the session's working directory. read says
// setup read the project, and account is the session's account config.
type project struct {
	dir     string
	config  collected.Config
	read    bool
	account collected.Config
}

// sessionFacts is what the session and project checks read of one session.
type sessionFacts struct {
	id string
	at time.Time
	// bypassJudged says bypassPermissions was on with a worktree state known,
	// and bypassOutside that it was on while the directory was not one.
	bypassJudged, bypassOutside bool
	// rebuilds counts the avoidable cache rebuilds, and measured says the
	// session's model calls were read for them.
	rebuilds int
	measured bool
}

// Result is what one check found: Counted is every case it was counted
// against, Occurrences the subset it fired on.
type Result struct {
	Counted     []Occurrence
	Occurrences []Occurrence
}

// Applicable is how many cases the check was counted against.
func (r Result) Applicable() int { return len(r.Counted) }

// Met is the cases where the pattern held.
func (r Result) Met() int { return len(r.Counted) - len(r.Occurrences) }

// Occurrence is one case a check fired on.
type Occurrence struct {
	SessionID  string
	At         time.Time
	EvidenceID string
	Detail     string
	// Index is the call's place in its turn, so two calls in one record are
	// two cases and not one.
	Index int
	// Asked is the prompt that opened the call's turn, made by Asked, and
	// AskedID the record it came from.
	Asked   string
	AskedID string
	Ended   string
	// Unit is what the case is: empty for a call, UnitSession or
	// UnitProject. A session case cites the session id, a project case the
	// project directory, each as EvidenceID with Index 0.
	Unit string
}

// Case units other than a call.
const (
	UnitSession = "session"
	UnitProject = "project"
)

// Gate is which calls a pattern is counted against. A pattern with no gate
// is counted against every call.
type Gate func(Turn, Call) bool

// Implemented reports whether this build runs the named check block. A pack
// may name a declared block this build does not run yet.
func Implemented(block string) bool {
	switch block {
	case blockToolCallSequence, blockToolCallMatches, blockRepoFileMatches, blockCIRuns,
		blockCacheRebuilds, blockIsolatedRun, blockInstructionsFile, blockUnscopedAllow:
		return true
	}
	return false
}

// Block names this package implements.
const (
	blockToolCallSequence = "tool_call_sequence"
	blockToolCallMatches  = "tool_call_matches"
	blockRepoFileMatches  = "repo_file_matches"
)

// Run dispatches one detection.code entry to its block. It reports false for
// a block this build does not run.
func Run(block string, params map[string]any, in *Input, gate Gate) (Result, bool, error) {
	switch block {
	case blockToolCallSequence:
		p, err := sequenceParams(params)
		if err != nil {
			return Result{}, true, err
		}
		return toolCallSequence(in, gate, p), true, nil
	case blockToolCallMatches:
		m, err := matcherOf(params)
		if err != nil {
			return Result{}, true, err
		}
		return toolCallMatches(in, gate, m), true, nil
	case blockRepoFileMatches:
		f, err := fileMatchOf(params)
		if err != nil {
			return Result{}, true, err
		}
		res, err := repoFileMatches(in, gate, f)
		return res, true, err
	case blockCIRuns:
		return ciRunsCheck(in, gate, params), true, nil
	case blockCacheRebuilds:
		return cacheRebuilds(in, gate, params), true, nil
	case blockIsolatedRun:
		return isolatedRun(in, gate), true, nil
	case blockInstructionsFile:
		return instructionsFile(in, gate), true, nil
	case blockUnscopedAllow:
		return unscopedAllow(in, gate), true, nil
	}
	return Result{}, false, nil
}

// GateImplemented reports whether this build runs the named applies_to block.
func GateImplemented(block string) bool {
	return block == blockToolCallMatches || block == blockRepoFileMatches
}

// GateOf is the gate an applies_to block describes over in. It reports false
// for a block this build does not run, which narrows a pattern to nothing.
func GateOf(block string, params map[string]any, in *Input) (Gate, bool, error) {
	switch block {
	case blockToolCallMatches:
		m, err := matcherOf(params)
		if err != nil {
			return nil, false, err
		}
		return func(_ Turn, c Call) bool { return m.matches(c) }, true, nil
	case blockRepoFileMatches:
		f, err := fileMatchOf(params)
		if err != nil {
			return nil, false, err
		}
		gate, err := f.gateOf(in)
		if err != nil {
			return nil, false, err
		}
		return gate, true, nil
	}
	return nil, false, nil
}

// ProjectOf is the project setup read that a directory is in: the deepest
// one at or above it, or "" when there is none.
func ProjectOf(s *collected.Setup, dir string) string {
	best := ""
	if s == nil || dir == "" {
		return best
	}
	for p := range s.Projects {
		if fsutil.Inside(dir, p) && len(p) > len(best) {
			best = p
		}
	}
	return best
}

// NewInput reads the turns and tool calls a run's checks see.
func NewInput(r *collected.Report) *Input {
	in := &Input{projects: map[string]project{}}
	if r == nil || r.Activity == nil {
		return in
	}
	rebuilds := map[string]int{}
	// Only a session with model calls in a report that looked for rebuilds was
	// measured; any other session says nothing about its cache.
	measured := map[string]bool{}
	if c := r.Activity.CacheRebuilds; c != nil {
		for _, u := range r.Usage {
			measured[u.SessionID] = true
		}
		for _, rb := range c.Rebuilds {
			if rb.Cause == collected.RebuildIdle || rb.Cause == collected.RebuildModelSwitch {
				rebuilds[rb.SessionID]++
			}
		}
	}
	for _, s := range r.Activity.Sessions {
		p := project{dir: s.Meta.Cwd}
		if dir := ProjectOf(r.Setup, s.Meta.Cwd); dir != "" {
			p = project{dir: dir, config: r.Setup.Projects[dir], read: true}
		}
		if r.Setup != nil {
			p.account = r.Setup.Accounts[s.Meta.Root]
		}
		in.projects[s.Meta.SessionID] = p
		if !s.Meta.Subagent {
			one := sessionOf(s)
			one.rebuilds, one.measured = rebuilds[s.Meta.SessionID], measured[s.Meta.SessionID]
			in.sessions = append(in.sessions, one)
		}
	}
	for _, s := range tasks.SessionEvents(r, false) {
		id := s.Session.Meta.SessionID
		in.Sessions++
		open := -1
		written := map[string]string{}
		// waiting holds the open turn's calls with no result yet, by call text,
		// oldest first. A result pairs only within its call's turn, so a call
		// left without one cannot take a later call's result.
		waiting := map[string][]int{}
		for _, e := range s.Events {
			switch {
			case e.Prompt:
				in.Turns = append(in.Turns, Turn{SessionID: id, At: e.Timestamp, PromptID: e.ID, PromptText: e.Text})
				open = len(in.Turns) - 1
				clear(waiting)
			case e.Role == "tool_call":
				if open < 0 {
					in.Turns = append(in.Turns, Turn{SessionID: id, At: e.Timestamp})
					open = len(in.Turns) - 1
				}
				calls := callsOf(e)
				for i := range calls {
					calls[i].Index = len(in.Turns[open].Calls) + i
					calls[i].Ended = EndedNoResult
					if calls[i].Edit != nil {
						baseline(written, calls[i].Edit)
					}
					key := resultKey(calls[i].line)
					waiting[key] = append(waiting[key], calls[i].Index)
				}
				in.Turns[open].Calls = append(in.Turns[open].Calls, calls...)
			case e.Role == "tool_result" && open >= 0:
				segments := tasks.ToolSegments(e.Text)
				for _, seg := range segments {
					key := resultKey(seg.Call)
					if q := waiting[key]; len(q) > 0 && seg.Call != sessions.UnknownToolCall {
						c := &in.Turns[open].Calls[q[0]]
						c.Ended = endedOf(e, segments, seg)
						if c.Edit != nil && strings.Contains(seg.Result, created) {
							c.Edit.Replaced = false
						}
						// An edit that did not run leaves the file's text unknown.
						if c.Edit != nil && c.Ended != EndedRan {
							delete(written, c.Edit.Path)
						}
						waiting[key] = q[1:]
					}
				}
			}
		}
	}
	// A session case shows the day its first turn came in.
	first := map[string]time.Time{}
	for _, t := range in.Turns {
		if _, ok := first[t.SessionID]; !ok {
			first[t.SessionID] = t.At
		}
	}
	for i := range in.sessions {
		in.sessions[i].at = first[in.sessions[i].id]
	}
	return in
}

// sessionOf reads the facts a session check needs. It walks the mode and
// worktree state in order; before the first worktree fact, that fact's state
// holds.
func sessionOf(s collected.Session) sessionFacts {
	out := sessionFacts{id: s.Meta.SessionID}
	var mode string
	var tree *bool
	for _, f := range s.Facts {
		if f.Kind == collected.FactWorktree && f.Worktree != nil {
			tree = f.Worktree
			break
		}
	}
	for _, f := range s.Facts {
		switch {
		case f.Kind == collected.FactPermissionMode && f.Mode != "":
			mode = f.Mode
		case f.Kind == collected.FactWorktree && f.Worktree != nil:
			tree = f.Worktree
		default:
			continue
		}
		if mode == bypassMode && tree != nil {
			out.bypassJudged = true
			out.bypassOutside = out.bypassOutside || !*tree
		}
	}
	return out
}

// callsOf reads the tool calls one record holds. An agent writes several
// calls from one answer as one record, a line each.
func callsOf(e *collected.Evidence) []Call {
	var out []Call
	for _, line := range strings.Split(e.Text, "\n") {
		name, args, found := strings.Cut(strings.TrimSpace(line), " ")
		if !found || name == "" || !strings.HasPrefix(args, "{") {
			continue
		}
		out = append(out, Call{Tool: name, Command: tasks.ShellCommand(line), EvidenceID: e.ID, At: e.Timestamp, Edit: editOf(line), Path: pathOf(line), line: line})
	}
	return out
}

// resultKey is the call text a result repeats. Agents differ in whether they
// cut it, so both sides are cut the same way.
func resultKey(call string) string { return sessions.Truncate(call, sessions.MaxResultCall) }

// endedOf is how one segment of a result record ended. A declined record
// marks the whole record, so only a single-segment record says which call
// the person declined; in a larger one a declined call reads as failed.
func endedOf(e *collected.Evidence, segments []tasks.Segment, seg tasks.Segment) string {
	switch {
	case !tasks.SegmentFailed(e, len(segments), seg):
		return EndedRan
	case e.Rejected && len(segments) == 1:
		return EndedRefused
	}
	return EndedFailed
}

// Asked is how a case quotes the prompt behind it: one line, redacted and
// clipped. A quote check re-runs it against the source record.
func Asked(text string) string {
	if text == "" {
		return ""
	}
	return sessions.ClipPersonal(oneLine(text), detailRunes)
}

// matcher is a tool_call_matches block: a tool name, a pattern the command
// line or the file path must match, or a mix. With ranOnly, a call that
// failed or was refused does not match.
type matcher struct {
	tool    string
	command *regexp.Regexp
	path    *regexp.Regexp
	ranOnly bool
}

func matcherOf(params map[string]any) (matcher, error) {
	var m matcher
	m.tool, _ = params["tool"].(string)
	m.ranOnly, _ = params["ran_only"].(bool)
	var err error
	if m.command, err = regexParam(params, "command_matches"); err != nil {
		return m, err
	}
	if m.path, err = regexParam(params, "path_matches"); err != nil {
		return m, err
	}
	return m, nil
}

// empty reports a matcher that names nothing, which matches no call.
func (m matcher) empty() bool { return m.tool == "" && m.command == nil && m.path == nil }

// matches reports whether a call is one this matcher names. A named shell
// tool matches any agent's shell tool, which each calls something different,
// a named edit tool matches any file-editing call, and a named read tool any
// file-reading one.
func (m matcher) matches(c Call) bool {
	if m.empty() {
		return false
	}
	if m.tool != "" && !sameTool(m.tool, c.Tool) && (!editTools[strings.ToLower(m.tool)] || c.Edit == nil) && (!readTools[strings.ToLower(m.tool)] || !readTools[strings.ToLower(c.Tool)]) {
		return false
	}
	if m.command != nil && (c.Command == "" || !m.command.MatchString(c.Command)) {
		return false
	}
	if m.path != nil && (c.Path == "" || !m.path.MatchString(c.Path)) {
		return false
	}
	return !m.ranOnly || c.ran()
}

func sameTool(want, got string) bool {
	if strings.EqualFold(want, got) {
		return true
	}
	return tasks.ShellTool(want) && tasks.ShellTool(got)
}

// detailRunes is how much of a command line a case keeps, the same cap the
// history digest uses.
const detailRunes = 200

// ran reports a call that neither failed nor was refused. A call with no
// result is taken to have run.
func (c Call) ran() bool { return c.Ended != EndedRefused && c.Ended != EndedFailed }

// detail is what a renderer shows for a matched call: its command line, else
// the tool and the file it names. Both are the person's own text, so they
// are redacted and clipped before they are saved.
func (c Call) detail() string {
	switch {
	case c.Command != "":
		return sessions.ClipPersonal(oneLine(c.Command), detailRunes)
	case c.Path != "":
		return sessions.ClipPersonal(oneLine(c.Tool+" "+fsutil.Tilde(c.Path)), detailRunes)
	}
	return c.Tool
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// whole reads a parameter the schema says is an integer, whichever numeric
// type the decoder gave it.
func whole(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

// occurrenceOf cites a matched call back to the history.
func occurrenceOf(t Turn, c Call) Occurrence {
	return Occurrence{
		SessionID: t.SessionID, At: c.At, EvidenceID: c.EvidenceID, Detail: c.detail(), Index: c.Index,
		Asked: Asked(t.PromptText), AskedID: t.PromptID, Ended: c.Ended,
	}
}
