package tasks

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
)

const (
	roleCreated = "created"
	roleSeen    = "seen"

	refPR       = "pr"
	refIssue    = "issue"
	refTicket   = "ticket"
	refPushMain = "push-main"

	trackerGitHub  = "github"
	trackerGitLab  = "gitlab"
	trackerLinear  = "linear"
	trackerJira    = "jira"
	trackerUnknown = "unknown"

	fromBranch = "branch"
	fromPrompt = "prompt"
	fromAgent  = "agent"
	fromTool   = "tool"
)

var fromOrder = []string{fromBranch, fromPrompt, fromAgent, fromTool}

// A reference the person named, in a prompt or in the work branch they chose,
// weighs as much as ten passing mentions in agent text or tool output.
const personWeight = 10

// ref is a reference as grouping sees it: the reported fields plus the weight
// and shapes the person named it with, and the forge repo of a PR or issue.
type ref struct {
	collected.TaskRef
	repo          string
	person        int
	byURL, byBare bool
}

const (
	commandStart  = `(?:^|[;&|(]|\\n|"(?:command|cmd)"\s*:\s*"|\[\s*"|,\s*")\s*(?:\w+=\S*\s+)*`
	ticketPattern = `[a-z][a-z0-9]{1,9}-\d{1,6}`
	// A GitLab project path is a group, any subgroups and the project. Its
	// segments never start with a dash, so /-/ is not taken as part of it.
	gitlabPath = `[\w.][\w.-]*(?:/[\w.][\w.-]*)+?`
)

var (
	// A GitHub PR or issue names owner/repo; a GitLab one names a project path.
	forgeURL = regexp.MustCompile(`(?i)\b(?:(github\.com/[\w.-]+/[\w.-]+)/(pull|issues)|(gitlab[\w.-]*/` + gitlabPath + `)(?:/-)?/(merge_requests|issues))/(\d+)`)
	barePR   = regexp.MustCompile(`(?i)\b(?:PR|pull request|MR|merge request)\s*#?(\d+)\b`)
	// A Jira URL needs a dotted host, with an optional port, directly before
	// /browse/, so a file path or a /jira/browse/ context path never matches.
	ticketURL    = regexp.MustCompile(`(?i)\blinear\.app/([\w-]+)/issue/(` + ticketPattern + `)\b|(?:^|[a-z][a-z0-9+.-]*://|//|[\s"'(<\[{=,])((?:[a-z0-9-]+\.)+[a-z]{2,})(?::\d+)?/browse/(` + ticketPattern + `)\b`)
	bareTicket   = regexp.MustCompile(`\b([A-Z][A-Z0-9]{1,9}-\d{1,6})\b`)
	branchTicket = regexp.MustCompile(`(?i)(?:^|[/_])(` + ticketPattern + `)(?:$|[-_/])`)
	pushMain     = regexp.MustCompile(`(?m)(?:\.\.\.?([0-9a-f]{7,40})|\[new branch\])\s+\S+\s+->\s+(?:main|master)(?:\s+\(forced update\))?\s*$`)
	pushRemote   = regexp.MustCompile(`(?m)^To\s+(\S+)\s*$`)
	toolCall     = regexp.MustCompile(`(?ms)^` + regexp.QuoteMeta(sessions.ToolCallPrefix) + `(.*?)` + regexp.QuoteMeta(sessions.ToolResultPrefix))
	githubRepo   = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
	gitlabRepo   = regexp.MustCompile(`^` + gitlabPath + `$`)
	// A command counts only where one starts: the start of the command string or
	// an argv entry, or after a shell separator. A grep that mentions one doesn't.
	ghCreate  = regexp.MustCompile(commandStart + `gh\s+(pr|issue)\s+create\b`)
	cliCreate = regexp.MustCompile(commandStart + `(linear|jira)\s+issue\s+create\b`)
	gitPush   = regexp.MustCompile(commandStart + `git\s+(?:-C\s+\S+\s+)*push\b`)
	mcpCreate = regexp.MustCompile(`(?i)(linear)\w*__(?:create_issue|save_issue)$|createJiraIssue$`)
	idArg     = regexp.MustCompile(`"id"\s*:`)
)

