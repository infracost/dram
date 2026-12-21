package checks

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/tasks"
)

// Edit is what one file-editing call wrote. A whole-file write's Old is what
// the session last wrote to the file, when that is known.
type Edit struct {
	Path string
	// Known is false when the payload was clipped, so only Path is.
	Known bool
	// Whole is true when the call wrote the whole file.
	Whole bool
	// Replaced is a whole-file write that may be over a file whose earlier
	// text the session does not hold, so what it added is not known.
	Replaced bool
	// All is Claude's replace_all: every copy of Old becomes New.
	All      bool
	Old, New string
}

// line is one line an edit added, with the headers of the blocks around it
// in the edit's new text, outermost first.
type line struct {
	text    string
	headers []string
}

// block is one top-level block an edit's new text holds. closed is whether
// its closing brace is in that text, so the whole block is.
type block struct {
	header string
	lines  []string
	closed bool
}

var (
	clippedPath = regexp.MustCompile(`"(?:file_path|path)"\s*:\s*("(?:[^"\\]|\\.)*")`)
	clippedEdit = regexp.MustCompile(`"(?:old_string|new_string|old_str|new_str|content|file_text|edits)"\s*:`)
	// editTools are the file-editing tools. A named one matches any of them,
	// so a pack's Edit also means Write, MultiEdit and Copilot's create.
	editTools = map[string]bool{"edit": true, "multiedit": true, "write": true, "create": true}
	// readTools are the file-reading tools: Claude's Read and Copilot's view.
	readTools = map[string]bool{"read": true, "view": true}
	// heredoc is a line that starts an HCL heredoc, and its end marker.
	heredoc = regexp.MustCompile(`<<-?\s*"?([A-Za-z_][A-Za-z0-9_]*)"?$`)
)

// created is what Claude's Write result says when the file was not there
// before. Copilot's create fails on a file that is there.
const created = "File created successfully"

// editOf reads a call from an edit tool as a file edit, else nil. A clipped
// payload keeps only its path; a Claude Write is Replaced until proven new.
func editOf(call string) *Edit {
	name, args, _ := strings.Cut(strings.TrimSpace(call), " ")
	if !editTools[strings.ToLower(name)] {
		return nil
	}
	var p map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &p); err != nil {
		m := clippedPath.FindStringSubmatch(args)
		var path string
		if m == nil || !clippedEdit.MatchString(args) || json.Unmarshal([]byte(m[1]), &path) != nil || path == "" {
			return nil
		}
		return &Edit{Path: path}
	}
	e := &Edit{Path: str(p, "file_path", "path"), Known: true}
	if e.Path == "" {
		return nil
	}
	var multi []struct {
		Old string `json:"old_string"`
		New string `json:"new_string"`
	}
	switch {
	case has(p, "new_string", "new_str"):
		e.Old, e.New = str(p, "old_string", "old_str"), str(p, "new_string", "new_str")
		_ = json.Unmarshal(p["replace_all"], &e.All)
	case has(p, "content", "file_text"):
		e.New, e.Whole = str(p, "content", "file_text"), true
		e.Replaced = !strings.EqualFold(name, "create")
	case has(p, "edits") && json.Unmarshal(p["edits"], &multi) == nil:
		olds, news := make([]string, 0, len(multi)), make([]string, 0, len(multi))
		for _, one := range multi {
			olds, news = append(olds, one.Old), append(news, one.New)
		}
		e.Old, e.New = strings.Join(olds, "\n"), strings.Join(news, "\n")
	default:
		return nil
	}
	return e
}

// baseline gives a whole-file write the file text the session's edits so far
// make known, in written by path, so it is not compared with an empty file.
func baseline(written map[string]string, e *Edit) {
	prev, ok := written[e.Path]
	switch {
	case !e.Known:
		delete(written, e.Path)
	case e.Whole:
		if ok {
			e.Old, e.Replaced = prev, false
		}
		written[e.Path] = e.New
	case ok && e.Old != "" && strings.Contains(prev, e.Old) && e.All:
		written[e.Path] = strings.ReplaceAll(prev, e.Old, e.New)
	case ok && e.Old != "" && strings.Contains(prev, e.Old):
		written[e.Path] = strings.Replace(prev, e.Old, e.New, 1)
	default:
		delete(written, e.Path)
	}
}

func str(p map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		var s string
		if raw, ok := p[k]; ok && json.Unmarshal(raw, &s) == nil {
			return s
		}
	}
	return ""
}

func has(p map[string]json.RawMessage, keys ...string) bool {
	for _, k := range keys {
		if _, ok := p[k]; ok {
			return true
		}
	}
	return false
}

