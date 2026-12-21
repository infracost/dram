package cmds_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/catalog/catalogtest"
	"github.com/infracost/dram/internal/cmds"
	"github.com/infracost/dram/internal/store"
	"github.com/infracost/dram/internal/tasks"
	"github.com/infracost/dram/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rootWidth = 100

// net/http reads the proxy settings once per process, and the package's other
// tests make requests before these run, so the closed proxy that keeps the
// golden runs off the network is set before any test starts.
func init() {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	proxy := "http://" + l.Addr().String()
	if err := l.Close(); err != nil {
		panic(err)
	}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if err := os.Setenv(k, proxy); err != nil {
			panic(err)
		}
	}
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		if err := os.Unsetenv(k); err != nil {
			panic(err)
		}
	}
}

// goBin is the go command found on PATH, and goEnv the toolchain's cache and
// module settings. Both are read when the package initializes, before
// TestMain moves HOME, so building the binary reuses the developer's cache.
var goBin, goEnv = toolchain()

func toolchain() (string, []string) {
	bin, _ := exec.LookPath("go")
	var env []string
	if out, err := exec.Command(bin, "env", "GOCACHE", "GOMODCACHE", "GOPATH").Output(); bin != "" && err == nil {
		values := strings.Split(strings.TrimSpace(string(out)), "\n")
		for i, k := range []string{"GOCACHE", "GOMODCACHE", "GOPATH"} {
			if i < len(values) {
				env = append(env, k+"="+strings.TrimSpace(values[i]))
			}
		}
	}
	return bin, env
}

type workspace struct {
	home, state, repoA, repoB, stubs, marker string
	shas                                     map[string]string
}

func TestReportGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixtures use unix paths and a shell git wrapper")
	}
	ws := newWorkspace(t)
	run := ws.scrub(ws.run(t, "run", "--json", "--no-color", "--days", "30"))
	testutil.Golden(t, filepath.Join("testdata", "unreviewed.golden.json"), run)
	saved := ws.scrub(ws.run(t, "report", "--json"))
	if got, want := saved, run; got != want {
		t.Fatalf("report does not show the run that was saved:\n%s", firstDiff(got, want))
	}

	if _, err := os.Stat(ws.marker); err == nil {
		b, _ := os.ReadFile(ws.marker)
		t.Fatalf("an agent binary was executed: %s", b)
	}
}

func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range min(len(g), len(w)) {
		if g[i] != w[i] {
			return fmt.Sprintf("line %d:\n got %s\nwant %s", i+1, g[i], w[i])
		}
	}
	return fmt.Sprintf("lengths %d and %d", len(g), len(w))
}

func newWorkspace(t *testing.T) *workspace {
	t.Helper()
	return newWorkspaceFor(t, "testdata", (*workspace).buildRepos)
}

// fixtureMarker is the self-call marker the fixtures' state directory holds.
const fixtureMarker = "DRAM_ANALYSIS_00000000000000000000000000000001"

func newWorkspaceFor(t *testing.T, fixtures string, build func(*workspace, *testing.T)) *workspace {
	t.Helper()
	// t.TempDir names the directory after the test, which with macOS's long
	// temp path can leave no room to pad; a short fixed prefix always fits.
	tmp, err := os.MkdirTemp("", "golden")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		t.Fatal(err)
	}
	if len(tmp) >= rootWidth-2 {
		t.Fatalf("temp dir %q is too long to pad to %d characters", tmp, rootWidth)
	}
	root := filepath.Join(tmp, strings.Repeat("p", rootWidth-len(tmp)-1))
	ws := &workspace{
		home:   filepath.Join(root, "home"),
		state:  filepath.Join(root, "state"),
		repoA:  filepath.Join(root, "repos", "repo-a"),
		repoB:  filepath.Join(root, "repos", "repo-b"),
		stubs:  filepath.Join(root, "bin"),
		marker: filepath.Join(root, "agent-was-executed"),
		shas:   map[string]string{},
	}
	for _, d := range []string{ws.home, ws.stubs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ws.installStubs(t)
	catalogtest.Seed(t, ws.state)
	// The fixtures' self-call sessions open with this install's marker.
	if err := os.WriteFile(filepath.Join(ws.state, tasks.MarkerFile), []byte(fixtureMarker+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A refresh just now, so a run here proposes nothing: these tests hold
	// the output fixed and must reach no agent.
	refreshed := time.Now().UTC()
	if err := propose.SaveCandidates(ws.state, &propose.Candidates{RefreshedAt: &refreshed}); err != nil {
		t.Fatal(err)
	}
	build(ws, t)
	ws.copyFixtures(t, fixtures)
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })

	t.Setenv("HOME", ws.home)
	t.Setenv("USERPROFILE", ws.home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("PATH", ws.stubs)
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TZ", "UTC")
	// No golden test reaches cost.dev: the seeded catalog prices everything.
	t.Setenv("DRAM_CATALOG", "off")
	unset := []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "COPILOT_HOME", "DRAM_ENGINE_DIR", "NO_PROXY", "no_proxy", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GITHUB_TOKEN", "GH_TOKEN"}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "COPILOT_") {
			unset = append(unset, k)
		}
	}
	for _, k := range unset {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	proxy := "http://" + closedPort(t)
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(k, proxy)
	}
	return ws
}

