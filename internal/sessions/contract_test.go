package sessions

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/testutil"
)

// arg reads a contract case argument as T.
func arg[T any](v any) T {
	var out T
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &out)
	return out
}

func TestContract(t *testing.T) {
	testutil.Contract(t, "testdata/contract.json", func(op string, a []any) (any, error) {
		switch op {
		case "norm":
			native := arg[json.RawMessage](a[0])
			if arg[string](a[1]) == "claude" {
				return arg[claudeUsage](native).tokens(), nil
			}
			return codexTokens(native), nil
		case "cumulative_delta":
			var previous *tokenCounts
			if a[1] != nil {
				previous = ptr(arg[tokenCounts](a[1]))
			}
			d, s := delta(arg[tokenCounts](a[0]), previous)
			return []any{d, s}, nil
		case "classify":
			return classify(arg[string](a[0])), nil
		case "intent":
			return Intent(arg[string](a[0])), nil
		case "parse":
			raw, e := base64.StdEncoding.DecodeString(arg[string](a[2]))
			if e != nil {
				return nil, e
			}
			limit := int64(-1)
			if a[3] != nil {
				limit = arg[int64](a[3])
			}
			r, e := Parse(bytes.NewReader(raw), arg[string](a[0]), arg[string](a[1]), limit)
			r.MeasureContext(catalogtest.Catalog(t).ContextWindow)
			return r, e
		}
		return nil, fmt.Errorf("unknown contract operation %s", op)
	})
}
