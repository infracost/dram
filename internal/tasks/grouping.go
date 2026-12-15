package tasks

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
)

const (
	SignalSession = "session"
	SignalBranch  = "branch"
	SignalPR      = "pr"
	SignalTicket  = "ticket"
	SignalPrompt  = "prompt"
	signalSingle  = "single"
)

var Signals = []string{SignalSession, SignalBranch, SignalPR, SignalTicket, SignalPrompt}

var SharedBranches = []string{"main", "master", "trunk", "default", "HEAD", "develop", "dev", "staging", "stage", "release", "release/*", "prod", "production", "integration"}

const (
	BranchGap               = 3 * 24 * time.Hour
	BarePRGap               = 14 * 24 * time.Hour
	PromptGap               = 2 * time.Hour
	promptSpan              = 8 * time.Hour
	promptSimilarityPercent = 60
	promptMinWords          = 3
)

type session struct {
	SessionID       string
	SourceSessionID string
	ParentID        string
	Repo            string
	RepoAnchor      string
	RepoName        string
	Origin          string
	Branches        []string
	DefaultBranch   string
	Start, End      time.Time
	Prompts         []string
	Unattended      bool
	Refs            []ref
}

type member struct {
	Index int
	Via   string
}

type grouping struct {
	ID      string
	Signal  string
	Key     string
	Members []member
}

var (
	promptWord  = regexp.MustCompile(`[a-z#]{3,}`)
	promptDigit = regexp.MustCompile(`\d+`)
)

func shared(branch, repoDefault string) bool {
	return branch == "" || branch == repoDefault || slices.Contains(SharedBranches, branch) || strings.HasPrefix(branch, "release/")
}

func workBranch(s session) string {
	for _, b := range s.Branches {
		if !shared(b, s.DefaultBranch) {
			return b
		}
	}
	return ""
}

// trackerKey is the tracker part of a ticket's link key, such as
// linear.app/acme or a Jira host, or empty unless the person gave its URL.
// Task ids hash it, so changing its form changes the ids.
func trackerKey(r ref) string {
	switch {
	case r.Scope == "" || !r.byURL:
		return ""
	case r.Tracker == trackerLinear:
		return "linear.app/" + r.Scope
	default:
		return r.Scope
	}
}

type ticketIndex struct {
	from     map[string]map[string]bool
	trackers map[string]map[string]bool
}

// indexTickets records, per ticket prefix, the shapes the person named it in
// and the trackers its URLs name.
func indexTickets(in []session) ticketIndex {
	ix := ticketIndex{from: map[string]map[string]bool{}, trackers: map[string]map[string]bool{}}
	for _, s := range in {
		for _, r := range s.Refs {
			if r.Type != refTicket {
				continue
			}
			prefix := ticketPrefix(r.ID)
			if ix.from[prefix] == nil {
				ix.from[prefix], ix.trackers[prefix] = map[string]bool{}, map[string]bool{}
			}
			from := ix.from[prefix]
			from["url"], from["bare"], from["branch"] = from["url"] || r.byURL, from["bare"] || r.byBare, from["branch"] || slices.Contains(r.From, fromBranch)
			if t := trackerKey(r); t != "" {
				ix.trackers[prefix][t] = true
			}
		}
	}
	return ix
}

// key is a ticket's link key, or empty for a bare or branch key whose prefix
// no other shape backs. This keeps look-alikes out.
func (ix ticketIndex) key(r ref) string {
	prefix := ticketPrefix(r.ID)
	from := ix.from[prefix]
	bare := r.byBare && (from["url"] || from["branch"])
	branch := slices.Contains(r.From, fromBranch) && (from["url"] || from["bare"])
	if !r.byURL && !bare && !branch {
		return ""
	}
	tracker := trackerKey(r)
	if tracker == "" && len(ix.trackers[prefix]) == 1 {
		for t := range ix.trackers[prefix] {
			tracker = t
		}
	}
	if tracker == "" {
		return r.ID
	}
	return tracker + "/" + r.ID
}

// ticketKey picks the ticket a session is about: the corroborated ticket the
// person named most, counting only prompts and the branch. A tie names none.
func (ix ticketIndex) ticketKey(s session) string {
	weights := map[string]int{}
	for _, r := range s.Refs {
		if r.Type != refTicket {
			continue
		}
		if k := ix.key(r); k != "" {
			weights[k] += r.person
		}
	}
	best, top, tied := "", 0, false
	for k, w := range weights {
		switch {
		case w > top:
			best, top, tied = k, w, false
		case w == top:
			tied = true
		}
	}
	if tied {
		return ""
	}
	return best
}

type prRef struct {
	number string
	url    bool
}

