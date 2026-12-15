package cmds

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/infracost/dram/internal/blocks/history"
	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
	"github.com/infracost/dram/internal/store"
)

// executeIn runs the CLI with stdin, returning stdout and stderr.
func executeIn(t *testing.T, state, stdin string, args ...string) (string, string, error) {
	t.Helper()
	c := Root()
	var out, errOut bytes.Buffer
	c.SetOut(&out)
	c.SetErr(&errOut)
	c.SetIn(strings.NewReader(stdin))
	c.SetArgs(append([]string{"--state-dir", state}, args...))
	err := c.Execute()
	return out.String(), errOut.String(), err
}

// seedMatch saves one open item for the Claude account at root, with a skill
// signal and keywords, as a refresh would.
func seedMatch(t *testing.T, state, root string) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Hour)
	key := history.AccountOf(collected.SessionMeta{Source: config.Claude, Root: root}).Key
	item := store.Recommendation{ItemID: "rec-a", PackID: "infracost/recommend", PatternID: "infracost/recommend", Kind: "skill", Name: "Fork the review skill", AccountKey: key, Status: store.Opportunity, Signal: &store.Signal{Type: "skill", Value: "review"}}
	c := &propose.Candidates{RefreshedAt: &at, Items: map[string]*propose.Candidate{}}
	if err := propose.SaveCandidates(state, c); err != nil {
		t.Fatal(err)
	}
	// Keywords are written as the proposal call's answer saves them.
	raw, err := os.ReadFile(filepath.Join(state, "recommendation-candidates.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["items"] = map[string]any{"rec-a": map[string]any{"proposal": map[string]any{"keywords": []string{"diff review", "nitpicks"}}, "item": item, "verified": true}}
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(filepath.Join(state, "recommendation-candidates.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	run := &store.Run{SchemaVersion: store.SchemaVersion, ID: store.NewID(at), StartedAt: at, FinishedAt: at, Recommendations: []store.Recommendation{item}}
	if err := store.Save(state, run); err != nil {
		t.Fatal(err)
	}
}

func TestRecsMatchPointsAPromptAtAnOpenItem(t *testing.T) {
	home := isolateHome(t)
	root := filepath.Join(home, ".claude-work")
	state := filepath.Join(t.TempDir(), "state")
	seedMatch(t, state, root)
	before := hashTree(t, state)

	tests := []struct {
		name, stdin, account string
		args                 []string
		want, by             string
	}{
		{"slash command", "the diff", root, []string{"--skill", "review"}, "rec-a", propose.MatchBySignal},
		{"keywords", "a diff review without nitpicks", root, nil, "rec-a", propose.MatchByKeywords},
		{"no match", "hello there", root, nil, "", ""},
		{"another account", "the diff", filepath.Join(home, ".claude"), []string{"--skill", "review"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLAUDE_CONFIG_DIR", tt.account)
			args := append([]string{"recs", "match", "--json", "--cwd", home}, tt.args...)
			out, _, err := executeIn(t, state, tt.stdin, args...)
			if err != nil {
				t.Fatal(err)
			}
			var m propose.Match
			if err := json.Unmarshal([]byte(out), &m); err != nil {
				t.Fatalf("%q: %v", out, err)
			}
			id := ""
			if m.Item != nil {
				id = m.Item.ItemID
			}
			if id != tt.want || m.By != tt.by {
				t.Fatalf("got %q by %q, want %q by %q", id, m.By, tt.want, tt.by)
			}
			if tt.want == "" && strings.TrimSpace(out) != `{"item":null}` {
				t.Fatalf("no match printed %q", out)
			}
		})
	}
	if hashTree(t, state) != before {
		t.Fatal("match changed the state directory")
	}
}

func TestRecsMatchFindsTheAccountThroughASymlinkOrTilde(t *testing.T) {
	home := isolateHome(t)
	root := filepath.Join(home, ".claude-work")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	roots := config.HistoryRoots(nil)
	want := history.AccountOf(collected.SessionMeta{Source: config.Claude, Root: root}).Key
	for _, dir := range []string{root, link, "~/.claude-work", root + "/"} {
		if got := claudeAccount(roots, dir); got != want {
			t.Errorf("%s: got %q, want %q", dir, got, want)
		}
	}
	if got := claudeAccount(roots, t.TempDir()); got != "" {
		t.Errorf("a directory no root covers got %q", got)
	}
}

func TestRecsMatchFailsForAnAccountNoLocationCovers(t *testing.T) {
	home := isolateHome(t)
	state := filepath.Join(t.TempDir(), "state")
	seedMatch(t, state, filepath.Join(home, ".claude-work"))
	mustExecute(t, state, "config", "set", "agents.claude.locations", filepath.Join(home, ".claude-work"))
	other := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	_, _, err := executeIn(t, state, "the diff", "recs", "match", "--json", "--skill", "review")
	if err == nil || !strings.Contains(err.Error(), other) {
		t.Fatalf("got %v, want an error naming %s", err, other)
	}
}

func TestRecsMatchNeverPrintsThePrompt(t *testing.T) {
	home := isolateHome(t)
	root := filepath.Join(home, ".claude-work")
	state := filepath.Join(t.TempDir(), "state")
	seedMatch(t, state, root)
	if err := os.WriteFile(filepath.Join(state, "recommendation-statuses.json"), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	const secret = "my secret prompt text"
	out, errOut, err := executeIn(t, state, secret, "recs", "match", "--debug")
	if err == nil {
		t.Fatal("a status file it can't read is an error")
	}
	if strings.Contains(out+errOut+err.Error(), secret) {
		t.Fatalf("the prompt was printed: %q %q %v", out, errOut, err)
	}
}
