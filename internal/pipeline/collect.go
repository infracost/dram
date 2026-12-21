package pipeline

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infracost/dram/internal/agent"
	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/tasks"
	"golang.org/x/sync/errgroup"
)

// pass is one pass over the histories, not yet published.
type pass struct {
	activity *collected.Activity
	events   []collected.Evidence
	usage    []collected.Usage
}

// loadedFile is one history file read for collection: from the parse
// cache or parsed, or why it was left out.
type loadedFile struct {
	file                         sessions.SourceFile
	key                          string
	session                      sessions.Record
	outOfScope, cacheHit, parsed bool
	selfCall                     bool
	unreadable, err              error
}

func loadFile(file sessions.SourceFile, workspace string, cache parseCache, cat *catalog.Catalog) loadedFile {
	l := loadedFile{file: file}
	cwd, e := sessions.Peek(file.Path)
	if e != nil {
		l.unreadable = e
		return l
	}
	if workspace != "" && (cwd == "" || !fsutil.Inside(fsutil.Absolute(cwd), workspace)) {
		l.outOfScope = true
		return l
	}
	l.key = collected.Hash([]byte(file.Path + strconv.FormatInt(file.Size, 10) + strconv.FormatInt(file.Mtime, 10) + sessions.ParserVersion))
	cp := filepath.Join(cache.dir, l.key+".json")
	var p sessions.Record
	cached := false
	if cache.dir != "" {
		cached = fsutil.ReadJSON(cp, &p) == nil
	}
	if cached {
		l.cacheHit = true
		if !cache.readOnly {
			// Entries a run has not used in a while are pruned.
			now := time.Now()
			_ = os.Chtimes(cp, now, now)
		}
	} else {
		f, err := os.Open(file.Path)
		if err == nil {
			p, err = sessions.Parse(f, file.Path, file.Source, file.Size)
			_ = f.Close()
		}
		if err != nil {
			l.unreadable = err
			return l
		}
		if cache.dir != "" && !cache.readOnly {
			if err = fsutil.AtomicJSON(cp, p); err != nil {
				l.err = err
				return l
			}
		}
		l.parsed = true
	}
	p.MeasureContext(cat.ContextWindow)
	// The history location selects which account reviews this session.
	if file.Root != "" {
		kind := file.Kind
		p.Meta.Root, p.Meta.RootKind = file.Root, &kind
	}
	for _, e := range p.Events {
		if e.Role == "user" && strings.HasPrefix(strings.TrimSpace(e.Text), tasks.SelfCallMarker()) {
			l.selfCall = true
		}
	}
	l.session = p
	return l
}

const skipMargin = 7 * 24 * time.Hour

// latestRecord is the latest event or usage timestamp in the sessions
// loaded so far, the same records that set the window end.
func latestRecord(slots []*loadedFile) time.Time {
	var latest time.Time
	for _, l := range slots {
		if l == nil || l.err != nil || l.outOfScope || l.unreadable != nil || l.selfCall {
			continue
		}
		for _, e := range l.session.Events {
			if t := e.Timestamp; t.After(latest) {
				latest = t
			}
		}
		for _, u := range l.session.Usage {
			if t := u.Timestamp; t.After(latest) {
				latest = t
			}
		}
	}
	return latest
}

