package fsutil

import "strings"

// Comments finds the whole-line comments in one file read line by line:
// HCL, YAML and JSONC #, // and /* */ comments.
type Comments struct{ open bool }

// Skip reports whether a line, without its indentation, is a comment, and
// notes a /* */ block the line opens or closes.
func (c *Comments) Skip(t string) bool {
	if c.open {
		c.open = !strings.Contains(t, "*/")
		return true
	}
	if rest, ok := strings.CutPrefix(t, "/*"); ok {
		c.open = !strings.Contains(rest, "*/")
		return true
	}
	return strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//")
}