// added is the non-blank code lines in New that Old does not have, each with
// the blocks around it.
func (e *Edit) added() []line {
	left := counts(e.Old)
	var out []line
	walk(e.New, func(t string, headers []string) {
		if t == "" {
			return
		}
		if left[t] > 0 {
			left[t]--
			return
		}
		out = append(out, line{text: t, headers: headers})
	})
	return out
}

// left is how many of n copies of a line the file keeps after the edit. Old
// is unique in the file unless All, so an Old inside the line changes one copy.
func (e *Edit) left(text string, n int) int {
	if e.Whole && e.Old == "" {
		return min(n, counts(e.New)[text])
	}
	changed := 0
	if gone := counts(e.Old)[text] - counts(e.New)[text]; gone > 0 {
		changed = gone
	} else if old := strings.TrimSpace(e.Old); old != "" && !strings.Contains(old, "\n") && strings.Contains(text, old) {
		var c fsutil.Comments
		if c.Code(strings.Replace(text, old, strings.TrimSpace(e.New), 1)) != text {
			changed = 1
		}
	}
	if changed > 0 && e.All {
		return 0
	}
	return n - changed
}

// addedBlocks is the closed top-level blocks in New whose header Old lacks. A
// one-line block is its own header, with the text in its braces as its body.
func (e *Edit) addedBlocks() []block {
	old := counts(e.Old)
	var out []block
	// fresh is whether the open top-level block is one the edit adds.
	fresh := false
	walk(e.New, func(t string, headers []string) {
		switch {
		case t == "":
		case len(headers) == 0 && braces(t) > 0:
			fresh = old[t] == 0
			if fresh {
				out = append(out, block{header: t})
			}
		case len(headers) == 0 && strings.HasSuffix(t, "}") && strings.Contains(t, "{"):
			fresh = false
			if old[t] == 0 {
				_, body, _ := strings.Cut(strings.TrimSuffix(t, "}"), "{")
				b := block{header: t, closed: true}
				if body = strings.TrimSpace(body); body != "" {
					b.lines = []string{body}
				}
				out = append(out, b)
			}
		case len(headers) > 0 && fresh:
			last := &out[len(out)-1]
			last.lines = append(last.lines, t)
			last.closed = len(headers)+braces(t) <= 0
		}
	})
	// A block with no closing brace in New, such as a renamed header, is not
	// all there, so what it lacks is not known.
	return slices.DeleteFunc(out, func(b block) bool { return !b.closed })
}

// counts is how many times each line of text is there, read as walk reads
// it.
func counts(text string) map[string]int {
	out := map[string]int{}
	walk(text, func(t string, _ []string) {
		if t != "" {
			out[t]++
		}
	})
	return out
}

// walk calls fn with each line's code ("" for a comment) and the headers of
// the blocks open around it. A heredoc's body is passed as written and opens no block.
func walk(text string, fn func(text string, headers []string)) {
	var open []string
	var comments fsutil.Comments
	end := ""
	for l := range strings.SplitSeq(text, "\n") {
		if end != "" {
			t := strings.TrimSpace(l)
			if t == end {
				end = ""
			}
			fn(t, open)
			continue
		}
		t := comments.Code(l)
		fn(t, open)
		if m := heredoc.FindStringSubmatch(t); m != nil {
			end = m[1]
		}
		depth := braces(t)
		for ; depth > 0; depth-- {
			open = append(open[:len(open):len(open)], t)
		}
		for ; depth < 0 && len(open) > 0; depth++ {
			open = open[:len(open)-1]
		}
	}
}

// braces is how many more blocks a line opens than it closes, outside
// quoted strings. t has no comments.
func braces(t string) int {
	n, quoted := 0, false
	for i := 0; i < len(t); i++ {
		switch c := t[i]; {
		case c == '\\' && quoted:
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{':
			n++
		case c == '}':
			n--
		}
	}
	return n
}

// pathOf is the file a non-shell call names: its file_path or path, read from
// a clipped payload too. A shell call names none. A Windows path reads with
// / separators, so a pack's path regex matches it.
func pathOf(call string) string {
	name, args, _ := strings.Cut(strings.TrimSpace(call), " ")
	if tasks.ShellTool(name) {
		return ""
	}
	var path string
	var p map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &p) == nil {
		path = str(p, "file_path", "path", "filePath")
	} else if m := clippedPath.FindStringSubmatch(args); m == nil || json.Unmarshal([]byte(m[1]), &path) != nil {
		path = ""
	}
	return strings.ReplaceAll(path, `\`, "/")
}