func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func (ws *workspace) installStubs(t *testing.T) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is required")
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(ws.stubs, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("git", "exec '"+git+"' \"$@\"\n")
	for _, agent := range []string{"claude", "codex", "copilot"} {
		write(agent, "echo "+agent+" \"$@\" >> '"+ws.marker+"'\nexit 99\n")
	}
	for _, scheduler := range []string{"systemctl", "crontab", "launchctl", "schtasks"} {
		write(scheduler, "exit 1\n")
	}
}

func (ws *workspace) git(t *testing.T, dir, date string, args ...string) string {
	t.Helper()
	cmd := exec.Command(filepath.Join(ws.stubs, "git"), args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + ws.stubs, "HOME=" + ws.home, "XDG_CONFIG_HOME=" + filepath.Join(ws.home, ".config"),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture Author", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture Author", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (ws *workspace) commit(t *testing.T, dir, date, file, content, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ws.git(t, dir, date, "add", file)
	ws.git(t, dir, date, "commit", "-q", "-m", message)
	return ws.git(t, dir, date, "rev-parse", "HEAD")
}

func (ws *workspace) buildRepos(t *testing.T) {
	t.Helper()
	for _, dir := range []string{ws.repoA, ws.repoB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		ws.git(t, dir, "2026-09-01T09:00:00Z", "init", "-q", "-b", "main")
		ws.git(t, dir, "2026-09-01T09:00:00Z", "config", "user.email", "fixture@example.invalid")
		ws.git(t, dir, "2026-09-01T09:00:00Z", "config", "user.name", "Fixture Author")
	}
	ws.commit(t, ws.repoA, "2026-09-01T09:00:00Z", "parser.go", "package repoa\n", "Initial parser")
	ws.git(t, ws.repoA, "2026-09-10T09:00:00Z", "checkout", "-q", "-b", "feature/parse-limits")
	ws.shas["SHA_A1"] = ws.commit(t, ws.repoA, "2026-09-10T09:05:35Z", "parser.go", "package repoa\n\ntype Options struct{ Limit int }\n", "Add parser input limit")
	ws.git(t, ws.repoA, "2026-09-10T09:06:00Z", "checkout", "-q", "main")
	ws.git(t, ws.repoA, "2026-09-10T09:06:00Z", "merge", "-q", "--ff-only", "feature/parse-limits")
	ws.git(t, ws.repoA, "2026-09-10T16:00:00Z", "checkout", "-q", "feature/parse-limits")
	ws.shas["SHA_A2"] = ws.commit(t, ws.repoA, "2026-09-10T16:02:22Z", "validate.go", "package repoa\n\nfunc Validate(b []byte) bool { return len(b) > 0 }\n", "Validate empty parser input")

	ws.commit(t, ws.repoB, "2026-09-01T09:00:00Z", "uploader.go", "package export\n", "Initial uploader")
	ws.shas["SHA_B1"] = ws.commit(t, ws.repoB, "2026-09-11T10:03:22Z", "uploader.go", "package export\n\nfunc Upload() error { return nil }\n", "Retry transient upload errors")
}

func (ws *workspace) copyFixtures(t *testing.T, fixtures string) {
	t.Helper()
	replacer := []string{"{{REPO_A}}", ws.repoA, "{{REPO_B}}", ws.repoB}
	for k, v := range ws.shas {
		replacer = append(replacer, "{{"+k+"}}", v[:7])
	}
	r := strings.NewReplacer(replacer...)
	dest := map[string]string{"claude": ".claude", "codex": ".codex", "copilot": ".copilot"}
	projects := strings.NewReplacer("/REPO_A/", "/"+claudeProject(ws.repoA)+"/", "/REPO_B/", "/"+claudeProject(ws.repoB)+"/")
	ws.copyTree(t, filepath.Join(fixtures, "sources"), ws.home, func(rel string) string {
		parts := strings.SplitN(rel, "/", 2)
		if d, ok := dest[parts[0]]; ok {
			rel = d + "/" + parts[1]
		}
		return projects.Replace(rel)
	}, r)
}

func claudeProject(dir string) string {
	return nonAlnum.ReplaceAllString(dir, "-")
}

func (ws *workspace) copyTree(t *testing.T, src, dst string, rename func(string) string, r *strings.Replacer) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		rel = filepath.FromSlash(rename(filepath.ToSlash(rel)))
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, []byte(r.Replace(string(b))), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (ws *workspace) run(t *testing.T, args ...string) string {
	t.Helper()
	cmd := cmds.Root()
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(append([]string{"--state-dir", ws.state}, args...))
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\nstderr: %s", err, stderr.String())
	}
	return stdout.String()
}

var (
	nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]`)
	digest   = regexp.MustCompile(`("sha256": ")[0-9a-f]{64}`)
	repoID   = regexp.MustCompile(`("repo_id": ")[0-9a-f]{12}"`)
	gitID    = regexp.MustCompile(`git:[0-9a-f]{12}:`)
	runID    = regexp.MustCompile(`"id": "\d{8}T\d{6}Z-[0-9a-f]{8}"`)
	runStamp = regexp.MustCompile(`("(?:started_at|finished_at|setup_read_at)": ")[^"]+"`)
)

func (ws *workspace) scrub(s string) string {
	root := filepath.Dir(ws.home)
	s = strings.ReplaceAll(s, claudeProject(root), "<TMP_PROJECT>")
	s = strings.ReplaceAll(s, root, "<TMP>")
	s = digest.ReplaceAllString(s, "${1}<SCRUBBED>")
	s = repoID.ReplaceAllString(s, `${1}<SCRUBBED>"`)
	s = gitID.ReplaceAllString(s, "git:<SCRUBBED>:")
	s = runID.ReplaceAllString(s, `"id": "20260101T000000Z-00000000"`)
	s = runStamp.ReplaceAllString(s, "${1}2026-01-01T00:00:00Z\"")
	return s
}

// An installed pack's kind reaches run --json through the registry, not only
// through a set built in a test.
func TestRunJSONNamesAnInstalledPacksKind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixtures use unix paths and a shell git wrapper")
	}
	ws := newWorkspace(t)
	at := filepath.Join(ws.state, "packs", "infracost", "iac")
	require.NoError(t, os.MkdirAll(filepath.Dir(at), 0o750))
	require.NoError(t, os.CopyFS(at, os.DirFS(filepath.Join("..", "..", "packs", "iac"))))
	require.NoError(t, os.WriteFile(filepath.Join(ws.state, "packs.json"), []byte(`{
      "installed": [{"id":"infracost/iac","repo":"github.com/infracost/packs","ref":"main","sha":"336cc8f",
        "version":"0.3.0","installed":"2026-11-23T09:00:00Z"}]
    }`), 0o600))

	var run store.Run
	require.NoError(t, json.Unmarshal([]byte(ws.run(t, "run", "--json", "--no-color", "--days", "30")), &run))
	kinds := map[string]string{}
	for _, p := range run.Packs {
		kinds[p.ID] = p.Kind
	}
	assert.Equal(t, "installed", kinds["infracost/iac"])
}
