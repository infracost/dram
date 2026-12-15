package tasks

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
	"golang.org/x/sync/errgroup"
)

// `git commit` prints "[branch sha] subject"; other SHAs in tool output (logs,
// diffs, blame) are not evidence that the session produced that commit.
var commitOutput = regexp.MustCompile(`(?m)^(?:RESULT: )?\[[^\]\s]+(?: \(root-commit\))? ([0-9a-f]{7,40})\]`)

const gitCommitGrace = 30 * time.Minute
const gitMaxCommits = 60
const gitMaxFiles = 20
const gitTimeout = 20 * time.Second

func gitPipe(ctx context.Context, input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	c := GitCommand(ctx, args...)
	c.Stdin = strings.NewReader(input)
	b, e := c.Output()
	return string(b), e
}
func gitLine(ctx context.Context, args ...string) string {
	out, _, e := RunGit(ctx, gitTimeout, args...)
	if e != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

type gitRepo struct {
	root, common, ref, refSHA, email string
	refTime                          time.Time
	err                              string
	patches                          map[string]string // patch-id -> default-branch commit
	patchesFrom                      time.Time
}

func openGitRepo(ctx context.Context, dir string, fetch bool) *gitRepo {
	out, _, e := RunGit(ctx, gitTimeout, "-C", dir, "rev-parse", "--show-toplevel")
	root := strings.TrimSpace(out)
	if e != nil || root == "" {
		return nil
	}
	r := &gitRepo{root: root, common: root}
	if common := gitLine(ctx, "-C", root, "rev-parse", "--path-format=absolute", "--git-common-dir"); common != "" {
		r.common = filepath.Clean(common)
	}
	if fetch {
		// Only in a repository git trusts: another user's could name a
		// program for the fetch to run.
		if _, stderr, e := runGit(ctx, 2*time.Minute, fetchConfig, "-C", root, "fetch", "--quiet", "--no-tags", "origin"); e != nil {
			r.err = "fetch failed: " + sessions.Truncate(stderr, 200)
		}
	}
	for _, ref := range []string{"refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master", "refs/heads/main", "refs/heads/master"} {
		if sha := gitLine(ctx, "-C", root, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); sha != "" {
			r.ref, r.refSHA = ref, sha
			r.refTime, _ = time.Parse(time.RFC3339, gitLine(ctx, "-C", root, "show", "-s", "--format=%cI", sha))
			break
		}
	}
	if r.ref == "" && r.err == "" {
		r.err = "no default-branch ref"
	}
	r.email = gitLine(ctx, "-C", root, "config", "user.email")
	return r
}

func (r *gitRepo) patchID(ctx context.Context, sha string) string {
	diff, _, e := RunGit(ctx, gitTimeout, "-C", r.root, "show", "--format=", "--no-color", "--no-textconv", "--no-ext-diff", sha)
	if e != nil || strings.TrimSpace(diff) == "" {
		return ""
	}
	out, e := gitPipe(ctx, diff, "-C", r.root, "patch-id", "--stable")
	if e != nil {
		return ""
	}
	return strings.SplitN(strings.TrimSpace(out), " ", 2)[0]
}

// equivalent finds a default-branch commit with the same patch, which covers
// rebase merges and single-commit squash merges without any forge API.
func (r *gitRepo) equivalent(ctx context.Context, sha string, since time.Time) string {
	if r.patches == nil || since.Before(r.patchesFrom) {
		r.patches, r.patchesFrom = map[string]string{}, since
		log, _, e := RunGit(ctx, gitTimeout, "-C", r.root, "log", "-p", "--no-color", "--no-textconv", "--no-ext-diff", "--no-merges", "--max-count=2000", "--since="+since.Add(-24*time.Hour).Format(time.RFC3339), r.refSHA)
		if e == nil {
			out, _ := gitPipe(ctx, log, "-C", r.root, "patch-id", "--stable")
			for _, line := range strings.Split(out, "\n") {
				if p := strings.Fields(line); len(p) == 2 {
					r.patches[p[0]] = p[1]
				}
			}
		}
	}
	if id := r.patchID(ctx, sha); id != "" {
		return r.patches[id]
	}
	return ""
}

// survival is the share of lines a commit added that git blame still assigns
// to it on the default branch.
func (r *gitRepo) survival(ctx context.Context, sha string) (int, int) {
	stat, _, e := RunGit(ctx, gitTimeout, "-C", r.root, "show", "--numstat", "--format=", "--no-renames", "--no-textconv", "--no-ext-diff", sha)
	if e != nil {
		return 0, 0
	}
	added, kept, files := 0, 0, 0
	for _, line := range strings.Split(stat, "\n") {
		p := strings.SplitN(line, "\t", 3)
		if len(p) != 3 || p[0] == "-" || p[0] == "0" || files >= gitMaxFiles {
			continue
		}
		files++
		n := atoi(p[0])
		added += n
		blame, _, e := RunGit(ctx, gitTimeout, "-C", r.root, "blame", "--porcelain", "--no-textconv", r.refSHA, "--", p[2])
		if e != nil {
			continue
		}
		for _, l := range strings.Split(blame, "\n") {
			if strings.HasPrefix(l, sha) {
				if f := strings.Fields(l); len(f) == 4 {
					kept += atoi(f[3])
				}
			}
		}
	}
	return min(kept, added), added
}

func (r *gitRepo) reverted(ctx context.Context, shas ...string) string {
	for _, sha := range shas {
		if sha == "" {
			continue
		}
		if out := gitLine(ctx, "-C", r.root, "log", "--format=%H", "--max-count=1", "--grep=This reverts commit "+sha, r.refSHA); out != "" {
			return out
		}
	}
	return ""
}

type gitLink struct {
	sha, sessionID, how string
	ids                 []string
	verified            bool
}

// sessionCommits links sessions to commits: first by `git commit` output in
// tool results, then by the local author's commits during the session.
func sessionCommits(ctx context.Context, rep *collected.Report, repo func(string) *gitRepo) map[*gitRepo][]gitLink {
	type candidate struct{ id, ref, sha string }
	type plan struct {
		r          *gitRepo
		sessionID  string
		events     []*collected.Evidence
		verified   bool
		candidates []candidate
		log        string
		logged     bool
	}
	plans := []*plan{}
	for _, s := range SessionEvents(rep, false) {
		meta, events := s.Session.Meta, s.Events
		if len(events) == 0 || meta.Cwd == "" {
			continue
		}
		r := repo(meta.Cwd)
		if r == nil {
			continue
		}
		p := &plan{r: r, sessionID: meta.SessionID, events: events}
		for _, e := range events {
			if e.Role == "tool_result" && !e.ToolError && slices.Contains(e.Tags, "verification") {
				p.verified = true
			}
		}
		for _, e := range events {
			if e.Role != "tool_result" || e.ToolError {
				continue
			}
			for _, m := range commitOutput.FindAllStringSubmatch(e.Text, -1) {
				p.candidates = append(p.candidates, candidate{id: e.ID, ref: m[1]})
			}
		}
		plans = append(plans, p)
	}
	authorLog := func(p *plan) string {
		first, last := p.events[0].Timestamp, p.events[len(p.events)-1].Timestamp
		return gitLine(ctx, "-C", p.r.root, "log", "--all", "--no-merges", "--format=%H", "--author=<"+p.r.email+">", "--since="+first.Format(time.RFC3339), "--until="+last.Add(gitCommitGrace).Format(time.RFC3339), "--max-count=20")
	}
	eachBounded(ctx, len(plans), func(i int) {
		p := plans[i]
		resolved := false
		for k := range p.candidates {
			p.candidates[k].sha = gitLine(ctx, "-C", p.r.root, "rev-parse", "--verify", "--quiet", p.candidates[k].ref+"^{commit}")
			resolved = resolved || p.candidates[k].sha != ""
		}
		if !resolved && p.r.email != "" {
			p.log, p.logged = authorLog(p), true
		}
	})
	out := map[*gitRepo][]gitLink{}
	seen := map[string]bool{}
	for _, p := range plans {
		r := p.r
		found := false
		for _, c := range p.candidates {
			if c.sha == "" || seen[r.common+c.sha] {
				continue
			}
			seen[r.common+c.sha] = true
			found = true
			out[r] = append(out[r], gitLink{c.sha, p.sessionID, "commit_output", []string{c.id}, p.verified})
		}
		if found || r.email == "" {
			continue
		}
		if !p.logged {
			p.log = authorLog(p)
		}
		for _, sha := range strings.Fields(p.log) {
			if seen[r.common+sha] {
				continue
			}
			seen[r.common+sha] = true
			out[r] = append(out[r], gitLink{sha, p.sessionID, "author_time_window", []string{p.events[len(p.events)-1].ID}, p.verified})
		}
	}
	return out
}

// gitWorkers bounds how many git commands sessionCommits runs at once.
var gitWorkers = min(runtime.GOMAXPROCS(0), 8)

// eachBounded calls f for 0..n-1 on up to gitWorkers goroutines and returns
// when all have finished. No call starts after ctx is cancelled.
func eachBounded(ctx context.Context, n int, f func(int)) {
	var g errgroup.Group
	g.SetLimit(gitWorkers)
	for i := range n {
		if ctx.Err() != nil {
			break
		}
		g.Go(func() error {
			if ctx.Err() == nil {
				f(i)
			}
			return nil
		})
	}
	_ = g.Wait() // f returns nothing to fail on
}

// GitAcceptance reads local repositories and refs already present, fetching
// only when enabled. Missing data leaves a commit unassessed, not failed.
func GitAcceptance(ctx context.Context, rep *collected.Report, policy GitRules) (*collected.GitAcceptance, []collected.Evidence) {
	repos := map[string]*gitRepo{}
	byDir := map[string]*gitRepo{}
	open := func(dir string) *gitRepo {
		if r, ok := byDir[dir]; ok {
			return r
		}
		r := openGitRepo(ctx, dir, false)
		if r != nil {
			if existing := repos[r.root]; existing != nil {
				r = existing
			} else {
				if policy.Fetch {
					r = openGitRepo(ctx, r.root, true)
				}
				repos[r.root] = r
			}
		}
		byDir[dir] = r
		return r
	}
	links := sessionCommits(ctx, rep, open)
	window := time.Duration(policy.SurvivalDays) * 24 * time.Hour
	rows, evidence := []collected.GitCommit{}, []collected.Evidence{}
	roots := make([]string, 0, len(links))
	for r := range links {
		roots = append(roots, r.root)
	}
	slices.Sort(roots)
	checked := 0
	repoRows := make([]collected.GitRepository, 0, len(roots))
	for _, root := range roots {
		r := repos[root]
		repoRows = append(repoRows, collected.GitRepository{RepoID: collected.Hash([]byte(root))[:12], Name: filepath.Base(root), Ref: r.ref, RefCommittedAt: r.refTime.UTC(), Error: r.err})
		for _, link := range links[r] {
			committed, _ := time.Parse(time.RFC3339, gitLine(ctx, "-C", root, "show", "-s", "--format=%cI", link.sha))
			row := collected.GitCommit{RepoID: collected.Hash([]byte(root))[:12], Repo: filepath.Base(root), Commit: link.sha, SessionID: link.sessionID, Link: link.how, CommittedAt: committed.UTC(), Ref: r.ref, VerifiedInSession: link.verified, SessionEvidenceIDs: link.ids}
			reason := func(s string) { row.Reason = &s }
			kept, added := 0, 0
			switch {
			case r.ref == "":
				row.Status = collected.CommitUnassessed
				reason(r.err)
			case checked >= gitMaxCommits:
				row.Status = collected.CommitUnassessed
				reason(fmt.Sprintf("commit limit (%d) reached", gitMaxCommits))
			case r.refTime.Before(committed.Add(window)):
				row.Status = collected.CommitUnassessed
				reason(fmt.Sprintf("default-branch ref is less than %d days newer than the commit", policy.SurvivalDays))
			default:
				checked++
				merged := ""
				if _, _, e := RunGit(ctx, gitTimeout, "-C", root, "merge-base", "--is-ancestor", link.sha, r.refSHA); e == nil {
					merged = link.sha
					row.Merge = "ancestor"
				} else if eq := r.equivalent(ctx, link.sha, committed); eq != "" {
					merged = eq
					row.Merge = "patch_equivalent"
				}
				if merged == "" {
					// Multi-commit squashes and abandoned work are indistinguishable
					// locally, so absence is not treated as rejection.
					row.Status = collected.CommitUnassessed
					reason("no matching commit on the default branch")
					break
				}
				row.MergedCommit = merged
				kept, added = r.survival(ctx, merged)
				row.LinesAdded, row.LinesSurviving = &added, &kept
				if added > 0 {
					percent := kept * 100 / added
					row.SurvivalPercent = &percent
				}
				row.RevertedBy = r.reverted(ctx, link.sha, merged)
				switch {
				case row.RevertedBy != "":
					row.Status = collected.CommitReverted
				case added > 0 && kept*100/added < policy.SurvivalPercent:
					row.Status = collected.CommitLowSurvival
				default:
					row.Status = collected.CommitAccepted
				}
			}
			id := "git:" + row.RepoID + ":" + link.sha[:12]
			row.EvidenceID = id
			text := fmt.Sprintf("Local git observation for %s commit %s on %s: %s", row.Repo, link.sha[:12], r.ref, row.Status)
			if row.SurvivalPercent != nil {
				text += fmt.Sprintf("; %d of %d added lines still attributed after %d+ days", kept, added, policy.SurvivalDays)
			}
			if row.Reason != nil {
				text += " (" + *row.Reason + ")"
			}
			rows = append(rows, row)
			ref := r.ref
			evidence = append(evidence, collected.Evidence{ID: id, Timestamp: row.CommittedAt, Role: "git_observation", Text: text, Ref: &collected.Ref{Repo: row.Repo, Commit: link.sha, DefaultBranchRef: &ref}, Tags: []string{"git_acceptance"}})
		}
	}
	return &collected.GitAcceptance{Repositories: repoRows, Commits: rows}, evidence
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
