package pipeline

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/detection"
	"github.com/infracost/dram/internal/fsutil"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/setuplog"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/tasks"
)

// RunOptions are one run's settings and the packs it runs.
type RunOptions struct {
	Config config.RunConfig
	Packs  *pack.Set
	// NoSave returns the run without saving it or touching latest.json.
	NoSave bool
}

// Run is one run in progress. It holds the state directory's run lock
// until Close.
type Run struct {
	d       *StateDir
	o       RunOptions
	release func()
	closing sync.Once
	started time.Time
	// Input is the collected history every check reads.
	Input *collected.Report
}

// Begin takes the run lock and reads the histories once. Only one run at a
// time uses a state directory.
func (d *StateDir) Begin(ctx context.Context, o RunOptions) (*Run, error) {
	release, err := fsutil.LockState(d.Path, "run")
	if err != nil {
		return nil, err
	}
	p := &Run{d: d, o: o, release: release, started: time.Now()}
	if err := p.collect(ctx); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (p *Run) collect(ctx context.Context) error {
	d := p.d
	catalog.Init(ctx, d.Path, catalog.Always)
	if err := tasks.LoadSelfCallMarker(d.Path, true); err != nil {
		return err
	}
	c, err := collect(ctx, p.o.Config, parseCache{dir: d.parseCacheDir()})
	if err != nil {
		return err
	}
	p.Input = c.report()
	return nil
}

// Close releases the run lock. Calls after the first do nothing.
func (p *Run) Close() { p.closing.Do(p.release) }

// Check runs the installed packs' code checks over the collected history
// and saves the result, carrying forward what a model proposed last time.
func (p *Run) Check(ctx context.Context) (*store.Run, error) {
	// The checks are the cheap part; once they have run the result is worth
	// saving, so the deadline is read before them and not after.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ReadSetup(p.Input, p.o.Packs)
	r := detection.Checked(p.o.Packs, p.Input, setuplog.Load(p.d.Path, p.started), p.started)
	r.Usage = &collected.RunUsage{}
	carryForward(p.d.Path, r, p.o.Packs)
	p.d.pruneParseCache()
	if p.o.NoSave {
		return r, nil
	}
	if err := store.Save(p.d.Path, r); err != nil {
		return nil, err
	}
	if err := store.Prune(p.d.Path); err != nil {
		slog.Debug("run prune failed", "err", err)
	}
	p.d.removeEarlierState()
	p.observe()
	return r, nil
}

// observe records the setup this saved run read in the setup history. A run
// with a working pack records nothing, so an edit in progress cannot earn
// credit later. A failure costs only the history, never the run.
func (p *Run) observe() {
	if p.o.Packs == nil || p.Input == nil || p.Input.Setup == nil {
		return
	}
	if slices.ContainsFunc(p.o.Packs.Packs(), func(one *pack.Pack) bool { return one.Origin.Working() }) {
		return
	}
	obs := detection.Observe(p.o.Packs, p.Input, p.Input.Setup.ReadAt)
	if err := setuplog.Record(p.d.Path, p.started, obs); err != nil {
		slog.Warn("setup history not saved", "err", err)
	}
}

// pruneParseCache removes old parse and usage cache entries, and the parse
// cache earlier versions kept directly in cache/, named by a 64-character
// hash. A file it cannot remove is left for the next run.
func (d *StateDir) pruneParseCache() {
	for _, dir := range []string{d.parseCacheDir(), d.usageCacheDir()} {
		if err := pruneParseCache(dir); err != nil {
			slog.Debug("cache prune failed", "dir", dir, "err", err)
		}
	}
	old, _ := filepath.Glob(filepath.Join(d.Path, "cache", "*.json"))
	for _, path := range old {
		if earlierParseCache.MatchString(filepath.Base(path)) {
			if err := os.Remove(path); err != nil {
				slog.Debug("earlier parse cache not removed", "path", path, "err", err)
			}
		}
	}
}

var earlierParseCache = regexp.MustCompile(`^[0-9a-f]{64}\.json$`)

// removeEarlierState deletes the grades-era reports and review cache, which
// hold session excerpts nothing reads now. It is best effort.
func (d *StateDir) removeEarlierState() {
	for _, path := range []string{
		filepath.Join(d.Path, "reports", "latest.json"),
		filepath.Join(d.Path, "reports", "complete.json"),
	} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			slog.Debug("earlier report not removed", "path", path, "err", err)
		}
	}
	if err := os.RemoveAll(filepath.Join(d.Path, "cache", "review")); err != nil {
		slog.Debug("earlier review cache not removed", "err", err)
	}
	// Only when the two reports above were all it held.
	if err := os.Remove(filepath.Join(d.Path, "reports")); err != nil && !os.IsNotExist(err) {
		slog.Debug("earlier reports directory kept", "err", err)
	}
}

