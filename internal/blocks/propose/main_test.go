package propose

import (
	"os"
	"sync"
	"testing"

	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/pack"
	"github.com/infracost/dram/internal/status"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/packs"
)

func TestMain(m *testing.M) {
	catalogtest.Activate()
	os.Exit(m.Run())
}

// The shipped pack's other kind ids, which the CLI has no rule for.
const (
	kindInstructions = "instructions"
	kindNewSkill     = "new-skill"
	kindScript       = "script"
	kindHook         = "hook"
	kindSetting      = "setting"
	kindModel        = "model"
)

// shipped is the recommend pattern's own configuration, read the way an
// install reads it, so the tests are held to the vocabulary and thresholds
// the pack ships rather than a copy of them in Go.
var shipped = sync.OnceValue(func() Config {
	set, err := pack.LoadSet(packs.FS(), packs.Roots)
	if err != nil {
		panic(err)
	}
	pat, ok := set.Pattern("infracost/recommend")
	if !ok {
		panic("the recommend pattern is not embedded")
	}
	return ConfigFrom(pat)
})

// itemKey is how the candidates file keys one of cfg's items.
func itemKey(cfg Config, id string) string {
	return status.Key(store.Recommendation{PackID: cfg.PackID, PatternID: cfg.PatternID, ItemID: id})
}

// shippedConfigs is the recommend pattern on its own, as a list reads it.
func shippedConfigs() Configs { return Configs{shipped().PatternID: shipped()} }
