package checks

import (
	"slices"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/text"
)

// Blocks whose case is a session or a project, not a call.
const (
	blockCacheRebuilds    = "cache_rebuilds"
	blockIsolatedRun      = "isolated_run"
	blockInstructionsFile = "instructions_file"
	blockUnscopedAllow    = "unscoped_allow"
)

// DefaultMinRebuilds is how many avoidable rebuilds a session needs before
// cache_rebuilds fires on it.
const DefaultMinRebuilds = 3

// bypassMode is the permission mode that lets every call run unasked.
const bypassMode = "bypassPermissions"

// admitted are the sessions with a turn, and with a call the gate passes when
// there is a gate. A session with no turn in the window is not a case.
func (in *Input) admitted(gate Gate) map[string]bool {
	out := map[string]bool{}
	for _, t := range in.Turns {
		if out[t.SessionID] {
			continue
		}
		if gate == nil {
			out[t.SessionID] = true
			continue
		}
		for _, c := range t.Calls {
			if gate(t, c) {
				out[t.SessionID] = true
				break
			}
		}
	}
	return out
}

// sessionCheck counts each admitted session judge counts, and fires on those
// it fires on. The case cites the session.
func sessionCheck(in *Input, gate Gate, judge func(sessionFacts) (counted, fired bool, detail string)) Result {
	var out Result
	admitted := in.admitted(gate)
	for _, s := range in.sessions {
		if !admitted[s.id] {
			continue
		}
		counted, fired, detail := judge(s)
		if !counted {
			continue
		}
		o := Occurrence{SessionID: s.id, At: s.at, EvidenceID: s.id, Detail: detail, Unit: UnitSession}
		out.Counted = append(out.Counted, o)
		if fired {
			out.Occurrences = append(out.Occurrences, o)
		}
	}
	return out
}

// cacheRebuilds fires on a session with at least min_count idle or
// model-switch rebuilds. Other rebuilds, such as the provider evicting the
// cache, are not the person's to avoid.
func cacheRebuilds(in *Input, gate Gate, params map[string]any) Result {
	least := DefaultMinRebuilds
	if n := whole(params["min_count"]); n > 0 {
		least = n
	}
	return sessionCheck(in, gate, func(s sessionFacts) (bool, bool, string) {
		return s.measured, s.rebuilds >= least, text.Plural(s.rebuilds, "avoidable cache rebuild")
	})
}

// isolatedRun counts a session that ran with every permission bypassed, and
// fires when bypass was on while its directory was not a git worktree. It
// reads only what the history recorded, so a session with no worktree fact
// is not a case, and a worktree removed since still reads as one.
func isolatedRun(in *Input, gate Gate) Result {
	return sessionCheck(in, gate, func(s sessionFacts) (bool, bool, string) {
		switch {
		case !s.bypassJudged:
			return false, false, ""
		case s.bypassOutside:
			return true, true, bypassMode + " outside a worktree"
		}
		return true, false, bypassMode + " in a worktree"
	})
}

// instructionsFile fires on a project with no instructions file whose
// sessions' accounts have none either.
func instructionsFile(in *Input, gate Gate) Result {
	return projectCheck(in, gate, func(p collected.Config, accounts []collected.Config) (bool, string) {
		if p.Instructions || slices.ContainsFunc(accounts, func(a collected.Config) bool { return a.Instructions }) {
			return false, "has instructions"
		}
		return true, "has no instructions file"
	})
}

// unscopedAllow fires on a project where the project, or the account of one
// of its sessions, allows all of Bash.
func unscopedAllow(in *Input, gate Gate) Result {
	return projectCheck(in, gate, func(p collected.Config, accounts []collected.Config) (bool, string) {
		if p.UnscopedAllow {
			return true, "allows all of Bash"
		}
		if slices.ContainsFunc(accounts, func(a collected.Config) bool { return a.UnscopedAllow }) {
			return true, "runs under account settings that allow all of Bash"
		}
		return false, "scopes its allow rules"
	})
}

// projectCheck counts once each project setup read that an admitted session
// worked in, judged against setup as read now, never against past sessions.
// Without setup nothing is judged. The case cites the project directory, and
// its first session for the day.
func projectCheck(in *Input, gate Gate, judge func(project collected.Config, accounts []collected.Config) (fired bool, detail string)) Result {
	var out Result
	admitted := in.admitted(gate)
	type entry struct {
		p        project
		first    sessionFacts
		accounts []collected.Config
	}
	var order []string
	byDir := map[string]*entry{}
	for _, s := range in.sessions {
		p := in.projects[s.id]
		if !admitted[s.id] || !p.read {
			continue
		}
		e := byDir[p.dir]
		if e == nil {
			e = &entry{p: p, first: s}
			byDir[p.dir] = e
			order = append(order, p.dir)
		}
		e.accounts = append(e.accounts, p.account)
	}
	for _, dir := range order {
		e := byDir[dir]
		fired, detail := judge(e.p.config, e.accounts)
		// The directory shows from ~, redacted and clipped like a command line.
		shown := sessions.ClipPersonal(fsutil.Tilde(dir), detailRunes)
		o := Occurrence{SessionID: e.first.id, At: e.first.at, EvidenceID: shown, Detail: shown + " " + detail, Unit: UnitProject}
		out.Counted = append(out.Counted, o)
		if fired {
			out.Occurrences = append(out.Occurrences, o)
		}
	}
	return out
}
