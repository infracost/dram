package pipeline

import (
	"context"
	"time"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/sessions"
	"github.com/infracost/dram/internal/tasks"
	"github.com/shopspring/decimal"
)

// Stats prices the usage recorded from since until until, or now when until is
// zero or later, for every source and project, personal sessions included as
// the report's cost includes them.
// The sources setting is ignored on purpose, so a budget counts every source.
// It reads the parse cache and runs no model. When the cached catalog is
// missing or a day old it fetches one (5s at most with a cached catalog, 20s
// with none), not within an hour of a failed fetch, and writes the catalog cache and failure stamp. Else it
// prices with the cached catalog of any age, if there is one.
func (d *StateDir) Stats(ctx context.Context, cfg config.RunConfig, since, until time.Time) (*collected.Stats, error) {
	cfg.Workspace, cfg.Sources = "", nil
	cat := catalog.Init(ctx, d.Path, catalog.IfStale)
	_ = tasks.LoadSelfCallMarker(d.Path, false)
	end := time.Now().UTC()
	if !until.IsZero() && until.Before(end) {
		end = until.UTC()
	}
	out, err := stats(ctx, cfg, since, end, parseCache{dir: d.parseCacheDir(), readOnly: true})
	if err != nil {
		return nil, err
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

func stats(ctx context.Context, cfg config.RunConfig, since, end time.Time, cache parseCache) (*collected.Stats, error) {
	_, files := sessions.Discover(cfg.Locations)
	candidates := []sessions.SourceFile{}
	for _, file := range files {
		if file.Mtime > 0 && time.Unix(0, file.Mtime).Before(since.Add(-skipMargin)) || excludedSession(cfg.ExcludeSessions, file) {
			continue
		}
		candidates = append(candidates, file)
	}
	cat := catalog.Active()
	loaded, err := loadFiles(ctx, candidates, func(file sessions.SourceFile) loadedFile { return loadFile(file, "", cache, cat) })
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
