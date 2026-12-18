package checks

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/tasks"
)

// fileMatch is a repo_file_matches block's parameters. Every regex runs over
// one line at a time, without its indentation.
type fileMatch struct {
	// hit is what setup keeps when a project's file matches glob and contains.
	hit          collected.FileHit
	present      bool
	contains     *regexp.Regexp
	scope        string
	any          []*regexp.Regexp
	blockMatches *regexp.Regexp
	missing      *regexp.Regexp
	exceptIn     *regexp.Regexp
	capture      *regexp.Regexp
}

// Scopes a repo_file_matches check reads an edit at.
const (
	scopeChangedLines = "changed_lines"
	scopeAddedBlocks  = "added_blocks"
)

// appliers are the tools whose apply subcommand applies infrastructure code.
var appliers = []string{"terraform", "tofu", "terragrunt"}

func fileMatchOf(params map[string]any) (fileMatch, error) {
	f := fileMatch{scope: scopeChangedLines, hit: hitOf(params)}
	f.present, _ = params["present"].(bool)
	if s, _ := params["scope"].(string); s != "" {
		f.scope = s
	}
	if f.scope != scopeChangedLines && f.scope != scopeAddedBlocks {
		return f, fmt.Errorf("repo_file_matches: scope %q is not one this CLI runs", f.scope)
	}
	var err error
	for key, to := range map[string]**regexp.Regexp{
		"contains": &f.contains, "block_matches": &f.blockMatches, "missing": &f.missing,
		"except_in": &f.exceptIn, "capture": &f.capture,
	} {
		if *to, err = regexParam(params, key); err != nil {
			return f, fmt.Errorf("repo_file_matches: %w", err)
		}
	}
	for _, s := range strs(params["any"]) {
		re, err := regexp.Compile(s)
		if err != nil {
			return f, fmt.Errorf("repo_file_matches: any %q: %w", s, err)
		}
		f.any = append(f.any, re)
	}
	return f, nil
}

func hitOf(params map[string]any) collected.FileHit {
	var h collected.FileHit
	h.Glob, _ = params["glob"].(string)
	h.Contains, _ = params["contains"].(string)
	return h
}

// gateOf admits, with present, every call in a project that has a matching
// file; else each edit admits accepts, and every call in its session.
func (f fileMatch) gateOf(in *Input) (Gate, error) {
	if f.hit.Glob == "" {
		return nil, fmt.Errorf("repo_file_matches: a gate needs glob")
	}
	if f.present {
		return func(t Turn, _ Call) bool { return f.held(in.projects[t.SessionID].config.Files) }, nil
	}
	touched := map[string]bool{}
	for _, t := range in.Turns {
		for _, c := range t.Calls {
			if f.admits(in, t, c) {
				touched[t.SessionID] = true
			}
		}
	}
	return func(t Turn, c Call) bool {
		if c.Edit != nil {
			return f.admits(in, t, c)
		}
		return touched[t.SessionID]
	}, nil
}

// admits reports an edit that ran to a file the glob matches. With contains,
// it must add a known line contains matches and except_in does not name.
func (f fileMatch) admits(in *Input, t Turn, c Call) bool {
	if c.Edit == nil || !c.ran() || !fsutil.MatchGlob(f.hit.Glob, in.rel(t.SessionID, c.Edit.Path)) {
		return false
	}
	if f.contains == nil {
		return true
	}
	return c.Edit.Known && !c.Edit.Replaced && slices.ContainsFunc(c.Edit.added(), func(l line) bool {
		return !f.excepted(l) && f.contains.MatchString(l.text)
	})
}

// held reports a project file that matches the glob, and contains when it
// names one, as setup read them.
func (f fileMatch) held(files []collected.FileHit) bool { return slices.Contains(files, f.hit) }

// repoFileMatches counts each edit the gate admits that adds what the check
// looks for. Clipped, Replaced and failed or refused edits are not read.
func repoFileMatches(in *Input, gate Gate, f fileMatch) (Result, error) {
	var out Result
	read := f.changedLines
	switch {
	case f.present:
		return out, fmt.Errorf("repo_file_matches: a check reads edits, so it takes no present")
	case f.hit.Glob != "" || f.contains != nil:
		return out, fmt.Errorf("repo_file_matches: a check reads the edits its gate passes, so glob and contains go on applies_to")
	case f.scope == scopeChangedLines && len(f.any) == 0:
		return out, fmt.Errorf("repo_file_matches: scope %s needs any", scopeChangedLines)
	case f.scope == scopeAddedBlocks && f.blockMatches == nil:
		return out, fmt.Errorf("repo_file_matches: scope %s needs block_matches", scopeAddedBlocks)
	case f.scope == scopeAddedBlocks:
		read = f.addedBlocks
	}
	for i, t := range in.Turns {
		for _, c := range t.Calls {
			if c.Edit == nil || !c.Edit.Known || c.Edit.Replaced || !c.ran() || gate != nil && !gate(t, c) {
				continue
			}
			counted, fired, captured := read(in, i, c)
			if !counted {
				continue
			}
			// A file outside the project shows from ~, not from the user's name.
			shown := in.rel(t.SessionID, c.Edit.Path)
			if dir := in.projects[t.SessionID].dir; dir == "" || !fsutil.Inside(c.Edit.Path, dir) {
				shown = fsutil.Tilde(c.Edit.Path)
			}
			o := occurrenceOf(t, c)
			o.Detail = sessions.ClipPersonal(oneLine(shown+" "+captured), detailRunes)
			out.Counted = append(out.Counted, o)
			if fired {
				out.Occurrences = append(out.Occurrences, o)
			}
		}
	}
	return out, nil
}

