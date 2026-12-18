package fsutil

import (
	"path"
	"strings"
)

// MatchGlob reports whether a slash-separated relative path matches a glob.
// `**` matches zero or more directories, `{a,b}` either alternative, and the
// rest is path.Match within one segment. A malformed glob matches nothing.
func MatchGlob(glob, rel string) bool {
	parts := strings.Split(strings.TrimPrefix(rel, "/"), "/")
	for _, one := range expandBraces(glob) {
		if matchSegments(strings.Split(one, "/"), parts) {
			return true
		}
	}
	return false
}

func matchSegments(glob, parts []string) bool {
	if len(glob) == 0 {
		return len(parts) == 0
	}
	if glob[0] == "**" {
		for i := 0; i <= len(parts); i++ {
			if matchSegments(glob[1:], parts[i:]) {
				return true
			}
		}
		return false
	}
	if len(parts) == 0 {
		return false
	}
	ok, err := path.Match(glob[0], parts[0])
	return err == nil && ok && matchSegments(glob[1:], parts[1:])
}

// expandBraces turns one glob with {a,b} groups into the globs it stands
// for. Groups do not nest.
func expandBraces(glob string) []string {
	open := strings.IndexByte(glob, '{')
	if open < 0 {
		return []string{glob}
	}
	end := strings.IndexByte(glob[open:], '}')
	if end < 0 {
		return []string{glob}
	}
	end += open
	var out []string
	for _, alt := range strings.Split(glob[open+1:end], ",") {
		for _, rest := range expandBraces(glob[end+1:]) {
			out = append(out, glob[:open]+alt+rest)
		}
	}
	return out
}
