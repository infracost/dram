package collected

import (
	"encoding/json"
	"testing"
)

func TestLargeTokenCountsRoundTrip(t *testing.T) {
	raw := `{"fresh_input_tokens":9007199254740993,"model":"m","ref":null,"status":"estimated","usage_id":"u"}`
	var row CostRow
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(row); string(b) != raw {
		t.Fatal(string(b))
	}
}
