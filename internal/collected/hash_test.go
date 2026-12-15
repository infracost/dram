package collected

import "testing"

func TestFingerprintIgnoresKeyOrder(t *testing.T) {
	want := Fingerprint(map[string]any{"a": 1, "b": map[string]any{"x": "<&>", "y": []any{"é"}}})
	for range 20 {
		if got := Fingerprint(map[string]any{"b": map[string]any{"y": []any{"é"}, "x": "<&>"}, "a": 1}); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	if got := Encode(map[string]any{"b": "<&>", "a": nil}); got != `{"a":null,"b":"<&>"}` {
		t.Fatal(got)
	}
	if Fingerprint(func() {}) != "" {
		t.Fatal("a value that does not encode has no fingerprint")
	}
}
