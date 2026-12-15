// Package tasks groups sessions into tasks and workflows and reads their git
// outcomes.
package tasks

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/sessions"
	"github.com/shopspring/decimal"
)

const taskTitleRunes = 120

type Options struct {
	SelfCallsExcluded int
	Repo              func(cwd string) RepoInfo
}

type RepoInfo struct {
	ID            string
	Name          string
	Origin        string
	DefaultBranch string
}

type sessionFacts struct {
	session     collected.Session
	events      []*collected.Evidence
	start, end  time.Time
	prompts     []string
	unattended  bool
	corrections int
}

// CodexParent is the source session ID of the Codex thread a fork or
// subagent came from, or "" for a thread that started on its own.
func CodexParent(meta collected.SessionMeta) string {
	if parent := collected.RawText(meta.ForkedFromID); parent != "" {
		return parent
	}
	var origin struct {
		Subagent struct {
			ThreadSpawn struct {
				ParentThreadID string `json:"parent_thread_id"`
			} `json:"thread_spawn"`
		} `json:"subagent"`
	}
	if len(meta.Origin) > 0 && meta.Origin[0] == '{' && json.Unmarshal(meta.Origin, &origin) == nil {
		return origin.Subagent.ThreadSpawn.ParentThreadID
	}
	return ""
}

func facts(r *collected.Report) []sessionFacts {
	list := SessionEvents(r, true)
	out := make([]sessionFacts, 0, len(list))
	for _, se := range list {
		s := se.Session
		f := sessionFacts{session: s, events: se.Events}
		seen := func(t time.Time) {
			if f.start.IsZero() || t.Before(f.start) {
				f.start = t
			}
			f.end = maxTime(f.end, t)
		}
		for _, e := range f.events {
			if e.Timestamp.IsZero() {
				continue
			}
			seen(e.Timestamp)
			if e.Role != "user" {
				continue
			}
			if len(f.prompts) > 0 && (slices.Contains(e.Tags, "correction") || workflowCorrection.MatchString(e.Text)) {
				f.corrections++
			}
			f.prompts = append(f.prompts, e.Text)
		}
		for _, u := range r.Usage {
			if u.SessionID != s.Meta.SessionID {
				continue
			}
			if !u.Timestamp.IsZero() {
				seen(u.Timestamp)
			}
		}
		f.unattended = Headless(s.Meta)
		out = append(out, f)
	}
	return out
}