// prRefOf finds the one PR a session is about, from those the person named
// or the session created. Naming two PRs names neither. A PR links as a URL
// only when the person gave its URL or the session created it.
func prRefOf(s session) (prRef, bool) {
	seen := map[string]bool{}
	ref := prRef{}
	for _, r := range s.Refs {
		if r.Type != refPR || r.Role != roleCreated && !slices.Contains(r.From, fromPrompt) {
			continue
		}
		if r.Scope == "" {
			own := cmp.Or(s.Origin, "\x00"+s.Repo)
			seen[own+"#"+r.ID] = true
			ref.number = cmp.Or(ref.number, r.ID)
			continue
		}
		seen[r.repo+"#"+r.ID] = true
		if s.Origin != "" && r.repo == s.Origin {
			ref.number, ref.url = r.ID, ref.url || r.byURL || r.Role == roleCreated
		}
	}
	return ref, len(seen) == 1 && ref.number != ""
}

func promptWords(text string) []string {
	text = promptDigit.ReplaceAllString(strings.ToLower(text), "#")
	return Unique(promptWord.FindAllString(text, -1))
}

func similarPrompts(a, b []string) bool {
	if len(a) < promptMinWords || len(b) < promptMinWords {
		return false
	}
	shared := 0
	for _, w := range a {
		if _, found := slices.BinarySearch(b, w); found {
			shared++
		}
	}
	return shared*100 >= promptSimilarityPercent*(len(a)+len(b)-shared)
}

func firstPrompt(s session) string {
	if len(s.Prompts) == 0 {
		return ""
	}
	return s.Prompts[0]
}

func anchorRepo(s session) string {
	if s.RepoAnchor != "" {
		return s.RepoAnchor
	}
	return s.Repo
}

type edge struct {
	signal      int
	key, anchor string
	label       string
	a, b        int
}

func signalRank(name string) int { return slices.Index(Signals, name) }

type link struct {
	signal, key, anchor, label string
	url                        bool
}

func group(in []session) []grouping {
	order := make([]int, len(in))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		a, b := in[i], in[j]
		return cmp.Or(a.Start.Compare(b.Start), cmp.Compare(a.SessionID, b.SessionID))
	})
	f := &forest{parent: make([]int, len(in)), strong: make([]bool, len(in)), start: make([]time.Time, len(in)), end: make([]time.Time, len(in)), via: make([]int, len(in))}
	for i, s := range in {
		f.parent[i], f.start[i], f.end[i], f.via[i] = i, s.Start, s.End, len(Signals)
	}
	for _, e := range signalEdges(in, order) {
		if f.find(e.a) != f.find(e.b) {
			f.join(e)
		}
	}
	f.joinSimilarPrompts(in, order)
	return f.groups(in, order)
}

// signalEdges joins each session to the previous one in its repository that
// names the same signal key, within BranchGap or BarePRGap where they apply.
func signalEdges(in []session, order []int) []edge {
	tickets := indexTickets(in)
	chains := map[[2]string][]link{}
	members := map[[2]string][]int{}
	add := func(i int, l link) {
		k := [2]string{l.signal, l.key}
		chains[k], members[k] = append(chains[k], l), append(members[k], i)
	}
	for _, i := range order {
		s := in[i]
		if s.SourceSessionID != "" {
			add(i, link{signal: SignalSession, key: s.SourceSessionID, anchor: s.SourceSessionID})
		}
		if s.ParentID != "" && s.ParentID != s.SourceSessionID {
			add(i, link{signal: SignalSession, key: s.ParentID, anchor: s.ParentID})
		}
		if b := workBranch(s); b != "" && s.Repo != "" {
			add(i, link{signal: SignalBranch, key: s.Repo + "\x00" + b, anchor: anchorRepo(s) + "\x00" + b, label: b})
		}
		if ref, ok := prRefOf(s); ok && s.Repo != "" {
			add(i, link{signal: SignalPR, key: s.Repo + "#" + ref.number, anchor: anchorRepo(s) + "#" + ref.number, label: s.RepoName + "#" + ref.number, url: ref.url})
		}
		if k := tickets.ticketKey(s); k != "" && s.Repo != "" {
			add(i, link{signal: SignalTicket, key: s.Repo + "\x00" + k, anchor: anchorRepo(s) + "\x00" + k, label: k[strings.LastIndex(k, "/")+1:]})
		}
	}
	edges := make([]edge, 0, len(in))
	for k, chain := range members {
		run := chain[0]
		for n := 1; n < len(chain); n++ {
			a, b := in[chain[n-1]], in[chain[n]]
			if a.Repo != b.Repo {
				continue
			}
			gap := b.Start.Sub(a.End)
			la, lb := chains[k][n-1], chains[k][n]
			switch k[0] {
			case SignalBranch:
				if gap > BranchGap {
					run = chain[n]
					continue
				}
			case SignalPR:
				if (!la.url || !lb.url) && gap > BarePRGap {
					continue
				}
			}
			anchor := la.anchor
			if k[0] == SignalBranch {
				anchor += "\x00" + in[run].SessionID
			}
			edges = append(edges, edge{signalRank(k[0]), k[1], anchor, la.label, chain[n-1], chain[n]})
		}
	}
	slices.SortFunc(edges, func(x, y edge) int {
		return cmp.Or(cmp.Compare(x.signal, y.signal), cmp.Compare(x.key, y.key), cmp.Compare(in[x.a].SessionID, in[y.a].SessionID), cmp.Compare(in[x.b].SessionID, in[y.b].SessionID))
	})
	return edges
}

