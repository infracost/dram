package cmds_test

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/infracost/dram/internal/cmds"
	"github.com/infracost/dram/internal/testutil"
)

var stamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})|\b\d{1,2} [A-Z][a-z]{2}, \d{2}:\d{2}\b`)

// runAllowError is run for commands that report problems through their exit
// status, such as doctor.
func (ws *workspace) runAllowError(t *testing.T, args ...string) string {
	t.Helper()
	cmd := cmds.Root()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(append([]string{"--state-dir", ws.state}, args...))
	_ = cmd.Execute()
	return stdout.String()
}

func TestCommandTextGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixtures use unix paths and a shell git wrapper")
	}
	ws := newWorkspace(t)
	ws.run(t, "config", "set", "limits.parallel_calls", "5")
	text := func(name, out string) {
		t.Helper()
		testutil.Golden(t, filepath.Join("testdata", name), stamp.ReplaceAllString(ws.scrub(out), "<TIME>"))
	}
	text("config-list.txt", ws.run(t, "config", "list", "--no-color"))
	text("schedule.txt", ws.run(t, "schedule", "--no-color"))
	text("run-preview.txt", ws.run(t, "run", "--preview", "--no-color", "--days", "30"))
	ws.run(t, "run", "--days", "30")
	text("doctor.txt", ws.runAllowError(t, "doctor", "--no-color"))
	// With a catalog endpoint set but down, stats prices with the seeded
	// catalog and says how old it is.
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	t.Cleanup(down.Close)
	t.Setenv("DRAM_CATALOG", down.URL)
	text("stats.txt", ws.run(t, "stats", "--no-color", "--since", "2026-08-01", "--until", "2026-09-30"))
}

// report reads only saved files: no HTTP request but its telemetry and no
// agent CLI, whatever its flags. run --preview opens no telemetry
// connection. Each command runs the built binary in its own process, so
// nothing loaded in memory can hide a fetch.
func TestReportMakesNoNetworkOrModelCalls(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixtures use unix paths and a shell git wrapper")
	}
	if goBin == "" {
		t.Skip("the go command is needed to build the binary")
	}
	bin := filepath.Join(t.TempDir(), "dram")
	build := exec.Command(goBin, "build", "-o", bin, "github.com/infracost/dram/cmd/dram")
	build.Env = append(os.Environ(), goEnv...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	ws := newWorkspace(t)
	var requests atomic.Int64
	var seen sync.Map
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		seen.Store(r.Method+" "+r.Host, true)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	var mu sync.Mutex
	events := []string{}
	var connections atomic.Int64
	sink := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body struct {
			Event string `json:"event"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		events = append(events, body.Event)
		mu.Unlock()
	}))
	sink.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			connections.Add(1)
		}
	}
	sink.Start()
	t.Cleanup(sink.Close)
	sent := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, events...)
	}
	env := []string{"HOME=" + ws.home, "USERPROFILE=" + ws.home, "XDG_CONFIG_HOME=" + filepath.Join(ws.home, ".config"), "PATH=" + ws.stubs, "TZ=UTC", "NO_COLOR=1", "DRAM_TELEMETRY_ENDPOINT=" + sink.URL}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		env = append(env, k+"="+server.URL)
	}
	exe := func(args ...string) {
		t.Helper()
		c := exec.Command(bin, append([]string{"--state-dir", ws.state}, args...)...)
		c.Env = env
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	exe("config", "set", "telemetry", "on")
	exe("run", "--days", "30")
	if requests.Load() == 0 {
		t.Fatal("the proxy saw no catalog request from run, so it would not see one from report either")
	}
	if got := strings.Join(sent(), ","); !strings.Contains(got, "dram-run-completed") {
		t.Fatalf("run sent %q", got)
	}
	requests.Store(0)
	seen.Clear()
	before := len(sent())
	reports := [][]string{{"report"}, {"report", "--json"}}
	for _, args := range reports {
		exe(args...)
	}
	if n := requests.Load(); n != 0 {
		hosts := []string{}
		seen.Range(func(k, _ any) bool { hosts = append(hosts, k.(string)); return true })
		t.Fatalf("report made %d proxied requests %v", n, hosts)
	}
	want := strings.TrimSuffix(strings.Repeat("dram-report-viewed,", len(reports)), ",")
	if got := strings.Join(sent()[before:], ","); got != want {
		t.Fatalf("report sent %q, want %q", got, want)
	}
	before = len(sent())
	if _, err := os.Stat(ws.marker); err == nil {
		b, _ := os.ReadFile(ws.marker)
		t.Fatalf("report executed an agent binary: %s", b)
	}
	connections.Store(0)
	for _, args := range [][]string{{"run", "--preview", "--days", "30"}} {
		exe(args...)
	}
	if n := connections.Load(); n != 0 || len(sent()) != before {
		t.Fatalf("--preview opened %d telemetry connections and sent %d events", n, len(sent())-before)
	}
}
