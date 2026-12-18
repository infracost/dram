package telemetry

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	a "github.com/infracost/analytics-go"
)

var camelCase = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*$`)

// The install's state goes with every event and has no catalog type, so its
// properties are held to the catalog's rules here.
func TestInstallStatePropertiesAreEnumsCountsOrBooleans(t *testing.T) {
	typ := reflect.TypeOf(InstallState{})
	for i := range typ.NumField() {
		f := typ.Field(i)
		if tag := f.Tag.Get("json"); !camelCase.MatchString(tag) {
			t.Errorf("InstallState.%s: property name %q is not camelCase", f.Name, tag)
		}
		switch f.Type.Kind() {
		case reflect.Bool, reflect.Int:
		case reflect.String:
			if f.Type.PkgPath() == "" {
				t.Errorf("InstallState.%s is free-form text: use a declared enum type", f.Name)
			}
		default:
			t.Errorf("InstallState.%s is a %s", f.Name, f.Type.Kind())
		}
	}
}

func TestBucketsAreInTheCatalog(t *testing.T) {
	now := time.Now()
	for _, d := range []time.Duration{0, 2 * time.Hour, 5 * time.Hour, 2 * 24 * time.Hour, 5 * 24 * time.Hour, 10 * 24 * time.Hour, 20 * 24 * time.Hour, 40 * 24 * time.Hour} {
		at := now.Add(-d)
		if s := a.DramRecommendationActionedSinceFirstSetup(SinceSetupOf(&at, now)); !s.Valid() {
			t.Errorf("SinceSetupOf %s = %q, not in the catalog", d, s)
		}
	}
	if s := a.DramRecommendationActionedSinceFirstSetup(SinceSetupOf(nil, now)); !s.Valid() {
		t.Errorf("SinceSetupOf nil = %q, not in the catalog", s)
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
