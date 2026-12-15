package agent

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/collected"
	"github.com/infracost/dram/internal/config"
)

func TestTokensOfNormalizesEachAgentsUsage(t *testing.T) {
	for _, c := range []struct {
		name, agent, usage string
		want               collected.CallTokens
	}{
		{"claude adds cache beside input", "claude", `{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":100,"cache_creation_input_tokens":20}`, collected.CallTokens{Input: 130, CachedInput: 100, CacheWrite: 20, Output: 5, Known: true}},
		{"codex cache is inside input", "codex", `{"input_tokens":100,"cached_input_tokens":40,"output_tokens":7}`, collected.CallTokens{Input: 100, CachedInput: 40, Output: 7, Known: true}},
		{"details form", "copilot", `{"input_tokens":50,"output_tokens":1,"input_tokens_details":{"cached_tokens":10,"cache_write_tokens":5}}`, collected.CallTokens{Input: 50, CachedInput: 10, CacheWrite: 5, Output: 1, Known: true}},
		{"missing output", "codex", `{"input_tokens":10}`, collected.CallTokens{}},
		{"cache beyond input", "codex", `{"input_tokens":10,"cached_input_tokens":11,"output_tokens":1}`, collected.CallTokens{}},
		{"not a number", "codex", `{"input_tokens":1.5,"output_tokens":1}`, collected.CallTokens{}},
	} {
		if got := tokensOf(c.agent, []byte(c.usage)); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

// An agent wrapper may run the agent as another local user, which must reach
// the working directory and read the schema in it.
func TestAWorkDirIsReadableByASandboxUser(t *testing.T) {
	dir, err := workDir("dram-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0711 {
		t.Fatalf("mode %v, %v", st.Mode().Perm(), err)
	}
	s := &Session{agent: config.Codex, dir: dir, schemas: map[string]string{}}
	path, err := s.schemaPath([]byte(`{}`))
	if err != nil || !strings.HasPrefix(path, dir) {
		t.Fatal(path, err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0644 {
		t.Fatalf("schema mode %v, %v", st.Mode().Perm(), err)
	}
}

// An agent that logs a lot to stderr still answers, and a failure's own
// message, at the end of its stderr, is the one reported.
func TestStderrNeverFailsACallAndKeepsItsEnd(t *testing.T) {
	noise := "head -c 100000 /dev/zero | tr '\\\\0' w >&2"
	answer := `printf '{"type":"result","result":"{}"}'`
	good := fakeAgent(t, fakeClaudeHelp, noise+"; "+answer)
	if _, err := runOnce(context.Background(), "claude", Config{Binary: good}, Request{Model: "m", Prompt: "p", Schema: []byte(`{}`)}); err != nil {
		t.Fatalf("100 KB of stderr fails an answered call: %v", err)
	}
	bad := fakeAgent(t, fakeClaudeHelp, noise+"; echo 'the real error' >&2; exit 1")
	_, err := runOnce(context.Background(), "claude", Config{Binary: bad}, Request{Model: "m", Prompt: "p", Schema: []byte(`{}`)})
	if err == nil || !strings.Contains(err.Error(), "the real error") {
		t.Fatalf("the end of stderr is reported: %.200v", err)
	}
}
