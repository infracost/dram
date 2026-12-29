package pipeline

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/tasks"
	"github.com/shopspring/decimal"
)

// Stats prices the usage recorded from since until until, or now when until is
// zero or later, for every source and project, personal sessions included as
// the report's cost includes them.
// The sources setting is ignored on purpose, so a budget counts every source.
// It runs no model. The usage it reads is saved, so the next call reads only
// what was added since. When the cached catalog is missing or a day old it
// fetches one (5s at most with a cached catalog, 20s with none), not within an
// hour of a failed fetch, and writes the catalog cache and failure stamp. Else
// it prices with the cached catalog of any age, if there is one.
func (d *StateDir) Stats(ctx context.Context, cfg config.RunConfig, since, until time.Time) (*collected.Stats, error) {
	cfg.Workspace, cfg.Sources = "", nil
	cat := catalog.Init(ctx, d.Path, catalog.IfStale)
	_ = tasks.LoadSelfCallMarker(d.Path, false)
	end := time.Now().UTC()
	if !until.IsZero() && until.Before(end) {
		end = until.UTC()
	}
	defer d.lockUsage(ctx)()
	out, err := stats(ctx, cfg, since, end, parseCache{dir: d.parseCacheDir(), readOnly: true}, d.usageCacheDir())
	if err != nil {
		return nil, err
	}
	// A state directory may only ever be used for stats, so runs can't be
	// relied on to prune what it saves.
	if err := pruneParseCache(d.usageCacheDir()); err != nil {
		slog.Debug("usage cache prune failed", "err", err)
	}
	if len(cat.Models) > 0 {
		out.Catalog = &collected.StatsCatalog{Stale: !catalog.NetworkOff() && cat.Stale(time.Now())}
		if !cat.TakenAt.IsZero() {
			at := cat.TakenAt.UTC()
			out.Catalog.TakenAt = &at
		}
	}
	return out, nil
}

// usageLockWait is how long a spend read waits for another one, whose saved
// usage it can then use, before it reads the histories itself.
const usageLockWait = 2 * time.Minute

// lockUsage keeps sessions open at once from reading the same transcripts
// at the same time. The lock only saves work, so a read goes on without it.
func (d *StateDir) lockUsage(ctx context.Context) (release func()) {
	ctx, cancel := context.WithTimeout(ctx, usageLockWait)
	defer cancel()
	release, err := fsutil.Lock(ctx, filepath.Join(d.Path, "cache", "usage.lock"))
	if err != nil {
		slog.Debug("reading usage without the lock", "err", err)
		return func() {}
	}
	return release
}

// loadUsage reads a file's usage, saving how far it got in dir. Copilot
// histories are parsed whole.
func loadUsage(ctx context.Context, file sessions.SourceFile, cache parseCache, dir string, cat *catalog.Catalog) loadedFile {
	if file.Source == config.Copilot {
		return loadFile(file, "", cache, cat)
	}
	path := filepath.Join(dir, collected.Hash([]byte(file.Source+"\x00"+file.Path))+".json")
	var saved *sessions.UsageLog
	if log := (sessions.UsageLog{}); fsutil.ReadJSON(path, &log) == nil {
		saved = &log
		// Entries no read has used in a while are pruned.
		now := time.Now()
		_ = os.Chtimes(path, now, now)
	}
	l := loadedFile{file: file}
	l.session, l.selfCall, l.unreadable = sessions.ReadUsage(ctx, file, tasks.SelfCallMarker(), saved, func(log *sessions.UsageLog) {
		b, err := json.Marshal(log)
		if err == nil {
			err = fsutil.AtomicBytes(path, b)
		}
		if err != nil {
			slog.Debug("usage not saved", "err", err)
		}
	})
	if err := ctx.Err(); err != nil {
		l.err = err
	}
	return l
}

func stats(ctx context.Context, cfg config.RunConfig, since, end time.Time, cache parseCache, usageDir string) (*collected.Stats, error) {
	_, files := sessions.Discover(cfg.Locations)
	candidates := []sessions.SourceFile{}
	for _, file := range files {
		if file.Mtime > 0 && time.Unix(0, file.Mtime).Before(since.Add(-skipMargin)) || excludedSession(cfg.ExcludeSessions, file) {
			continue
		}
		candidates = append(candidates, file)
	}
	cat := catalog.Active()
	loaded, err := loadFiles(ctx, candidates, func(file sessions.SourceFile) loadedFile { return loadUsage(ctx, file, cache, usageDir, cat) })
	if err != nil {
		return nil, err
	}
	out := &collected.Stats{Window: collected.Window{Start: since.UTC(), End: end.UTC()}, BySource: map[string]collected.SpendGroup{}}
	parsed := []sessions.Record{}
	for _, l := range loaded {
		switch {
		case l.err != nil:
			return nil, l.err
		case l.unreadable != nil:
			out.UnreadableFiles++
		case !l.selfCall:
			parsed = append(parsed, l.session)
		}
	}
	kept := keptUsage(parsed, within(since, end))
	usage := []collected.Usage{}
	sessionsOf := map[string]map[string]bool{}
	for i, p := range parsed {
		for _, u := range kept[i] {
			u.SessionID, u.Source = p.Meta.SessionID, p.Meta.Source
			usage = append(usage, u)
			if sessionsOf[p.Meta.Source] == nil {
				sessionsOf[p.Meta.Source] = map[string]bool{}
			}
			sessionsOf[p.Meta.Source][p.Meta.SourceSessionID] = true
		}
	}
	recorded := []string{}
	for _, u := range usage {
		recorded = append(recorded, u.Model)
	}
	cost, err := catalog.Estimate(usage, catalog.Book(cat, recorded))
	if err != nil {
		return nil, err
	}
	out.LowUSD, out.HighUSD, out.UnpricedRecords = cost.PricedSubtotalLowUSD, cost.PricedSubtotalHighUSD, cost.UnpricedRecords
	out.CatalogUnavailable = len(cat.Models) == 0
	for _, source := range config.Sources {
		out.BySource[source] = collected.SpendGroup{Sessions: len(sessionsOf[source])}
		out.Sessions += len(sessionsOf[source])
	}
	low, high := map[string]decimal.Decimal{}, map[string]decimal.Decimal{}
	for _, m := range cost.Models {
		low[m.Source], high[m.Source] = low[m.Source].Add(m.LowUSD), high[m.Source].Add(m.HighUSD)
		g := out.BySource[m.Source]
		g.LowUSD, g.HighUSD = low[m.Source], high[m.Source]
		g.UnpricedRecords += m.UnpricedRecords
		out.BySource[m.Source] = g
	}
	return out, nil
}