// loadFiles loads files on up to GOMAXPROCS goroutines and returns the
// results in the order of files.
func loadFiles(ctx context.Context, files []sessions.SourceFile, load func(sessions.SourceFile) loadedFile) ([]loadedFile, error) {
	out := make([]loadedFile, len(files))
	g := new(errgroup.Group)
	g.SetLimit(runtime.GOMAXPROCS(0))
	for i := range files {
		g.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			out[i] = load(files[i])
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return out, nil
}

// parseCache is where parsed history files are cached; a read-only cache
// is used when present but never written.
type parseCache struct {
	dir      string
	readOnly bool
}

// pruneParseCache removes parse cache entries no run has used for 30 days.
func pruneParseCache(dir string) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && info.Mode().IsRegular() && filepath.Ext(e.Name()) == ".json" && time.Since(info.ModTime()) > usageWindow {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// collectStage is called as collect starts ("collect") and after it
// builds tasks ("tasks"). Tests replace it.
var collectStage = func(string) {}

func collect(ctx context.Context, cfg config.RunConfig, cache parseCache) (*pass, error) {
	collectStage("collect")
	inventory, files := sessions.Discover(cfg.Locations)
	workspace := cfg.Workspace
	candidates := []sessions.SourceFile{}
	for _, file := range files {
		if len(cfg.Sources) > 0 && !slices.Contains(cfg.Sources, file.Source) {
			continue
		}
		if !excludedSession(cfg.ExcludeSessions, file) {
			candidates = append(candidates, file)
		}
	}
	cat := catalog.Active()
	slots := make([]*loadedFile, len(candidates))
	loadSince := func(from time.Time) error {
		indexes, subset := []int{}, []sessions.SourceFile{}
		for i, f := range candidates {
			if slots[i] == nil && (from.IsZero() || f.Mtime <= 0 || !time.Unix(0, f.Mtime).Before(from)) {
				indexes, subset = append(indexes, i), append(subset, f)
			}
		}
		results, err := loadFiles(ctx, subset, func(file sessions.SourceFile) loadedFile { return loadFile(file, workspace, cache, cat) })
		for j, i := range indexes {
			if err == nil {
				slots[i] = &results[j]
			}
		}
		return err
	}
	span := time.Duration(cfg.Days) * 24 * time.Hour
	var err error
	switch start, end := cfg.Start, cfg.End; {
	case !start.IsZero():
		err = loadSince(start.Add(-skipMargin))
	case !end.IsZero():
		err = loadSince(end.Add(-span - skipMargin))
	default:
		newest := int64(0)
		for _, f := range candidates {
			newest = max(newest, f.Mtime)
		}
		if err = loadSince(time.Unix(0, newest).Add(-span - skipMargin)); err == nil {
			if latest := latestRecord(slots); latest.IsZero() {
				err = loadSince(time.Time{})
			} else {
				err = loadSince(latest.Add(-span - skipMargin))
			}
		}
	}
	if err != nil {
		return nil, err
	}
	parsed := []sessions.Record{}
	selfCalls := []time.Time{}
	diagnostics := &collected.Diagnostics{Unreadable: []collected.Unreadable{}}
	for _, l := range slots {
		if l == nil {
			diagnostics.SkippedOldFiles++
			continue
		}
		file := l.file
		switch {
		case l.err != nil:
			return nil, l.err
		case l.outOfScope:
			diagnostics.OutOfScopeFiles++
			continue
		}
		if l.unreadable != nil {
			diagnostics.Unreadable = append(diagnostics.Unreadable, collected.Unreadable{Path: file.Path, Error: l.unreadable.Error()})
			continue
		}
		if l.cacheHit {
			diagnostics.CacheHits++
		} else if l.parsed {
			diagnostics.ParsedFiles++
		}
		p := l.session
		if l.selfCall {
			if len(p.Events) > 0 {
				selfCalls = append(selfCalls, p.Events[0].Timestamp)
			}
			continue
		}
		parsed = append(parsed, p)
	}
	end := cfg.End
	if end.IsZero() {
		if end = latestRecord(slots); end.IsZero() {
			end = time.Now().UTC()
		}
	}
	start := cfg.Start
	if start.IsZero() {
		// Review chunks are cut at UTC days, so a window that starts at a UTC
		// midnight keeps its oldest day's chunks the same from run to run.
		start = end.UTC().Add(-span).Truncate(24 * time.Hour)
	}
	if start.After(end) {
		return nil, errors.New("invalid date range; use ISO 8601 timestamps")
	}
	window := collected.Window{Start: start.UTC(), End: end.UTC()}
	sessionList, events, usage := []collected.Session{}, []collected.Evidence{}, []collected.Usage{}
	eventIDs, factIDs := map[string]bool{}, map[string]bool{}
	inWindow := within(start, end)
	facts := factsOf(parsed, end)
	kept := keptUsage(parsed, inWindow)
	rules := tasks.WorkRules(cfg.Work)
	orgs := tasks.OrgResolver{}
	if cache.dir != "" && !cache.readOnly {
		orgs.File = filepath.Join(filepath.Dir(cache.dir), "work-orgs.json")
	}
	cwds := make([]string, 0, len(parsed))
	for _, p := range parsed {
		cwds = append(cwds, p.Meta.Cwd)
	}
	orgs.Resolve(ctx, cwds)
	// Saved orgs only spare later runs asking git again, so a failed save
	// costs nothing now.
	defer func() {
		if err := orgs.Save(); err != nil {
			slog.Debug("work org cache not saved", "err", err)
		}
	}()
	var personal *collected.Personal
	commandOnly := commandOnlyTally{}
	for i, p := range parsed {
		meta := p.Meta
		meta.WorkOrg = orgs.Org(ctx, meta.Cwd)
		mine := rules.Personal(meta.Cwd, meta.WorkOrg)
		ev := []collected.Evidence{}
		earlier, later, shared := false, false, false
		for _, e := range p.Events {
			if mine {
				break
			}
			if !inWindow(e.Timestamp) {
				earlier = earlier || !e.Timestamp.IsZero() && e.Timestamp.Before(start)
				later = later || e.Timestamp.After(end)
				continue
			}
			if eventIDs[e.ID] {
				shared = true
				continue
			}
			eventIDs[e.ID] = true
			events = append(events, e)
			ev = append(ev, e)
		}
		tok := collected.Tokens{}
		for _, u := range kept[i] {
			u.SessionID = meta.SessionID
			u.Source = meta.Source
			usage = append(usage, u)
			tok.Add(u.Tokens)
		}
		if len(ev) == 0 && tok.Empty() {
			if !mine && len(meta.Commands) == 1 && inWindow(p.Last) {
				commandOnly.add(meta, p.Last)
			}
			continue
		}
		if mine {
			if personal == nil {
				personal = &collected.Personal{SessionIDs: []string{}}
			}
			personal.Sessions++
			personal.SessionIDs = append(personal.SessionIDs, meta.SessionID)
			continue
		}
		works := []collected.WorkRecord{}
		title := "Delegated/continued work"
		titleFound := false
		samples := []string{}
		for _, e := range ev {
			// Local-only telemetry stays out of work records so review chunks
			// and their inference caches are unaffected.
			if e.ContextSignal != nil && e.ContextSignal.Basis == "request_prompt_tokens" {
				samples = append(samples, e.ID)
				continue
			}
			if e.Role == "user" && !titleFound {
				title = sessions.Truncate(sessions.Intent(e.Text), 200)
				titleFound = true
			}
			if e.Role == "user" || len(works) == 0 {
				task := "Continuation / delegated work; initial human intent unavailable in window"
				if e.Role == "user" {
					task = sessions.Intent(e.Text)
				}
				works = append(works, collected.WorkRecord{ID: meta.SessionID + ":work:" + fmt.Sprint(len(works)+1), Intent: task, EvidenceIDs: []string{}})
			}
			w := &works[len(works)-1]
			w.EvidenceIDs = append(w.EvidenceIDs, e.ID)
		}
		session := collected.Session{Meta: meta, Started: startOf(p.Events), Title: title, Tokens: tok, WorkRecords: works, StartsBeforeWindow: earlier, EndsAfterWindow: later, SharesRecords: shared, Facts: windowFacts(p.Facts, inWindow, factIDs), SessionFacts: facts[meta.SessionID]}
		if len(samples) > 0 {
			session.ContextSampleIDs = samples
		}
		sessionList = append(sessionList, session)
	}
	coverage := &collected.Coverage{IncludedSessions: len(sessionList), IncludedEvidenceEvents: len(events), Inventory: inventory}
	recorded := []string{}
	for _, u := range usage {
		recorded = append(recorded, u.Model)
	}
	cost, e := catalog.Estimate(usage, catalog.Book(cat, recorded))
	if e != nil {
		return nil, e
	}
	for _, s := range sessionList {
		recorded = append(recorded, s.Meta.Models...)
	}
	data := &collected.Activity{ParserVersion: sessions.ParserVersion, Window: window, Workspace: workspace, Coverage: coverage, Diagnostics: diagnostics, Sessions: sessionList, APICost: cost, Catalog: tasks.CatalogRecord(cat, recorded), Personal: personal, CommandOnly: commandOnly.list()}
	data.Plans = agent.Plans(os.Getenv("CLAUDE_CONFIG_DIR"), os.Getenv("CODEX_HOME"))
	detect := tasks.DefaultDetectionRules()
	detect.GitFetch, data.GitFetch = cfg.GitFetch, cfg.GitFetch
	local := &collected.Report{Activity: data, Evidence: events, Usage: usage}
	tasks.AttachDeterministicEvidence(ctx, local, detect)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, events = local.Activity, local.Evidence
	excluded := 0
	for _, t := range selfCalls {
		if !t.IsZero() && !t.Before(start) && !t.After(end) {
			excluded++
		}
	}
	data.Tasks = tasks.Build(local, tasks.Options{SelfCallsExcluded: excluded, Repo: tasks.GitRepo(ctx)})
	data.CacheRebuilds = tasks.CacheRebuilds(local)
	data.Measures = measuresOf(local)
	collectStage("tasks")
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &pass{activity: data, events: events, usage: usage}, nil
}

// report is the collection as an in-memory report: nothing is written.
func (c *pass) report() *collected.Report {
	return &collected.Report{Activity: c.activity, Evidence: c.events, Usage: c.usage}
}

// keptUsage sorts parsed by path and returns each session's usage records in
// the window, keeping one copy of a record that several files share: the one
// with the most tokens.
func keptUsage(parsed []sessions.Record, inWindow func(time.Time) bool) [][]collected.Usage {
	canonical := map[string]collected.Usage{}
	for _, p := range parsed {
		for _, u := range p.Usage {
			if old, ok := canonical[u.ID]; !ok || total(u.Tokens) > total(old.Tokens) {
				canonical[u.ID] = u
			}
		}
	}
	slices.SortStableFunc(parsed, func(a, b sessions.Record) int { return cmp.Compare(a.Meta.Path, b.Meta.Path) })
	kept, seen := make([][]collected.Usage, len(parsed)), map[string]bool{}
	for i, p := range parsed {
		for _, u := range p.Usage {
			if !inWindow(u.Timestamp) {
				continue
			}
			c := canonical[u.ID]
			if seen[u.ID] || refPath(u.Ref) != refPath(c.Ref) || refLine(u.Ref) != refLine(c.Ref) {
				continue
			}
			seen[u.ID] = true
			kept[i] = append(kept[i], u)
		}
	}
	return kept
}

// windowFacts keeps a session's facts in the window that no session before
// it already gave, and a mode or worktree state only when it differs from
// the session's last one. History records the worktree state once, at the
// start, so the last one from before the window comes in with the first fact
// in it. It then links each hook's start and finish into one run.
func windowFacts(facts []collected.Fact, inWindow func(time.Time) bool, seen map[string]bool) []collected.Fact {
	var kept []collected.Fact
	var tree *collected.Fact
	type state struct {
		mode       string
		plan, tree bool
	}
	modes := map[collected.FactKind]state{}
	keep := func(f collected.Fact) {
		seen[f.ID] = true
		if f.Kind == collected.FactPermissionMode || f.Kind == collected.FactPlanMode || f.Kind == collected.FactWorktree {
			mode := state{f.Mode, f.Plan != nil && *f.Plan, f.Worktree != nil && *f.Worktree}
			if last, ok := modes[f.Kind]; ok && last == mode {
				return
			}
			modes[f.Kind] = mode
		}
		kept = append(kept, f)
	}
	for _, f := range facts {
		if seen[f.ID] {
			continue
		}
		if !inWindow(f.Timestamp) {
			if f.Kind == collected.FactWorktree && len(kept) == 0 {
				tree = &f
			}
			continue
		}
		if tree != nil {
			keep(*tree)
			tree = nil
		}
		keep(f)
	}
	if len(kept) == 0 {
		return nil
	}
	return linkHookRuns(kept)
}

// linkHookRuns joins a hook start and finish that share a link ID into one
// run at the start. A run missing either half keeps the half it has, so a
// start alone is a run with an unknown outcome. A link names one run, so a
// second record of the same phase is dropped.
func linkHookRuns(facts []collected.Fact) []collected.Fact {
	halves := map[[2]string]collected.Fact{}
	for _, f := range facts {
		key := [2]string{f.Link, f.Phase}
		if _, dup := halves[key]; linkedHook(f) && !dup {
			halves[key] = f
		}
	}
	out := make([]collected.Fact, 0, len(facts))
	for _, f := range facts {
		if linkedHook(f) {
			start, started := halves[[2]string{f.Link, collected.HookStart}]
			finish, finished := halves[[2]string{f.Link, collected.HookFinish}]
			switch {
			case f.ID != halves[[2]string{f.Link, f.Phase}].ID:
				// A second record of the same phase.
				continue
			case f.Phase == collected.HookFinish && started:
				// The start holds this finish.
				continue
			case f.Phase == collected.HookStart && finished:
				f.Outcome, f.Tool, f.CallID = finish.Outcome, cmp.Or(start.Tool, finish.Tool), cmp.Or(start.CallID, finish.CallID)
			}
		}
		if f.Kind == collected.FactHookRun {
			f.Phase = ""
		}
		out = append(out, f)
	}
	return out
}

func linkedHook(f collected.Fact) bool {
	return f.Kind == collected.FactHookRun && f.Link != "" && f.Phase != ""
}

// excludedSession is whether the exclude_sessions setting names file's
// session: in its file name, or for Copilot in its session folder's name.
func excludedSession(ids []string, file sessions.SourceFile) bool {
	return slices.ContainsFunc(ids, func(id string) bool {
		return strings.Contains(filepath.Base(file.Path), id) || (file.Source == config.Copilot && strings.Contains(filepath.Base(filepath.Dir(file.Path)), id))
	})
}

// startOf is the earliest timestamp of a whole transcript, in UTC, or zero
// when no event has one.
func startOf(events []collected.Evidence) time.Time {
	var out time.Time
	for _, e := range events {
		if !e.Timestamp.IsZero() && (out.IsZero() || e.Timestamp.Before(out)) {
			out = e.Timestamp
		}
	}
	return out.UTC()
}

func within(start, end time.Time) func(time.Time) bool {
	return func(t time.Time) bool {
		return !t.IsZero() && !t.Before(start) && !t.After(end)
	}
}

func total(t collected.Tokens) int64 {
	if t.TotalTokens == nil {
		return 0
	}
	return *t.TotalTokens
}

func refPath(r *collected.Ref) string {
	if r == nil {
		return ""
	}
	return r.Path
}

func refLine(r *collected.Ref) int64 {
	if r == nil {
		return 0
	}
	return r.Line
}

// commandOnlyTally counts sessions that only ran one built-in command, by
// source, root, working directory and command.
type commandOnlyTally map[[4]string]*collected.CommandOnly

func (t commandOnlyTally) add(meta collected.SessionMeta, last time.Time) {
	key := [4]string{meta.Source, meta.Root, meta.Cwd, meta.Commands[0]}
	c := t[key]
	if c == nil {
		c = &collected.CommandOnly{Command: "/" + strings.TrimPrefix(meta.Commands[0], "/"), Source: meta.Source, Root: meta.Root, Cwd: meta.Cwd, Days: map[string]int{}}
		t[key] = c
	}
	c.Sessions++
	c.Days[last.UTC().Format(time.DateOnly)]++
	if last.After(c.Last) {
		c.Last = last
	}
}

// list is the tally most sessions first.
func (t commandOnlyTally) list() []collected.CommandOnly {
	if len(t) == 0 {
		return nil
	}
	out := make([]collected.CommandOnly, 0, len(t))
	for _, c := range t {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b collected.CommandOnly) int {
		return cmp.Or(cmp.Compare(b.Sessions, a.Sessions), cmp.Compare(a.Cwd, b.Cwd), cmp.Compare(a.Command, b.Command))
	})
	return out
}
