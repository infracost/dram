// Package catalogtest gives tests a fixed price catalog: the few models they
// use, in the format of the catalog cache file.
package catalogtest

import (
	"context"
	_ "embed"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/infracost/dram/internal/catalog"
)

//go:embed testdata/cost-dev-models.json
var fixture []byte

// Catalog is the fixture catalog.
func Catalog(t testing.TB) *catalog.Catalog {
	t.Helper()
	c, err := catalog.Decode(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Activate makes the fixture the Active catalog, for a package whose tests
// price without a state directory. Call it from TestMain.
func Activate() {
	dir, err := os.MkdirTemp("", "catalogtest")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := write(dir, fixture); err != nil {
		panic(err)
	}
	if c := catalog.Init(context.Background(), dir, catalog.Offline); c.Origin() != catalog.OriginCache {
		panic("catalogtest: the fixture did not load")
	}
}

// Seed caches the fixture catalog in stateDir, so a run that does not fetch
// prices with it.
func Seed(t testing.TB, stateDir string) {
	t.Helper()
	if err := write(stateDir, fixture); err != nil {
		t.Fatal(err)
	}
}

// SeedAt caches the fixture catalog in stateDir as if taken at takenAt.
func SeedAt(t testing.TB, stateDir string, takenAt time.Time) {
	t.Helper()
	c := Catalog(t)
	c.TakenAt = takenAt
	b, err := c.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := write(stateDir, b); err != nil {
		t.Fatal(err)
	}
}

// write caches the catalog bytes b in dir.
func write(dir string, b []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, catalog.CacheFile), b, 0o600)
}