func GitRepo(ctx context.Context) func(string) RepoInfo {
	cache := map[string]RepoInfo{}
	return func(cwd string) RepoInfo {
		if v, ok := cache[cwd]; ok {
			return v
		}
		info := plainRepo(cwd)
		if out, _, err := RunGit(ctx, gitTimeout, "-C", cwd, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && strings.TrimSpace(out) != "" {
			common := filepath.Clean(strings.TrimSpace(out))
			root := common
			if filepath.Base(common) == ".git" {
				root = filepath.Dir(common)
			}
			info.Name = strings.TrimSuffix(filepath.Base(root), ".git")
			info.ID = "path:" + root
			info.Origin = NormalizeRemote(gitLine(ctx, "-C", cwd, "config", "--get", "remote.origin.url"))
			if info.Origin != "" {
				info.ID = info.Origin
			} else if roots := strings.Fields(gitLine(ctx, "-C", cwd, "rev-list", "--max-parents=0", "--all")); len(roots) > 0 {
				slices.Sort(roots)
				info.ID = "root:" + roots[0]
			}
			if head := gitLine(ctx, "-C", cwd, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); head != "" {
				_, info.DefaultBranch, _ = strings.Cut(head, "/")
			}
		}
		cache[cwd] = info
		return info
	}
}

func plainRepo(cwd string) RepoInfo {
	return RepoInfo{ID: "path:" + filepath.Clean(cwd), Name: filepath.Base(cwd)}
}

func repoAnchor(info RepoInfo) string {
	if strings.HasPrefix(info.ID, "path:") {
		return "dir:" + info.Name
	}
	return info.ID
}

func Build(r *collected.Report, opts Options) *collected.Tasks {
	repo := opts.Repo
	if repo == nil {
		repo = plainRepo
	}
	out := &collected.Tasks{SelfCallsExcluded: opts.SelfCallsExcluded, Tasks: []collected.Task{}}
	kept := []sessionFacts{}
	for _, f := range facts(r) {
		if f.start.IsZero() {
			continue
		}
		kept = append(kept, f)
	}
	input := make([]session, len(kept))
	for i, f := range kept {
		meta := f.session.Meta
		s := session{SessionID: meta.SessionID, Branches: meta.GitBranches, Start: f.start, End: f.end, Prompts: f.prompts, Unattended: f.unattended}
		if meta.SourceSessionID != "" {
			s.SourceSessionID = meta.Source + ":" + meta.SourceSessionID
		}
		if parent := CodexParent(meta); parent != "" {
			s.ParentID = meta.Source + ":" + parent
		}
		if cwd := meta.Cwd; cwd != "" {
			info := repo(cwd)
			s.Repo, s.RepoAnchor, s.RepoName, s.Origin, s.DefaultBranch = info.ID, repoAnchor(info), info.Name, info.Origin, info.DefaultBranch
		}
		s.Refs = scanRefs(s, f.events)
		input[i] = s
	}
	costs := SessionCosts(r)
	for _, g := range group(input) {
		out.Tasks = append(out.Tasks, task(g, input, kept, costs))
	}
	return out
}

func task(g grouping, input []session, kept []sessionFacts, costs map[string]SessionCost) collected.Task {
	first := input[g.Members[0].Index]
	t := collected.Task{ID: g.ID, Signal: g.Signal, Key: g.Key, Repo: first.RepoName, Sessions: []collected.TaskSession{}}
	start, end := first.Start, first.End
	openers := make([][]string, 0, len(g.Members))
	refs := make([][]ref, 0, len(g.Members))
	peakTokens := int64(-1)
	var low, high, topTier decimal.Decimal
	for _, m := range g.Members {
		s, f := input[m.Index], kept[m.Index]
		if s.Start.Before(start) {
			start = s.Start
		}
		if s.End.After(end) {
			end = s.End
		}
		if t.Title == "" && len(s.Prompts) > 0 {
			t.Title = sessions.Truncate(strings.Join(strings.Fields(sessions.Intent(s.Prompts[0])), " "), taskTitleRunes)
		}
		t.Sessions = append(t.Sessions, collected.TaskSession{SessionID: s.SessionID, Source: f.session.Meta.Source, Start: s.Start.UTC(), End: s.End.UTC(), Via: m.Via})
		t.Tokens.Add(f.session.Tokens)
		t.UserTurns += len(s.Prompts)
		t.Corrections += f.corrections
		words := promptWords(firstPrompt(s))
		for _, earlier := range openers {
			if similarPrompts(earlier, words) {
				t.Repeats++
				break
			}
		}
		openers = append(openers, words)
		refs = append(refs, s.Refs)
		if c, ok := costs[s.SessionID]; ok {
			low, high, topTier = low.Add(c.LowUSD), high.Add(c.HighUSD), topTier.Add(c.TopTierHighUSD)
			t.Cost.TopTierHighUSD = &topTier
			t.Cost.UnpricedRecords += c.Unpriced
		}
		for _, e := range f.events {
			if e.Role == "tool_result" {
				edits, tests := toolActivity(e.Text)
				t.Edits += edits
				t.TestRuns += tests
			}
			if e.ContextSignal == nil {
				continue
			}
			switch e.ContextSignal.Kind {
			case collected.Compaction:
				t.Context.Compactions++
			case collected.ContextLimit:
				t.Context.LimitErrors++
			case collected.ContextSample:
				if e.ContextSignal.InputTokens != nil {
					peakTokens = max(peakTokens, *e.ContextSignal.InputTokens)
				}
			}
		}
	}
	if peakTokens >= 0 {
		t.Context.PeakTokens = &peakTokens
	}
	t.Cost.LowUSD, t.Cost.HighUSD = low, high
	t.Refs = taskRefs(refs, first.Origin)
	t.Start, t.End = start.UTC(), end.UTC()
	return t
}
