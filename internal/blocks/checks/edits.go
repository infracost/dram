package checks

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/infracost/dram/internal/fsutil"
)

// Edit is what one file-editing call wrote, read from the call's payload in
// the history. A Write or create call's Old is what the session last wrote
// to the file, when it is known.
type Edit struct {
	Path string
	// Known is false when the payload was clipped, so only Path is.
	Known bool
	// Whole is true when the call wrote the whole file.
	Whole    bool
	Old, New string
}

// line is one line an edit added, with the headers of the blocks around it
// in the edit's new text, outermost first.
type line struct {
	text    string
	headers []string
}

// block is one top-level block an edit's new text holds.
type block struct {
	header string
	lines  []string
}

var (
	clippedPath = regexp.MustCompile(`"(?:file_path|path)"\s*:\s*("(?:[^"\\]|\\.)*")`)
	clippedEdit = regexp.MustCompile(`"(?:old_string|new_string|old_str|new_str|content|file_text|edits)"\s*:`)
)

// editOf reads a call line as a file edit: Claude's Edit, MultiEdit and
// Write, and Copilot's edit and create. Any other call is nil. A payload cut
// short keeps its path when the path came before the cut.
func editOf(call string) *Edit {
	_, args, _ := strings.Cut(strings.TrimSpace(call), " ")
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
	case has(p, "content", "file_text"):
		e.New, e.Whole = str(p, "content", "file_text"), true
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

// baseline gives a whole-file write what the session last wrote to the file,
// so it is compared with that and not with an empty file. written is the
// file text the session's edits so far make known, by path.
func baseline(written map[string]string, e *Edit) {
	prev, ok := written[e.Path]
	switch {
	case !e.Known:
		delete(written, e.Path)
	case e.Whole:
		if ok {
			e.Old = prev
		}
		written[e.Path] = e.New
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

// added is the lines in New that Old does not have, compared without their
// indentation, each with the blocks around it. Blank lines and comments are
// left out.
func (e *Edit) added() []line {
	left := counts(e.Old)
	var out []line
	walk(e.New, func(text string, headers []string) {
		t := strings.TrimSpace(text)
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

// removed reports whether the edit takes out a line, compared without its
// indentation.
func (e *Edit) removed(text string) bool {
	return counts(e.Old)[text] > counts(e.New)[text]
}

// addedBlocks is the top-level blocks in New whose header line Old does not
// have: a new resource, not an edit inside one already there.
func (e *Edit) addedBlocks() []block {
	old := counts(e.Old)
	var out []block
	walk(e.New, func(text string, headers []string) {
		t := strings.TrimSpace(text)
		switch {
		case t == "":
		case len(headers) == 0 && braces(t) > 0:
			if old[t] == 0 {
				out = append(out, block{header: t})
			} else {
				out = append(out, block{})
			}
		case len(headers) > 0 && len(out) > 0 && out[len(out)-1].header != "":
			last := &out[len(out)-1]
			last.lines = append(last.lines, t)
		}
	})
	kept := out[:0]
	for _, b := range out {
		if b.header != "" {
			kept = append(kept, b)
		}
	}
	return kept
}

func counts(text string) map[string]int {
	out := map[string]int{}
	for l := range strings.SplitSeq(text, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			out[t]++
		}
	}
	return out
}

// walk calls fn with each line of text that is not a comment, and the
// headers of the blocks open around it. A line that opens a block is not
// inside it.
func walk(text string, fn func(text string, headers []string)) {
	var open []string
	var comments fsutil.Comments
	for l := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(l)
		if comments.Skip(t) {
			continue
		}
		fn(l, open)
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
// quoted strings and before a trailing comment.
func braces(t string) int {
	n, quoted := 0, false
	for i := 0; i < len(t); i++ {
		switch c := t[i]; {
		case c == '\\' && quoted:
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '#' || c == '/' && i+1 < len(t) && (t[i+1] == '/' || t[i+1] == '*'):
			return n
		case c == '{':
			n++
		case c == '}':
			n--
		}
	}
	return n
}