// forest is a union-find over sessions, one tree per task. strong, start and
// end are per root; via is the strongest signal that joined each session.
type forest struct {
	parent     []int
	strong     []bool
	start, end []time.Time
	via        []int
	used       []edge
}

func (f *forest) find(i int) int {
	for f.parent[i] != i {
		f.parent[i] = f.parent[f.parent[i]]
		i = f.parent[i]
	}
	return i
}

func (f *forest) join(e edge) {
	ra, rb := f.find(e.a), f.find(e.b)
	f.parent[rb] = ra
	f.strong[ra] = f.strong[ra] || f.strong[rb] || e.signal < signalRank(SignalPrompt)
	f.start[ra], f.end[ra] = minTime(f.start[ra], f.start[rb]), maxTime(f.end[ra], f.end[rb])
	f.via[e.a], f.via[e.b] = min(f.via[e.a], e.signal), min(f.via[e.b], e.signal)
	f.used = append(f.used, e)
}

// joinSimilarPrompts joins an attended session to the previous one in its
// repository when it started within PromptGap with a similar opening prompt,
// never joining two strong tasks or making a weak one span past promptSpan.
func (f *forest) joinSimilarPrompts(in []session, order []int) {
	words := make([][]string, len(in))
	for i, s := range in {
		words[i] = promptWords(firstPrompt(s))
	}
	previous := map[string]int{}
	for _, j := range order {
		b := in[j]
		if b.Repo == "" || b.Unattended {
			continue
		}
		i, ok := previous[b.Repo]
		previous[b.Repo] = j
		if !ok {
			continue
		}
		gap := b.Start.Sub(in[i].End)
		if gap < 0 || gap > PromptGap || !similarPrompts(words[i], words[j]) {
			continue
		}
		ra, rb := f.find(i), f.find(j)
		if ra == rb || f.strong[ra] && f.strong[rb] {
			continue
		}
		if !f.strong[ra] && !f.strong[rb] && maxTime(f.end[ra], f.end[rb]).Sub(minTime(f.start[ra], f.start[rb])) > promptSpan {
			continue
		}
		f.join(edge{signalRank(SignalPrompt), "", "", "", i, j})
	}
}

func (f *forest) groups(in []session, order []int) []grouping {
	spans := map[int][]edge{}
	for _, e := range f.used {
		spans[f.find(e.a)] = append(spans[f.find(e.a)], e)
	}
	roots := map[int][]int{}
	for _, i := range order {
		roots[f.find(i)] = append(roots[f.find(i)], i)
	}
	groups := []grouping{}
	anchors := map[string]int{}
	for _, i := range order {
		root := f.find(i)
		members, ok := roots[root]
		if !ok {
			continue
		}
		delete(roots, root)
		g := grouping{Signal: signalSingle}
		best, anchor, label := len(Signals), "", ""
		for _, e := range spans[root] {
			if e.signal < best || e.signal == best && e.anchor < anchor {
				best, anchor, label = e.signal, e.anchor, e.label
			}
		}
		if best < len(Signals) {
			g.Signal, g.Key = Signals[best], label
		}
		anchor = cmp.Or(anchor, "stream\x00"+in[members[0]].SessionID)
		g.ID = g.Signal + "\x00" + anchor
		for _, m := range members {
			name := signalSingle
			if f.via[m] < len(Signals) {
				name = Signals[f.via[m]]
			}
			g.Members = append(g.Members, member{Index: m, Via: name})
		}
		anchors[g.ID]++
		groups = append(groups, g)
	}
	for i := range groups {
		key := groups[i].ID
		if anchors[key] > 1 {
			key += "\x00" + in[groups[i].Members[0].Index].SessionID
		}
		groups[i].ID = "task-" + collected.Hash([]byte(key))[:12]
	}
	return groups
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
