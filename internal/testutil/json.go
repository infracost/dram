package testutil

import (
	"bytes"
	"encoding/json"
	"testing"
)

// Decode is the T that m encodes to as JSON.
func Decode[T any](t testing.TB, m any) *T {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

// ToMap is v as a loosely typed JSON object, numbers kept as json.Number. It
// is empty when v encodes to something other than an object, and panics if v
// does not encode.
func ToMap(v any) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var decoded any
	if err := d.Decode(&decoded); err != nil {
		panic(err)
	}
	if m, ok := decoded.(map[string]any); ok && m != nil {
		return m
	}
	return map[string]any{}
}
