package fsutil

import "strings"

// Comments finds the whole-line comments in one file read line by line:
// HCL, YAML and JSONC #, // and /* */ comments.
type Comments struct{ open bool }

// Skip reports whether a line, without its indentation, is a comment, and
// notes a /* */ block the line opens or closes. A line with code after a
// closed /* */ is not a comment; Code reads it.
func (c *Comments) Skip(t string) bool {
	if c.open {
		c.open = !strings.Contains(t, "*/")
		return true
	}
	if rest, ok := strings.CutPrefix(t, "/*"); ok {
		_, after, closed := strings.Cut(rest, "*/")
		c.open = !closed
		return !closed || strings.TrimSpace(after) == ""
	}
	return strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//")
}

// Code is a line without its comments: a /* */ span, and a trailing #, //
// or unclosed /* comment. Text in double quotes is kept.
func Code(t string) string {
	var b strings.Builder
	quoted := false
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c == '\\' && quoted && i+1 < len(t):
			b.WriteByte(c)
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '#' || c == '/' && i+1 < len(t) && t[i+1] == '/':
			return strings.TrimSpace(b.String())
		case c == '/' && i+1 < len(t) && t[i+1] == '*':
			end := strings.Index(t[i+2:], "*/")
			if end < 0 {
				return strings.TrimSpace(b.String())
			}
			i += end + 3
			continue
		}
		b.WriteByte(t[i])
	}
	return strings.TrimSpace(b.String())
}
