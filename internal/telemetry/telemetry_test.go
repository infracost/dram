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
	return []Event{SetupCompleted{}, RunCompleted{}, ReportViewed{}, LoggedIn{}, EvidenceViewed{}, RecommendationActioned{}, RecommendationCreated{}, RecommendationChecked{}, RecommendationMeasured{}, RecommendationsViewed{}, HintSeen{},
		SetupFailed{}, ScheduleChanged{}, PackChanged{}, TurnedOff{}}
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
		checkProperties(t, typ)
	}
	// The install's state goes with every event, so it follows the same rules.
	checkProperties(t, reflect.TypeOf(InstallState{}))
}

// checkAgentProperties holds each agent's flattened properties to the same
// rules: a camelCase name for every agent, and the field types allowed.
func checkAgentProperties(t *testing.T) {
	t.Helper()
	typ := reflect.TypeOf(AgentUsage{})
	for i := range typ.NumField() {
		f := typ.Field(i)
		for _, a := range append(agentNames, AgentOther) {
			if name := string(a) + f.Tag.Get("json"); !camelCase.MatchString(name) {
				t.Errorf("AgentUsage.%s: property name %q is not camelCase", f.Name, name)
			}
		}
		switch f.Type.Kind() {
		case reflect.Int, reflect.Int64:
		case reflect.Float64:
			if !strings.HasSuffix(f.Tag.Get("json"), "Usd") {
				t.Errorf("AgentUsage.%s is a float: only a USD amount may be one", f.Name)
			}
		default:
			t.Errorf("AgentUsage.%s is a %s: counts only", f.Name, f.Type.Kind())
		}
	}
}

func checkProperties(t *testing.T, typ reflect.Type) {
	t.Helper()
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		if f.Type == reflect.TypeOf(ByAgent{}) {
			checkAgentProperties(t)
			continue
		}
		if f.Anonymous {
			checkProperties(t, f.Type)
			continue
		}
		if !camelCase.MatchString(tag) {
			t.Errorf("%s.%s: property name %q is not camelCase", typ.Name(), f.Name, tag)
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice {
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
	if !reflect.DeepEqual(declared, listed) || len(listed) != 15 {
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

func TestInstallSourceOf(t *testing.T) {
	cases := []struct {
		in   string
		want InstallSource
	}{{"", ""}, {" Docs\n", "docs"}, {"plugin-marketplace", "plugin-marketplace"}, {"-docs", SourceOther}, {"a b", SourceOther}, {strings.Repeat("a", 33), SourceOther}}
	for _, c := range cases {
		if got := InstallSourceOf(c.in); got != c.want {
			t.Errorf("InstallSourceOf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestClientOf(t *testing.T) {
	cases := []struct {
		in   string
		want Client
	}{{"", ClientCLI}, {"cli", ClientCLI}, {"  Claude-Code\n", ClientClaudeCode}, {"cursor", ClientOther}}
	for _, c := range cases {
		if got := ClientOf(c.in); got != c.want {
			t.Errorf("ClientOf(%q) = %q, want %q", c.in, got, c.want)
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
		{"", map[string]string{EnvTelemetry: "off"}, Off},
		{"", map[string]string{EnvDoNotTrack: "true"}, Off},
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
