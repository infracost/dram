// Package testutil holds helpers shared by tests: golden files, contract
// cases, an isolated git environment, time zones and loose JSON. It imports
// only the standard library, so any package's tests can use it.
package testutil

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

func init() {
	if !testing.Testing() {
		panic("test package imported in production code")
	}
}

// Update is the -update flag, which rewrites golden files instead of
// comparing against them.
var Update = flag.Bool("update", false, "rewrite the golden files")

// Golden checks got against the file at path, or rewrites the file with -update.
func Golden(t testing.TB, path, got string) {
	t.Helper()
	if *Update {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path) // #nosec G304 -- golden file under testdata
	if err != nil {
		t.Fatalf("%v; run go test with -update", err)
	}
	if string(want) != got {
		_ = os.WriteFile(path+".actual", []byte(got), 0o600)
		t.Fatalf("%s differs; wrote %s.actual (review the diff, then run with -update)", path, path)
	}
}