// Bounded applies the run's time limit to ctx, so reading the histories and
// running the checks share one deadline. The caller cancels.
func (o RunOptions) Bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	if o.Config.Duration <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, o.Config.Duration)
}

func (d *StateDir) parseCacheDir() string { return filepath.Join(d.Path, "cache", "parse") }

func (d *StateDir) usageCacheDir() string { return filepath.Join(d.Path, "cache", "usage") }

// Preview is what a run would do: the packs and patterns that would run, and
// the sessions they would run over. It takes no lock and writes nothing.
func (d *StateDir) Preview(ctx context.Context, cfg config.RunConfig) (*collected.Report, error) {
	catalog.Init(ctx, d.Path, catalog.Offline)
	_ = tasks.LoadSelfCallMarker(d.Path, false)
	return d.report(ctx, cfg)
}

// carryForward adds the last run's model recommendations to r, for every
// pattern r has none of its own for, stamped with the run that made them.
func carryForward(state string, r *store.Run, set *pack.Set) {
	fresh := map[string]bool{}
	for _, one := range r.Recommendations {
		if one.ItemID != "" {
			fresh[one.PatternID] = true
		}
	}
	last, err := store.LoadLatest(state)
	if err != nil || last == nil {
		return
	}
	// A set that left something out is not an uninstall, so a pattern missing
	// from it keeps its items. Nor is a working pack mid-edit dropping one of
	// its own patterns.
	partial := set == nil || len(set.Skipped()) > 0
	working := map[string]bool{}
	if set != nil {
		for _, p := range set.Packs() {
			working[p.Manifest.ID] = p.Origin.Working()
		}
	}
	for _, one := range last.Recommendations {
		// A code pattern makes one record per run and leaves the item id
		// empty; only what a model proposed is worth carrying.
		if one.ItemID == "" || fresh[one.PatternID] || !partial && !working[one.PackID] && !installed(set, one.PatternID) {
			continue
		}
		one.OriginRunID = cmp.Or(one.OriginRunID, last.ID)
		r.Recommendations = append(r.Recommendations, one)
	}
}

// Amend replaces what a model proposed for the newest saved run, keeping its
// id, window and code checks. The caller holds the run lock.
func (d *StateDir) Amend(ctx context.Context, set *pack.Set, m detection.Model) (*store.Run, error) {
	r, err := store.LoadLatest(d.Path)
	if err != nil {
		return nil, err
	}
	// A failed call must not erase what the last one proposed, so nothing is
	// replaced until every pattern has proposed.
	proposed, err := detection.Proposed(ctx, set, m)
	if m != nil {
		u := m.Usage()
		if r.Usage != nil {
			u = r.Usage.Plus(u)
		}
		r.Usage = &u
	}
	if err != nil {
		// The calls sent before the failure were charged, so their usage is kept.
		return nil, errors.Join(err, store.Save(d.Path, r))
	}
	// A set that left something out proposes nothing for the pattern it is
	// missing, so that pattern's items are kept rather than replaced.
	partial := len(set.Skipped()) > 0
	kept := make([]store.Recommendation, 0, len(r.Recommendations))
	for _, one := range r.Recommendations {
		if one.ItemID == "" || partial && !installed(set, one.PatternID) {
			kept = append(kept, one)
		}
	}
	kept = append(kept, proposed...)
	r.Recommendations = kept
	if err := store.Save(d.Path, r); err != nil {
		return nil, err
	}
	return r, nil
}

// installed reports whether a pattern is still in the set. A record whose
// pattern has gone is not carried into another run.
func installed(set *pack.Set, id string) bool {
	if set == nil {
		return false
	}
	_, ok := set.Pattern(id)
	return ok
}
