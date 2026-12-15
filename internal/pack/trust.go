package pack

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/infracost/dram/internal/config"
)

// Kind is how a pack's files reached this machine: a property of the route
// they took, not of how the source is spelled.
type Kind string

const (
	KindBuiltin   Kind = "builtin"
	KindInstalled Kind = "installed"
	KindPinned    Kind = "pinned"
	KindLocal     Kind = "local"
)

// Trust is what a pack is allowed to be, decided by where its files came
// from. Nothing here involves a signature.
type Trust string

const (
	TrustBuiltin    Trust = "builtin"
	TrustAllowed    Trust = "allowed"
	TrustUnverified Trust = "unverified"
)

// Source is one pack to load and where its files came from. Repo is empty
// for a built-in pack and for a directory the person named; Ref is what the
// files were taken at, empty for the default branch.
type Source struct {
	ID   string
	Dir  string
	Repo string
	Ref  string
	Kind Kind
}

// Origin is where a loaded pack's files came from, as the report and the
// pack commands show it.
type Origin struct {
	Repo string `json:"repo,omitempty"`
	Kind Kind   `json:"kind"`
}

// Working reports a directory the person named on the command line, as opposed
// to a pack installed from a registry added as a path, which is also local.
func (o Origin) Working() bool { return o.Kind == KindLocal && o.Repo == "" }

// Policy is what a load checks each source against: what an administrator
// added, what this person opted in to, and whether added packs are blocked.
type Policy struct {
	// Allow extends builtinAllow. Only an administrator can write it.
	Allow []string
	// OptedIn is packs.allow_unverified: entries of "repo" or "repo@id".
	OptedIn []string
	// BlockAdded skips every pack not built into this CLI, beating both
	// Allow and OptedIn.
	BlockAdded bool
	// BlockedBy is the managed file that set BlockAdded, named in the reason.
	BlockedBy string
}

// PolicyFrom builds the policy a load checks against. The opt-in comes from
// saved settings; the block and the extra allow-list come from an admin.
func PolicyFrom(s *config.Settings, m config.Managed) Policy {
	p := Policy{Allow: m.Packs.Allow, BlockAdded: m.Packs.BlockAdded, BlockedBy: m.Path}
	if s != nil {
		p.OptedIn = s.Packs.AllowUnverified
	}
	return p
}

// builtinAllow are the repository identities whose packs load without an
// opt-in. A managed file may extend it but not shorten it.
var builtinAllow = []string{"github.com/infracost/*"}

// commitRef is a ref written as a commit id, full or short. GitHub serves a
// fork's commits through the parent repository, so one proves no review.
var commitRef = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// Scope is the pack id prefix reserved for packs we ship. An unverified pack
// claiming it is refused, which closes takeovers and look-alikes alike.
const Scope = "infracost/"

// TrustOf is what a source is trusted as, before any opt-in. An opt-in lets
// an unverified pack load; it does not make it allowed, so it stays labelled.
func (p Policy) TrustOf(s Source) Trust {
	switch {
	case s.Kind == KindBuiltin:
		return TrustBuiltin
	case s.Kind == KindLocal:
		// As trustworthy as the person who typed the path.
		return TrustAllowed
	case p.listed(s.Repo) && !commitRef.MatchString(s.Ref):
		return TrustAllowed
	default:
		return TrustUnverified
	}
}

// Admit reports why a source will not load, or nil when it may. The reason
// names a command that would help, and names none when nothing would.
func (p Policy) Admit(s Source) error {
	if s.Kind == KindBuiltin {
		return nil
	}
	if p.BlockAdded {
		return fmt.Errorf("added packs are blocked by managed settings (%s)", p.BlockedBy)
	}
	if p.TrustOf(s) == TrustAllowed {
		return nil
	}
	// A listed repo that is not allowed was taken at a commit id.
	commit := fmt.Sprintf("%s is taken from %s at commit %s, which a fork can push without review; pin a branch or tag", s.ID, s.Repo, s.Ref)
	if inScope(s.ID) {
		if p.listed(s.Repo) {
			return fmt.Errorf("%s instead", commit)
		}
		return fmt.Errorf("%s is reserved for packs we ship, so %s cannot use it; the pack needs its own id", Scope, s.ID)
	}
	if p.optedIn(s) {
		return nil
	}
	if p.listed(s.Repo) {
		return fmt.Errorf("%s, or %s pack trust %s opts in to it", commit, config.CommandName, s.ID)
	}
	return fmt.Errorf("%s is not an allowed source; %s pack trust %s opts in to it", source(s), config.CommandName, s.ID)
}

// optedIn reports whether packs.allow_unverified covers this source: a bare
// repo covers every pack it ships, repo@id covers one.
func (p Policy) optedIn(s Source) bool {
	if s.Repo == "" {
		return false
	}
	for _, e := range p.OptedIn {
		repo, id, scoped := strings.Cut(e, "@")
		if repo != s.Repo {
			continue
		}
		if !scoped || id == s.ID {
			return true
		}
	}
	return false
}

// listed reports whether a repository is on the allow-list.
func (p Policy) listed(repo string) bool {
	return matchesAny(builtinAllow, repo) || matchesAny(p.Allow, repo)
}

// inScope reports whether an id claims the scope reserved for our packs.
func inScope(id string) bool { return strings.HasPrefix(id, Scope) }

// matchesAny matches a path segment at a time, so github.com/infracost/*
// does not reach github.com/infracost-evil/x.
func matchesAny(patterns []string, repo string) bool {
	if repo == "" {
		return false
	}
	for _, pat := range patterns {
		if ok, err := path.Match(pat, repo); err == nil && ok {
			return true
		}
	}
	return false
}

// source is how a source is named in a reason: its repository, or its
// directory when there is none.
func source(s Source) string {
	if s.Repo != "" {
		return s.Repo
	}
	return s.Dir
}

// name is how a left-out pack is named: its id and the repo it came from, or
// the directory of a local pack, which has no repo.
func (s Source) name() string {
	if s.Repo == "" || s.ID == "" {
		return source(s)
	}
	return s.ID + " (" + s.Repo + ")"
}
