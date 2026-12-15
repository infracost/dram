package store

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// held_by and setup_read_at are additive: a run without them encodes as it
// did before, and one with them reads back the same.
func TestHeldByIsAdditive(t *testing.T) {
	bare, err := json.Marshal(Run{Recommendations: []Recommendation{{Status: Opportunity}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"held_by", "setup_read_at"} {
		if strings.Contains(string(bare), key) {
			t.Errorf("%s written for a run without it: %s", key, bare)
		}
	}

	held := Run{
		SchemaVersion:   SchemaVersion,
		SetupReadAt:     time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC),
		Recommendations: []Recommendation{{Status: Opportunity, HeldBy: []string{"deny-auto-approve"}}},
	}
	raw, err := json.Marshal(held)
	if err != nil {
		t.Fatal(err)
	}
	var back Run
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Recommendations[0].HeldBy, held.Recommendations[0].HeldBy) || !back.SetupReadAt.Equal(held.SetupReadAt) {
		t.Fatalf("round trip lost held_by: %s", raw)
	}
}
