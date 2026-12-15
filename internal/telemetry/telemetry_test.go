package telemetry

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// events lists one value of every event type.
func events() []Event {
	return []Event{SetupCompleted{}, RunCompleted{}, ReportViewed{}, LoggedIn{}, EvidenceViewed{}}
}

var (
	camelCase  = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*$`)
	eventNames = regexp.MustCompile(`^dram-[a-z]+(-[a-z]+)*$`)
)

func TestEveryPropertyIsAnEnumCountOrBoolean(t *testing.T) {
	names := map[string]bool{}
	for _, e := range events() {
		typ := reflect.TypeOf(e)
		if !eventNames.MatchString(e.Name()) || names[e.Name()] {
			t.Errorf("%s: event name %q is not a new kebab-case dram name", typ.Name(), e.Name())
		}
		names[e.Name()] = true
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			if !camelCase.MatchString(tag) {
				t.Errorf("%s.%s: property name %q is not camelCase", typ.Name(), f.Name, tag)
			}
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			switch ft.Kind() {
			case reflect.Bool, reflect.Int, reflect.Int64:
			case reflect.Float64:
				if !strings.HasSuffix(tag, "Usd") {
					t.Errorf("%s.%s is a float: only a USD amount may be one", typ.Name(), f.Name)
				}
			case reflect.String:
				if ft.PkgPath() == "" {
					t.Errorf("%s.%s is free-form text: use a declared enum type", typ.Name(), f.Name)
				}
			default:
				t.Errorf("%s.%s is a %s: properties are enums, counts, buckets and booleans only", typ.Name(), f.Name, ft.Kind())
			}
		}
	}
}

func TestEventsListsEveryEventType(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Name.Name != "Name" {
				continue
			}
			if id, ok := fn.Recv.List[0].Type.(*ast.Ident); ok {
				declared[id.Name] = true
			}
		}
	}
	listed := map[string]bool{}
	for _, e := range events() {
		listed[reflect.TypeOf(e).Name()] = true
	}
	if !reflect.DeepEqual(declared, listed) || len(listed) != 5 {
		t.Fatalf("events() lists %v, the package declares %v", listed, declared)
	}
}

func TestVersionOf(t *testing.T) {
	for in, want := range map[string]Version{"v1.2.3": "1.2.3", "0.3.0": "0.3.0", "0.3.0-12-gabc1234-dirty": VersionDev, "v0.1.0-preview.1": VersionDev, "dev": VersionDev, "/Users/pat/build": VersionDev} {
		if v := VersionOf(in); v != want {
			t.Errorf("VersionOf(%q) = %q, want %q", in, v, want)
		}
	}
}

func TestResolve(t *testing.T) {
	cases := []struct {
		setting string
		env     map[string]string
		want    Mode
	}{
		{"", nil, Unanswered},
		{"on", nil, On},
		{"off", nil, Off},
		{"on", map[string]string{EnvDoNotTrack: "1"}, Off},
		{"on", map[string]string{EnvDoNotTrack: "0"}, On},
		{"on", map[string]string{EnvTelemetry: "off"}, Off},
		{"", map[string]string{EnvTelemetry: "on"}, Unanswered},
	}
	for _, c := range cases {
		got := Resolve(c.setting, func(k string) string { return c.env[k] })
		if got.Mode != c.want {
			t.Errorf("Resolve(%q, %v) = %v, want %v", c.setting, c.env, got.Mode, c.want)
		}
	}
}

type collector struct {
	mu      sync.Mutex
	bodies  []map[string]any
	headers []http.Header
}

// server starts a collecting endpoint and returns its URL.
func (c *collector) server(t *testing.T) string {
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/event" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(b, &body); err != nil {
			t.Errorf("body %s: %v", b, err)
		}
		c.mu.Lock()
		c.bodies = append(c.bodies, body)
		c.headers = append(c.headers, r.Header.Clone())
		c.mu.Unlock()
	}))
	t.Cleanup(s.Close)
	return s.URL
}
