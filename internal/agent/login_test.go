package agent

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestLoginReadsTheEmailEachAgentSaved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Claude Code keeps the default folder's account beside it, and another
	// folder's account inside it.
	write(filepath.Join(home, ".claude.json"), `{"oauthAccount":{"emailAddress":"pat@work.example"}}`)
	write(filepath.Join(home, ".claude-home", ".claude.json"), `{"oauthAccount":{"emailAddress":"pat@home.example"}}`)
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"pat@codex.example"}`))
	write(filepath.Join(home, ".codex", "auth.json"), `{"auth_mode":"chatgpt","tokens":{"id_token":"e30.`+claims+`.sig"}}`)
	write(filepath.Join(home, ".codex-key", "auth.json"), `{"auth_mode":"apikey"}`)

	for _, c := range []struct{ source, root, want string }{
		{"claude", filepath.Join(home, ".claude"), "pat@work.example"},
		{"claude", filepath.Join(home, ".claude-home"), "pat@home.example"},
		{"claude", filepath.Join(home, ".claude-none"), ""},
		{"codex", filepath.Join(home, ".codex"), "pat@codex.example"},
		{"codex", filepath.Join(home, ".codex-key"), ""},
		{"copilot", filepath.Join(home, ".copilot"), ""},
	} {
		if got := Login(c.source, c.root); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.source, c.root, got, c.want)
		}
	}
}

func TestLoginWithSymlinkedHome(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(home, link); err != nil {
		t.Skip(err)
	}
	t.Setenv("HOME", link)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"pat@work.example"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Login("claude", filepath.Join(home, ".claude")); got != "pat@work.example" {
		t.Fatal(got)
	}
}
