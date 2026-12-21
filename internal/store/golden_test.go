package store

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The golden runs decode into Run and encode back to the same bytes, key
// order included: what a reader parses is what a run wrote.
func TestGoldenRunsRoundTrip(t *testing.T) {
	dir := filepath.Join("..", "cmds", "testdata")
	paths, _ := filepath.Glob(filepath.Join(dir, "*.golden.json"))
	if len(paths) == 0 {
		t.Fatal("no golden runs")
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path) // #nosec G304 -- golden file under testdata
		if err != nil {
			t.Fatal(err)
		}
		var r Run
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(path, err)
		}
		// The goldens write a temp path as <TMP>, which Marshal would escape.
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(r); err != nil {
			t.Fatal(err)
		}
		got := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
		var want bytes.Buffer
		if err := json.Compact(&want, raw); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want.Bytes()) {
			t.Errorf("%s does not round-trip:\ngot  %s\nwant %s", path, got, want.String())
		}
	}
}