// notTickets are prefixes that look like ticket keys but never are, such as
// GPT-5, UTF-8, X86-64, CVE-2024-1 or STEP-2.
var notTickets = map[string]bool{"AES": true, "AGPL": true, "AMD64": true, "APACHE": true, "ARM": true, "ARM64": true, "AWS": true, "BSD": true, "BUMP": true, "CDDL": true, "CLAUDE": true, "COVID": true, "CVE": true, "CWE": true, "DAY": true, "ECMA": true, "EPL": true, "ES": true, "GEMINI": true, "GHSA": true, "GPL": true, "GPT": true, "HOTFIX": true, "HTTP": true, "IPV": true, "IPV4": true, "IPV6": true, "ISO": true, "K8S": true, "LGPL": true, "LLAMA": true, "MP3": true, "MP4": true, "MPL": true, "NODE": true, "PART": true, "PEP": true, "PHASE": true, "PYTHON": true, "RC": true, "RELEASE": true, "RFC": true, "RSA": true, "SHA": true, "SONNET": true, "SP": true, "SSH": true, "SSL": true, "STEP": true, "TLS": true, "UTF": true, "VERSION": true, "WEEK": true, "WIN32": true, "X64": true, "X86": true}

// shellTools are the agents' shell tools, by lowercased name.
var shellTools = map[string]bool{"bash": true, "shell": true, "exec_command": true, "local_shell": true, "shell_command": true, "run_shell_command": true, "run_in_terminal": true, "powershell": true}

func ticketID(id string) string {
	id = strings.ToUpper(id)
	if notTickets[ticketPrefix(id)] {
		return ""
	}
	return id
}

func ticketPrefix(id string) string {
	prefix, _, _ := strings.Cut(id, "-")
	return prefix
}

func letters(s string) int {
	n := 0
	for _, c := range s {
		if c >= 'A' && c <= 'Z' {
			n++
		}
	}
	return n
}

type creation struct{ kind, evidence string }

// creationOf returns what a tool call creates, if anything: `gh pr create`
// creates a PR, `gh pr view` creates nothing.
func creationOf(call string) creation {
	name, args, _ := strings.Cut(strings.TrimSpace(call), " ")
	if shellTools[strings.ToLower(name)] {
		if !strings.Contains(args, "create") {
			return creation{}
		}
		if m := ghCreate.FindStringSubmatch(args); m != nil {
			return creation{m[1], "gh_" + m[1] + "_create_output"}
		}
		if m := cliCreate.FindStringSubmatch(args); m != nil {
			return creation{refTicket, m[1] + "_create_output"}
		}
		return creation{}
	}
	m := mcpCreate.FindStringSubmatch(name)
	if m == nil || strings.HasSuffix(name, "save_issue") && idArg.MatchString(args) {
		return creation{}
	}
	tracker := trackerLinear
	if m[1] == "" {
		tracker = trackerJira
	}
	return creation{refTicket, tracker + "_create_output"}
}

// runsPush reports whether a shell call runs git push for real.
func runsPush(call string) bool {
	name, args, _ := strings.Cut(strings.TrimSpace(call), " ")
	return shellTools[strings.ToLower(name)] && strings.Contains(args, "push") && gitPush.MatchString(args) && !strings.Contains(args, "--dry-run")
}

func newRef(typ, tracker, scope, id string) ref {
	return ref{TaskRef: collected.TaskRef{Role: roleSeen, Type: typ, Tracker: tracker, Scope: scope, ID: id, From: []string{}}}
}

