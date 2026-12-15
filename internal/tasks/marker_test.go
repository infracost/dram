package tasks

import (
	"strings"
	"testing"
)

func TestEachInstallHasItsOwnSelfCallMarker(t *testing.T) {
	t.Cleanup(func() { marker.Store(nil) })
	one, two := t.TempDir(), t.TempDir()
	if err := LoadSelfCallMarker(one, false); err != nil || SelfCallMarker() != markerPrefix+"UNSET" {
		t.Fatalf("a read-only load saves nothing: %q, %v", SelfCallMarker(), err)
	}
	if err := LoadSelfCallMarker(one, true); err != nil {
		t.Fatal(err)
	}
	first := SelfCallMarker()
	if err := LoadSelfCallMarker(two, true); err != nil {
		t.Fatal(err)
	}
	if SelfCallMarker() == first || !strings.HasPrefix(first, markerPrefix) {
		t.Fatalf("a prompt can't guess another install's marker: %q, %q", first, SelfCallMarker())
	}
	if err := LoadSelfCallMarker(one, true); err != nil || SelfCallMarker() != first {
		t.Fatalf("an install keeps its marker: %q, %v", SelfCallMarker(), err)
	}
}
