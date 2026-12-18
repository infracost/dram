package fsutil

import "strings"

// Comments reads one file line by line and drops its HCL, YAML and JSONC
// comments: #, // and /* */, which can span lines.
type Comments struct{ open bool }

// Code is a line without its indentation and comments, "" for a comment
// line. A marker starts a comment only at the start or after a space.
func (c *Comments) Code(t string) string {
	t = strings.TrimSpace(t)
	if c.open {
		_, after, closed := strings.Cut(t, "*/")
		if !closed {
			return ""
		}
		c.open, t = false, after
	}
	var b strings.Builder
	quoted := false
	for i := 0; i < len(t); i++ {
		ch := t[i]
		switch {
		case ch == '\\' && quoted && i+1 < len(t):
			b.WriteByte(ch)
			i++
		case ch == '"':
			quoted = !quoted
		case quoted:
		// A marker inside a word, as in arn:...:logs/* or https://, is not one.
		case i > 0 && t[i-1] != ' ' && t[i-1] != '\t':
		case ch == '#' || ch == '/' && i+1 < len(t) && t[i+1] == '/':
			return strings.TrimSpace(b.String())
		case ch == '/' && i+1 < len(t) && t[i+1] == '*':
			end := strings.Index(t[i+2:], "*/")
			if end < 0 {
				c.open = true
				return strings.TrimSpace(b.String())
			}
			i += end + 3
			continue
		}
		b.WriteByte(t[i])
	}
	return strings.TrimSpace(b.String())
}
