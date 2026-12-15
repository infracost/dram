package agent

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestPlansReadOnlyThePlanFromEachAgent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	claude, codex := t.TempDir(), t.TempDir()
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"https://api.openai.com/auth":{"chatgpt_plan_type":"pro"}}`))
	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(claude, ".claude.json"), `{"oauthAccount":{"organizationType":"claude_max","emailAddress":"x"}}`)
	write(filepath.Join(codex, "auth.json"), `{"auth_mode":"chatgpt","tokens":{"id_token":"h.`+claims+`.s","access_token":"secret"}}`)
	got := Plans(claude, codex)
	if len(got) != 2 || got[0].Name != "Claude Max" || got[0].Billing != "subscription" || got[1].Name != "ChatGPT Pro" {
		t.Fatal(got)
	}
	write(filepath.Join(codex, "auth.json"), `{"auth_mode":"apikey","OPENAI_API_KEY":"sk"}`)
	if got := Plans(claude, codex); len(got) != 2 || got[1].Billing != "api" {
		t.Fatal(got)
	}
	if got := Plans(t.TempDir(), t.TempDir()); len(got) != 0 {
		t.Fatal(got)
	}
}
