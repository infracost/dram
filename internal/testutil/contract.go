package testutil

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// Contract runs JSON contract cases: each case names an operation, its
// arguments and the complete expected result (or an error). Each package
// keeps the cases for the operations it owns in testdata/contract.json and
// maps operation names to its functions. Contract calls every case in the file at path and compares the complete JSON
// result.
func Contract(t *testing.T, path string, call func(op string, args []any) (any, error)) {
	t.Helper()
	raw, err := os.ReadFile(path) // #nosec G304 -- test fixture path
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string `json:"name"`
		Op       string `json:"op"`
		Args     []any  `json:"args"`
		Expected any    `json:"expected"`
		Error    string `json:"error"`
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name+"/"+c.Op, func(t *testing.T) {
			got, err := call(c.Op, c.Args)
			if c.Error != "" {
				if err == nil {
					t.Fatal("expected rejection")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var actual any
			_ = json.Unmarshal(b, &actual)
			if !reflect.DeepEqual(actual, c.Expected) {
				want, _ := json.MarshalIndent(c.Expected, "", "  ")
				t.Fatalf("result differs\ngot %s\nwant %s", b, want)
			}
		})
	}
}
