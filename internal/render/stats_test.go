package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
)

func TestStatsSaysWhenThereIsNoPriceCatalog(t *testing.T) {
	for unavailable, want := range map[bool]string{
		false: "3 usage records have no published price",
		true:  "3 usage records are not counted: the price catalog is unavailable",
	} {
		var b bytes.Buffer
		if err := Stats(&b, &collected.Stats{UnpricedRecords: 3, CatalogUnavailable: unavailable}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), want) {
			t.Errorf("catalog unavailable %v: %q", unavailable, b.String())
		}
	}
}
