package pipeline

import (
	"os"
	"testing"

	"github.com/infracost/dram/internal/catalog"
	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/testutil"
)

// M is a loosely typed report fixture.
type M = map[string]any

func TestMain(m *testing.M) {
	if err := os.Setenv(catalog.EnvVar, "off"); err != nil {
		panic(err)
	}
	// Tests that analyze without a state directory price with the fixture; a
	// run, report or stats prices with what its state directory has cached.
	catalogtest.Activate()
	testutil.Main(m)
}
