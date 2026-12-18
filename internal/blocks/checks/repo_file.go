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
)

// fileMatch is a repo_file_matches block's parameters. Every regex runs over
// one line at a time, without its indentation.
type fileMatch struct {
	glob string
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

// applies is a command that applies infrastructure code. A line taken out
// after one was applied with the line still in it.
var applies = regexp.MustCompile(`\b(terraform|tofu|terragrunt)\b.*\bapply\b`)

func fileMatchOf(params map[string]any) (fileMatch, error) {
	f := fileMatch{scope: scopeChangedLines, hit: hitOf(params)}
	f.glob = f.hit.Glob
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

// gateOf is the calls a repo_file_matches gate admits. With present, every
// call in a session whose project has a matching file. Otherwise, an edit to
// a matching file, and every other call in a session that made one.
func (f fileMatch) gateOf(in *Input) (Gate, error) {
	if f.glob == "" {
		return nil, fmt.Errorf("repo_file_matches: a gate needs glob")
	}
	if f.present {
		return func(t Turn, _ Call) bool { return slices.Contains(in.projects[t.SessionID].config.Files, f.hit) }, nil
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

// admits reports an edit to a file the glob matches, which adds a line
// contains matches when the gate names one.
func (f fileMatch) admits(in *Input, t Turn, c Call) bool {
	if c.Edit == nil || !fsutil.MatchGlob(f.glob, in.rel(t.SessionID, c.Edit.Path)) {
		return false
	}
	if f.contains == nil {
		return true
	}
	return c.Edit.Known && slices.ContainsFunc(c.Edit.added(), func(l line) bool { return f.contains.MatchString(l.text) })
}

// repoFileMatches counts each edit the gate admits that adds what the check
// looks for. A clipped edit is not read, so it is not counted.
func repoFileMatches(in *Input, gate Gate, f fileMatch) (Result, error) {
	var out Result
	read := f.changedLines
	switch {
	case f.present:
		return out, fmt.Errorf("repo_file_matches: a check reads edits, so it takes no present")
	case f.scope == scopeChangedLines && len(f.any) == 0:
		return out, fmt.Errorf("repo_file_matches: scope %s needs any", scopeChangedLines)
	case f.scope == scopeAddedBlocks && f.blockMatches == nil:
		return out, fmt.Errorf("repo_file_matches: scope %s needs block_matches", scopeAddedBlocks)
	case f.scope == scopeAddedBlocks:
		read = f.addedBlocks
	}
	for i, t := range in.Turns {
		for _, c := range t.Calls {
			if c.Edit == nil || !c.Edit.Known || gate != nil && !gate(t, c) {
				continue
			}
			rel := in.rel(t.SessionID, c.Edit.Path)
			if f.glob != "" && !fsutil.MatchGlob(f.glob, rel) {
				continue
			}
			counted, fired, captured := read(in, i, c)
			if !counted {
				continue
			}
			o := occurrenceOf(t, c)
			o.Detail = sessions.ClipPersonal(oneLine(rel+" "+captured), detailRunes)
			out.Counted = append(out.Counted, o)
			if fired {
				out.Occurrences = append(out.Occurrences, o)
			}
		}
	}
	return out, nil
}

// changedLines counts an edit that adds a line any pattern matches. It fires
// unless a later edit took every such line out before an apply.
func (f fileMatch) changedLines(in *Input, at int, c Call) (counted, fired bool, _ string) {
	for _, l := range c.Edit.added() {
		if f.excepted(l) || !f.matchesAny(l.text) {
			continue
		}
		counted = true
		if !in.fixedLater(at, c, func(e *Edit) bool { return e.removed(l.text) }) {
			fired = true
		}
	}
	return counted, fired, ""
}

// addedBlocks counts an edit that adds a block block_matches names. It fires
// when such a block has no line missing names, or has a line any names, and
// a later edit did not fix it before an apply. capture's first group, from
// the first block that has it, is the detail.
func (f fileMatch) addedBlocks(in *Input, at int, c Call) (counted, fired bool, detail string) {
	for _, b := range c.Edit.addedBlocks() {
		if !f.blockMatches.MatchString(b.header) || f.exceptIn != nil && f.exceptIn.MatchString(b.header) {
			continue
		}
		counted = true
		if f.missing != nil && !slices.ContainsFunc(b.lines, f.missing.MatchString) && !in.fixedLater(at, c, func(e *Edit) bool {
			// A later edit that does not show its block is taken to be inside this one.
			return slices.ContainsFunc(e.added(), func(l line) bool {
				return f.missing.MatchString(l.text) && (len(l.headers) == 0 || slices.Contains(l.headers, b.header))
			})
		}) {
			fired = true
		}
		for _, l := range b.lines {
			if f.matchesAny(l) && !in.fixedLater(at, c, func(e *Edit) bool { return e.removed(l) }) {
				fired = true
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
	return counted, fired, detail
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

// fixedLater reports whether an edit to the same file, after c in its
// session and before any apply, is one fixed accepts.
func (in *Input) fixedLater(at int, c Call, fixed func(*Edit) bool) bool {
	session := in.Turns[at].SessionID
	path := in.rel(session, c.Edit.Path)
	for i := at; i < len(in.Turns) && in.Turns[i].SessionID == session; i++ {
		for _, after := range in.Turns[i].Calls {
			if i == at && after.Index <= c.Index {
				continue
			}
			if applies.MatchString(after.Command) {
				return false
			}
			if after.Edit != nil && after.Edit.Known && in.rel(session, after.Edit.Path) == path && fixed(after.Edit) {
				return true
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
	return slices.Contains(s.Project.Files, hit), nil
}
