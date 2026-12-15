package cmds

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLoginDoctorLogout(t *testing.T) {
	enc := base64.RawURLEncoding.EncodeToString
	idToken := enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(`{"sub":"auth0|u1","email":"dev@example.com"}`)) + ".sig"
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "d", "user_code": "ABCD", "verification_uri": "https://auth.test/activate", "expires_in": 60, "interval": 1})
		case "/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "a", "id_token": idToken, "refresh_token": "r", "token_type": "Bearer", "expires_in": 3600})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	token := filepath.Join(t.TempDir(), "infracost", "token.json")
	t.Setenv("INFRACOST_CLI_OAUTH_ENDPOINT", srv.URL)
	t.Setenv("INFRACOST_CLI_OAUTH_TOKEN_CACHE_PATH", token)
	t.Setenv("INFRACOST_CLI_USER_CACHE_PATH", filepath.Join(t.TempDir(), "user.json"))
	t.Setenv("PATH", t.TempDir())
	opened := ""
	previous := openLoginPage
	openLoginPage = func(url string) error { opened = url; return nil }
	t.Cleanup(func() { openLoginPage = previous })

	state := t.TempDir()
	out := mustExecute(t, state, "login", "--device", "--json")
	var r loginResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(out, err)
	}
	if r.Email != "dev@example.com" || r.Token != token {
		t.Fatalf("%+v", r)
	}
	if hasBrowser() && opened != "https://auth.test/activate" {
		t.Fatalf("opened %q", opened)
	}

	before := requests.Load()
	out, _ = execute(t, state, "doctor", "--no-color")
	if !strings.Contains(out, "Logged in as dev@example.com") {
		t.Fatalf("doctor:\n%s", out)
	}
	if requests.Load() != before {
		t.Fatal("doctor called Auth0")
	}

	out = mustExecute(t, state, "logout")
	if !strings.Contains(out, "infracost CLI shares this login") {
		t.Fatal(out)
	}
	if _, err := os.Stat(token); !os.IsNotExist(err) {
		t.Fatal("token still present", err)
	}
	if out := mustExecute(t, state, "logout"); !strings.Contains(out, "Already logged out") {
		t.Fatal(out)
	}
	if out, _ := execute(t, state, "doctor", "--no-color"); !strings.Contains(out, "Not logged in") {
		t.Fatalf("doctor:\n%s", out)
	}
}
