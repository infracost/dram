package fsutil

import (
	"path"
	"strings"
)

// MatchGlob reports whether a relative slash path matches a glob: `**` is any
// number of directories, `{a,b}` either one, the rest path.Match per segment.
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

// maxGlobs is how many globs one glob's {a,b} groups may stand for. A glob
// past it is malformed and matches nothing, so a pack cannot stall a run.
const maxGlobs = 64

// expandBraces turns one glob with {a,b} groups into the globs it stands
// for, or nil past maxGlobs. Groups do not nest.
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
	alts, rests := strings.Split(glob[open+1:end], ","), expandBraces(glob[end+1:])
	if len(alts)*len(rests) > maxGlobs {
		return nil
	}
	for _, alt := range alts {
		for _, rest := range rests {
			out = append(out, glob[:open]+alt+rest)
		}
	}
	return out
}
