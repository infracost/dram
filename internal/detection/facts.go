package detection

import (
	"os"
	"path/filepath"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
)

// sessionFacts copies each session's facts into the run, one entry per
// session id, whether or not any finding names the session.
func sessionFacts(list []collected.Session) map[string]collected.SessionFacts {
	// Without a home, paths there fall back to their base name.
	home, _ := os.UserHomeDir()
	out := map[string]collected.SessionFacts{}
	for _, s := range list {
		if _, done := out[s.Meta.SessionID]; done || s.SessionFacts == nil {
			continue
		}
		f := collected.SessionFacts{Worktree: s.SessionFacts.Worktree}
		for _, file := range s.SessionFacts.InstructionFiles {
			file.Path = displayPath(file.Path, s.Meta.Cwd, home)
			f.InstructionFiles = append(f.InstructionFiles, file)
		}
		out[s.Meta.SessionID] = f
	}
	return out
}

// displayPath is path relative to the session's working directory, else
// under ~/ when it is in home, else its base name, redacted. A working
// directory above home is not used, so the account name stays out.
func displayPath(path, cwd, home string) string {
	if rel, ok := under(home, cwd); ok && rel != "." {
		cwd = ""
	}
	shown := filepath.Base(path)
	if rel, ok := under(path, cwd); ok {
		shown = rel
	} else if rel, ok := under(path, home); ok {
		shown = "~/" + rel
	}
	return sessions.RedactPersonal(filepath.ToSlash(shown))
}

func under(path, dir string) (string, bool) {
	if !filepath.IsAbs(dir) {
		return "", false
	}
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && filepath.IsLocal(rel)
}