// hits finds the references in one chunk of text, in a stable order: URLs
// first, so a created resource is the first of its type, then bare ids with
// the URLs taken out so a key is never counted twice in one record.
func hits(text string, prompt bool) []ref {
	out := []ref{}
	// Each pattern needs a literal most text lacks; checking for it first
	// keeps the regexps off the long tool results that can't match.
	lower := strings.ToLower(text)
	forge := strings.Contains(lower, "github.com/") || strings.Contains(lower, "gitlab")
	tickets := strings.Contains(lower, "linear.app/") || strings.Contains(lower, "/browse/")
	if !forge && !tickets && !dashDigit(text) && !prompt {
		return out
	}
	if forge {
		for _, m := range forgeURL.FindAllStringSubmatch(text, -1) {
			typ, tracker := refPR, trackerGitHub
			if strings.EqualFold(m[2]+m[4], "issues") {
				typ = refIssue
			}
			if m[3] != "" {
				tracker = trackerGitLab
			}
			repo := strings.ToLower(m[1] + m[3])
			_, scope, _ := strings.Cut(repo, "/")
			r := newRef(typ, tracker, scope, m[5])
			r.repo, r.byURL = repo, prompt
			out = append(out, r)
		}
	}
	if tickets {
		for _, m := range ticketURL.FindAllStringSubmatch(text, -1) {
			tracker, scope, raw := trackerLinear, strings.ToLower(m[1]), m[2]
			if m[2] == "" {
				tracker, scope, raw = trackerJira, strings.ToLower(m[3]), m[4]
			}
			if id := ticketID(raw); id != "" {
				r := newRef(refTicket, tracker, scope, id)
				r.byURL = prompt
				out = append(out, r)
			}
		}
	}
	rest := text
	if tickets {
		rest = ticketURL.ReplaceAllString(text, " ")
	}
	if dashDigit(rest) {
		for _, m := range bareTicket.FindAllStringSubmatch(rest, -1) {
			// Two letters keep names like V8-2 or X86-64 out.
			if id := ticketID(m[1]); id != "" && letters(ticketPrefix(m[1])) >= 2 {
				r := newRef(refTicket, trackerUnknown, "", id)
				r.byBare = prompt
				out = append(out, r)
			}
		}
	}
	if prompt {
		bare := text
		if forge {
			bare = forgeURL.ReplaceAllString(text, "")
		}
		for _, m := range barePR.FindAllStringSubmatch(bare, -1) {
			out = append(out, newRef(refPR, trackerUnknown, "", m[1]))
		}
	}
	return out
}

// dashDigit reports whether text has a dash followed by a digit, which
// every bare ticket ID has.
func dashDigit(text string) bool {
	for i := strings.IndexByte(text, '-'); i >= 0 && i+1 < len(text); {
		if c := text[i+1]; c >= '0' && c <= '9' {
			return true
		}
		j := strings.IndexByte(text[i+1:], '-')
		if j < 0 {
			return false
		}
		i += 1 + j
	}
	return false
}

// remoteScope is the forge, repo and host-qualified repo of a push remote,
// kept only for GitHub's owner/repo and GitLab's group and project path.
func remoteScope(remote string) (string, string, string) {
	remote, _, _ = strings.Cut(remote, "?")
	host, path, _ := strings.Cut(NormalizeRemote(remote), "/")
	switch {
	case strings.HasPrefix(host, "github") && githubRepo.MatchString(path):
		return trackerGitHub, path, strings.ToLower(host + "/" + path)
	case strings.HasPrefix(host, "gitlab") && gitlabRepo.MatchString(path):
		return trackerGitLab, path, strings.ToLower(host + "/" + path)
	}
	return trackerUnknown, "", ""
}

// pushes finds the updates to main or master in the output of a git push.
func pushes(text string) []ref {
	tracker, scope, repo := trackerUnknown, "", ""
	if m := pushRemote.FindStringSubmatch(text); m != nil {
		tracker, scope, repo = remoteScope(m[1])
	}
	matches := pushMain.FindAllStringSubmatch(text, -1)
	out := make([]ref, 0, len(matches))
	for _, m := range matches {
		id := cmp.Or(m[1], "new")
		r := newRef(refPushMain, tracker, scope, id)
		r.repo, r.Role, r.Evidence = repo, roleCreated, "git_push_output"
		out = append(out, r)
	}
	return out
}

// refKey keys a forge reference on its host as well as its scope, since the
// same project path on two GitLab hosts names two resources.
func refKey(r ref) string {
	scope := cmp.Or(r.repo, r.Scope)
	return r.Type + "\x00" + r.Tracker + "\x00" + strings.ToLower(scope) + "\x00" + strings.ToUpper(r.ID)
}

