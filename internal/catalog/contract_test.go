package catalog

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/testutil"
)

type bookArg struct {
	Currency           string                     `json:"currency"`
	AsOf               string                     `json:"as_of"`
	Scenario           string                     `json:"scenario"`
	Assumptions        []string                   `json:"assumptions"`
	CatalogDataVersion map[string]string          `json:"catalog_data_version"`
	CatalogSource      string                     `json:"catalog_source"`
	CatalogSHA256      string                     `json:"catalog_response_sha256"`
	Models             map[string]*collected.Rate `json:"models"`
	Unavailable        bool                       `json:"unavailable"`
}

// decodeArg reads a contract argument into a typed value.
func decodeArg(arg, out any) error {
	b, err := json.Marshal(arg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func TestContract(t *testing.T) {
	testutil.Contract(t, "testdata/contract.json", func(op string, a []any) (any, error) {
		switch op {
		case "estimate_record":
			var u collected.Usage
			var r *collected.Rate
			if err := decodeArg(a[0], &u); err != nil {
				return nil, err
			}
			if err := decodeArg(a[1], &r); err != nil {
				return nil, err
			}
			return EstimateRecord(u, r), nil
		case "estimate":
			var usage []collected.Usage
			var b bookArg
			if err := decodeArg(a[0], &usage); err != nil {
				return nil, err
			}
			if err := decodeArg(a[1], &b); err != nil {
				return nil, err
			}
			return Estimate(usage, RateBook(b))
		}
		return nil, fmt.Errorf("unknown contract operation %s", op)
	})
}