// changedLines counts an edit that adds a line any pattern matches. It fires
// unless later edits took every copy of such a line out before an apply.
func (f fileMatch) changedLines(in *Input, at int, c Call) (counted, fired bool, _ string) {
	copies := map[string]int{}
	for _, l := range c.Edit.added() {
		if !f.excepted(l) && f.matchesAny(l.text) {
			copies[l.text]++
		}
	}
	return len(copies) > 0, !f.allGone(in, at, c, copies), ""
}

// addedBlocks counts an edit that adds a block block_matches names, and fires
// on one that lacks missing or holds any, unless fixed before an apply.
func (f fileMatch) addedBlocks(in *Input, at int, c Call) (counted, fired bool, detail string) {
	copies := map[string]int{}
	blocks := c.Edit.addedBlocks()
	// holders is how many of the edit's blocks hold each line.
	holders := map[string]int{}
	for _, b := range blocks {
		for _, s := range slices.Compact(slices.Sorted(slices.Values(b.lines))) {
			holders[s]++
		}
	}
	for _, b := range blocks {
		if !f.blockMatches.MatchString(b.header) || f.exceptIn != nil && f.exceptIn.MatchString(b.header) {
			continue
		}
		counted = true
		if f.missing != nil && !slices.ContainsFunc(b.lines, f.missing.MatchString) && !in.fixedLater(at, c, func(e *Edit) bool {
			// A later edit that shows no block is inside this one when the text
			// it replaces holds a line only this block has.
			old := counts(e.Old)
			inside := slices.ContainsFunc(b.lines, func(s string) bool { return old[s] > 0 && holders[s] == 1 && strings.Trim(s, "{}") != "" })
			return slices.ContainsFunc(e.added(), func(l line) bool {
				return f.missing.MatchString(l.text) && (len(l.headers) == 0 && inside || slices.Contains(l.headers, b.header))
			})
		}) {
			fired = true
		}
		for _, l := range b.lines {
			if f.matchesAny(l) {
				copies[l]++
			}
		}
		if f.capture != nil && detail == "" {
			for _, l := range b.lines {
				if m := f.capture.FindStringSubmatch(l); len(m) > 1 {
					detail = m[1]
					break
				}
			}
		}
	}
	return counted, fired || !f.allGone(in, at, c, copies), detail
}

func (f fileMatch) matchesAny(t string) bool {
	return slices.ContainsFunc(f.any, func(re *regexp.Regexp) bool { return re.MatchString(t) })
}

// excepted reports a line inside a block except_in names, or one it names.
func (f fileMatch) excepted(l line) bool {
	if f.exceptIn == nil {
		return false
	}
	return f.exceptIn.MatchString(l.text) || slices.ContainsFunc(l.headers, f.exceptIn.MatchString)
}

// allGone reports whether later edits took every copy of each line out of
// the file before an apply. A copy changed into a line any still matches stays.
func (f fileMatch) allGone(in *Input, at int, c Call, copies map[string]int) bool {
	for text, n := range copies {
		if !in.fixedLater(at, c, func(e *Edit) bool {
			if after := e.left(text, n); after < n {
				still := 0
				for _, l := range e.added() {
					if !f.excepted(l) && f.matchesAny(l.text) {
						still++
					}
				}
				n = min(n, after+still)
			}
			return n <= 0
		}) {
			return false
		}
	}
	return true
}

// fixedLater reports a later edit to c's file, in its session, that ran and
// that fixed accepts, before an apply that was not refused.
func (in *Input) fixedLater(at int, c Call, fixed func(*Edit) bool) bool {
	session := in.Turns[at].SessionID
	path := in.rel(session, c.Edit.Path)
	for i := at; i < len(in.Turns) && in.Turns[i].SessionID == session; i++ {
		for _, after := range in.Turns[i].Calls {
			if i == at && after.Index <= c.Index {
				continue
			}
			if applied(after) && after.Ended != EndedRefused {
				return false
			}
			if after.ran() && after.Edit != nil && after.Edit.Known && in.rel(session, after.Edit.Path) == path && fixed(after.Edit) {
				return true
			}
		}
	}
	return false
}

// applied reports a shell call that runs terraform, tofu or terragrunt
// apply, wherever it comes in the command line.
func applied(c Call) bool {
	for _, argv := range tasks.ShellArgv(c.line) {
		if len(argv) == 0 || !slices.Contains(appliers, filepath.Base(argv[0])) {
			continue
		}
		for _, a := range argv[1:] {
			if a == "apply" {
				return true
			}
			if !strings.HasPrefix(a, "-") && a != "run" && a != "run-all" {
				break
			}
		}
	}
	return false
}

// rel is an edit's path as a glob reads it: relative to the session's
// project, or the whole path when it is outside.
func (in *Input) rel(session, path string) string {
	dir := in.projects[session].dir
	if dir != "" && filepath.IsAbs(path) && fsutil.Inside(path, dir) {
		r, _ := filepath.Rel(dir, path)
		return filepath.ToSlash(r)
	}
	return strings.TrimPrefix(filepath.ToSlash(path), "/")
}

// fileHits holds when one of the project's files matches the block's glob,
// and contains when it names one, as setup read them.
func fileHits(params map[string]any, s Scope) (bool, error) {
	hit := hitOf(params)
	if present, _ := params["present"].(bool); !present || hit.Glob == "" {
		return false, fmt.Errorf("repo_file_matches: a mechanism needs glob and present")
	}
	return fileMatch{hit: hit}.held(s.Project.Files), nil
}