type refSet struct {
	byKey map[string]*ref
	order []string
}

func newRefSet() refSet {
	return refSet{byKey: map[string]*ref{}}
}

func (s *refSet) add(r ref) {
	k := refKey(r)
	old, ok := s.byKey[k]
	if !ok {
		c := r
		c.From = slices.Clone(r.From)
		s.byKey[k] = &c
		s.order = append(s.order, k)
		return
	}
	merge(old, r)
}

// merge folds r into old; old becomes created when r is.
func merge(old *ref, r ref) {
	old.Weight += r.Weight
	old.person += r.person
	for _, f := range r.From {
		if !slices.Contains(old.From, f) {
			old.From = append(old.From, f)
		}
	}
	if old.At.IsZero() || !r.At.IsZero() && r.At.Before(old.At) {
		old.At = r.At
	}
	old.byURL, old.byBare = old.byURL || r.byURL, old.byBare || r.byBare
	if r.Role == roleCreated && old.Role != roleCreated {
		old.Role, old.Evidence = r.Role, r.Evidence
	}
}

func (s *refSet) list() []ref {
	out := make([]ref, 0, len(s.order))
	for _, k := range s.order {
		out = append(out, *s.byKey[k])
	}
	return out
}

type refScan struct {
	refSet
	origin  string
	pending creation
	pushing bool
}

// record adds one transcript record's references, each once however often it
// appears. A reference the session already saw stays seen, since a resource
// cannot be named before it exists.
func (s *refScan) record(found []ref, from string, at time.Time) {
	local := newRefSet()
	for _, r := range found {
		local.add(r)
	}
	for _, r := range foldBare(local.list(), s.origin) {
		r.Weight, r.At, r.From = 1, at, []string{from}
		if from == fromPrompt || from == fromBranch {
			r.Weight, r.person = personWeight, personWeight
		}
		if _, seen := s.byKey[refKey(r)]; seen {
			r.Role, r.Evidence = roleSeen, ""
		}
		s.add(r)
	}
}

func markCreated(found []ref, c creation) {
	if c.kind == "" {
		return
	}
	for i := range found {
		if found[i].Type == c.kind {
			found[i].Role, found[i].Evidence = roleCreated, c.evidence
			return
		}
	}
}

func (s *refScan) event(e *collected.Evidence) {
	at := e.Timestamp
	switch e.Role {
	case "user":
		if at.IsZero() {
			return
		}
		s.record(hits(e.Text, true), fromPrompt, at)
	case "assistant", "context_summary":
		s.record(hits(e.Text, false), fromAgent, at)
	case "tool_call":
		s.record(hits(e.Text, false), fromTool, at)
		s.pending, s.pushing = creation{}, false
		for _, line := range strings.Split(e.Text, "\n") {
			if c := creationOf(line); c.kind != "" && s.pending.kind == "" {
				s.pending = c
			}
			s.pushing = s.pushing || runsPush(line)
		}
	case "tool_result":
		found := []ref{}
		segments := ToolSegments(e.Text)
		for _, seg := range segments {
			c, push := s.pending, s.pushing
			if seg.Call != "" && seg.Call != sessions.UnknownToolCall {
				c, push = creationOf(seg.Call), runsPush(seg.Call)
			}
			failed := SegmentFailed(e, len(segments), seg)
			part := hits(seg.Result, false)
			if !failed {
				markCreated(part, c)
				if push {
					part = append(part, pushes(seg.Result)...)
				}
			}
			found = append(found, part...)
		}
		s.pending, s.pushing = creation{}, false
		s.record(found, fromTool, at)
	}
}

// Segment is one call in a tool result record and the output it gave.
type Segment struct{ Call, Result string }

