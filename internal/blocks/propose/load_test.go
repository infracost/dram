package propose

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCandidatesFromBeforeTheRenameKeepTheirItemID(t *testing.T) {
	dir := t.TempDir()
	// The id was the item's own key before the rename, and the map is still
	// keyed by it, so verify can rebuild the record around it.
	old := `{"items":{"rec-a":{"proposal":{"kind":"script","title":"A prs script"},"item":{"id":"rec-a","account_key":"claude"},"citations":["S1:p1"],"verified":true}},"calls":{}}`
	if err := os.WriteFile(filepath.Join(dir, "recommendation-candidates.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadCandidates(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Items[itemKey(shipped(), "rec-a")]; got == nil || got.Item.ItemID != "rec-a" || got.Item.AccountKey != "claude" {
		t.Fatalf("an old candidate loaded without its id: %+v", c.Items)
	}
	if v := c.Verified(shipped()); len(v) != 1 || v[0].ItemID != "rec-a" {
		t.Fatalf("a verified item with no id would be listed as a code record: %+v", v)
	}
}

func TestANilCandidateIsDropped(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "recommendation-candidates.json"), []byte(`{"items":{"rec-a":null}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadCandidates(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Items) != 0 || len(c.Verified(shipped())) != 0 {
		t.Fatalf("a nil candidate was kept: %+v", c.Items)
	}
}
