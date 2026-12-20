package pipeline

import (
	"context"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/tasks"
)

// History reads the agent histories into memory, priced with the cached
// catalog. It takes no lock, writes nothing and fetches nothing.
func (d *StateDir) History(ctx context.Context, cfg config.RunConfig) (*collected.Report, error) {
	catalog.Init(ctx, d.Path, catalog.Offline)
	_ = tasks.LoadSelfCallMarker(d.Path, false)
	return d.report(ctx, cfg)
}

// report reads the histories with the Active catalog.
func (d *StateDir) report(ctx context.Context, cfg config.RunConfig) (*collected.Report, error) {
	c, err := collect(ctx, cfg, parseCache{dir: d.parseCacheDir(), readOnly: true})
	if err != nil {
		return nil, err
	}
	return c.report(), nil
}
