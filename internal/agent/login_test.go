package agent

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoginReadsTheEmailEachAgentSaved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	write := func(path, body string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	// Claude Code keeps the default folder's account beside it, and another
	// folder's account inside it.
	write(filepath.Join(home, ".claude.json"), `{"oauthAccount":{"emailAddress":"pat@work.example"}}`)
	write(filepath.Join(home, ".claude-home", ".claude.json"), `{"oauthAccount":{"emailAddress":"pat@home.example"}}`)
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"pat@codex.example"}`))
	write(filepath.Join(home, ".codex", "auth.json"), `{"auth_mode":"chatgpt","tokens":{"id_token":"e30.`+claims+`.sig"}}`)
	write(filepath.Join(home, ".codex-key", "auth.json"), `{"auth_mode":"apikey"}`)

	tests := []struct{ name, source, root, want string }{
		{"claude default folder", "claude", filepath.Join(home, ".claude"), "pat@work.example"},
		{"claude other folder", "claude", filepath.Join(home, ".claude-home"), "pat@home.example"},
		{"claude folder with no account", "claude", filepath.Join(home, ".claude-none"), ""},
		{"codex signed in with ChatGPT", "codex", filepath.Join(home, ".codex"), "pat@codex.example"},
		{"codex with an API key", "codex", filepath.Join(home, ".codex-key"), ""},
		{"copilot", "copilot", filepath.Join(home, ".copilot"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Login(tt.source, tt.root))
		})
	}
}

func TestLoginWithSymlinkedHome(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o700))
	link := filepath.Join(base, "link")
	if err := os.Symlink(home, link); err != nil {
		t.Skip(err)
	}
	t.Setenv("HOME", link)
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"pat@work.example"}}`), 0o600))
	require.Equal(t, "pat@work.example", Login("claude", filepath.Join(home, ".claude")))
}