// ToolSegments splits a tool result record into each call and its output. A
// call can span lines, as a raw apply_patch does. A tool's output can hold a
// line that looks like a call, so a call starts at the last call prefix before
// its result.
func ToolSegments(text string) []Segment {
	locs := toolCall.FindAllStringSubmatchIndex(text, -1)
	if len(locs) == 0 {
		return []Segment{{"", text}}
	}
	for _, l := range locs {
		if i := strings.LastIndex(text[l[2]:l[3]], "\n"+sessions.ToolCallPrefix); i >= 0 {
			l[0] = l[2] + i + 1
			l[2] = l[0] + len(sessions.ToolCallPrefix)
		}
	}
	out := []Segment{}
	if locs[0][0] > 0 {
		out = append(out, Segment{"", text[:locs[0][0]]})
	}
	for i, l := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		out = append(out, Segment{text[l[2]:l[3]], text[l[1]:end]})
	}
	return out
}

// SegmentFailed reports whether one of a result record's n segments failed:
// the record failed, and it holds one segment or the segment's last line
// starts with the error marker, which Copilot follows with a message.
func SegmentFailed(e *collected.Evidence, n int, seg Segment) bool {
	if !e.ToolError {
		return false
	}
	if n == 1 {
		return true
	}
	body := strings.TrimRight(seg.Result, " \t\r\n")
	return strings.HasPrefix(body[strings.LastIndex(body, "\n")+1:], sessions.ToolErrorMarker)
}

// scanRefs collects every reference a session names: in its work branch, the
// person's prompts, agent text and tool calls and output.
func scanRefs(s session, events []*collected.Evidence) []ref {
	scan := &refScan{refSet: newRefSet(), origin: s.Origin}
	if b := workBranch(s); b != "" {
		found := []ref{}
		for _, m := range branchTicket.FindAllStringSubmatch(b, -1) {
			if id := ticketID(m[1]); id != "" {
				found = append(found, newRef(refTicket, trackerUnknown, "", id))
			}
		}
		scan.record(found, fromBranch, s.Start)
	}
	for _, e := range events {
		scan.event(e)
	}
	return foldBare(scan.list(), s.Origin)
}

// foldBare merges a bare ticket key into the one URL that names it, and a
// bare PR number into the same-numbered PR URL of the session's own repo.
func foldBare(refs []ref, origin string) []ref {
	out := []ref{}
	into := map[int]int{}
	for i, r := range refs {
		if r.Scope != "" || r.Type != refTicket && r.Type != refPR {
			continue
		}
		match := -1
		for j, o := range refs {
			if o.Scope == "" || o.Type != r.Type || !strings.EqualFold(o.ID, r.ID) || r.Type == refPR && (origin == "" || o.repo != origin) {
				continue
			}
			if match >= 0 {
				match = -2
				break
			}
			match = j
		}
		if match >= 0 {
			into[i] = match
		}
	}
	index := map[int]int{}
	for i, r := range refs {
		if _, folded := into[i]; !folded {
			index[i] = len(out)
			out = append(out, r)
		}
	}
	for i, r := range refs {
		j, folded := into[i]
		if !folded {
			continue
		}
		merge(&out[index[j]], r)
	}
	return out
}

// taskRefs merges the member sessions' references into the task's list:
// created first, then the most named.
func taskRefs(members [][]ref, origin string) []collected.TaskRef {
	set := newRefSet()
	for _, refs := range members {
		for _, r := range refs {
			set.add(r)
		}
	}
	// A ticket key without a tracker URL may be a look-alike, such as a model
	// name or advisory id.
	refs := slices.DeleteFunc(foldBare(set.list(), origin), func(r ref) bool {
		return r.Type == refTicket && r.Scope == ""
	})
	slices.SortStableFunc(refs, func(a, b ref) int {
		if (a.Role == roleCreated) != (b.Role == roleCreated) {
			if a.Role == roleCreated {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.Weight, a.Weight), a.At.Compare(b.At), cmp.Compare(refKey(a), refKey(b)))
	})
	out := make([]collected.TaskRef, len(refs))
	for i, r := range refs {
		slices.SortStableFunc(r.From, func(a, b string) int { return cmp.Compare(slices.Index(fromOrder, a), slices.Index(fromOrder, b)) })
		out[i] = r.TaskRef
	}
	return out
}
