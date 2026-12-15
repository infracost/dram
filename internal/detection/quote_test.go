package detection

import (
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/checks"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/store"
	"github.com/stretchr/testify/assert"
)

func TestAQuoteThatDoesNotMatchItsSourceIsCleared(t *testing.T) {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	q := quotes{
		byID: map[string]*collected.Evidence{
			"prompt": {ID: "prompt", Prompt: true, Text: "ship it", Timestamp: at},
			"agent":  {ID: "agent", Text: "ship it", Timestamp: at},
		},
		window: store.Window{Start: at.Add(-time.Hour), End: at.Add(time.Hour)},
	}
	found := []checks.Occurrence{
		{AskedID: "prompt", Asked: "ship it"},
		{AskedID: "agent", Asked: "ship it"},
		{AskedID: "prompt", Asked: "ship it now"},
		{AskedID: "gone", Asked: "ship it"},
		{},
	}
	assert.Equal(t, 3, q.check(found))
	assert.Len(t, found, 5, "every case stays")
	assert.Equal(t, "ship it", found[0].Asked)
	for _, o := range found[1:] {
		assert.Empty(t, o.Asked)
	}
}

// A window with no end is open-ended, as the propose check reads it.
func TestAWindowWithNoEndClearsNoQuote(t *testing.T) {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	q := quotes{
		byID:   map[string]*collected.Evidence{"prompt": {ID: "prompt", Prompt: true, Text: "ship it", Timestamp: at}},
		window: store.Window{Start: at.Add(-time.Hour)},
	}
	assert.Zero(t, q.check([]checks.Occurrence{{AskedID: "prompt", Asked: "ship it"}}))
}
