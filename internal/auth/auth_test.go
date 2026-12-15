package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"golang.org/x/oauth2"
)

// jwt builds an unsigned token with the given claims; nothing here checks
// signatures.
func jwt(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc(b) + ".sig"
}

type fakeAuth0 struct {
	*httptest.Server
	refreshes   atomic.Int32
	devicePolls atomic.Int32
	// pending is how many device polls answer authorization_pending.
	pending   int32
	mu        sync.Mutex
	challenge string
}

func newFakeAuth0(t *testing.T) *fakeAuth0 {
	f := &fakeAuth0{}
	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f.mu.Lock()
		f.challenge = q.Get("code_challenge")
		f.mu.Unlock()
		if q.Get("client_id") == "" || q.Get("audience") == "" || q.Get("code_challenge_method") != "S256" {
			http.Error(w, "bad authorize request", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=the-code&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/oauth/device/code", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("audience") == "" || r.Form.Get("code_challenge") == "" {
			http.Error(w, "bad device request", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"device_code": "dev-code", "user_code": "ABCD-EFGH", "verification_uri": f.URL + "/activate", "verification_uri_complete": f.URL + "/activate?user_code=ABCD-EFGH", "expires_in": 60, "interval": 1})
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("grant_type") {
		case "refresh_token":
			n := f.refreshes.Add(1)
			writeJSON(w, http.StatusOK, map[string]any{"access_token": jwt(map[string]any{"sub": "auth0|u1"}), "token_type": "Bearer", "expires_in": 3600, "refresh_token": fmt.Sprintf("refresh-%d", n)})
		case "authorization_code":
			if r.Form.Get("code") != "the-code" || r.Form.Get("code_verifier") == "" {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(w, http.StatusOK, loginResponse())
		case "urn:ietf:params:oauth:grant-type:device_code":
			if f.devicePolls.Add(1) <= f.pending {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "authorization_pending"})
				return
			}
			if r.Form.Get("device_code") != "dev-code" || r.Form.Get("code_verifier") == "" {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(w, http.StatusOK, loginResponse())
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		}
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func loginResponse() map[string]any {
	return map[string]any{
		"access_token":  jwt(map[string]any{"sub": "auth0|u1"}),
		"id_token":      jwt(map[string]any{"sub": "auth0|u1", "email": "dev@example.com"}),
		"token_type":    "Bearer",
		"expires_in":    3600,
		"refresh_token": "refresh-0",
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func testConfig(t *testing.T, endpoint string) Config {
	dir := t.TempDir()
	return Config{ClientID: "client", Endpoint: endpoint, Audience: "https://api.test", CallbackPort: freePort(t), TokenPath: filepath.Join(dir, "infracost", "token.json"), UserPath: filepath.Join(dir, "infracost", "user.json")}
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

// writeOld writes the token file the way the infracost CLI does.
func writeOld(t *testing.T, c Config, tok *oauth2.Token) {
	if err := os.MkdirAll(filepath.Dir(c.TokenPath), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(c.TokenPath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := json.NewEncoder(f).Encode(tok); err != nil {
		t.Fatal(err)
	}
}

func TestNewPicksTheTenantAndHonorsOverrides(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want Config
		err  string
	}{
		{name: "prod by default", want: Config{ClientID: "uMF6vrdl42thCHGI6Os6UqMqr2Px412O", Endpoint: "login.infracost.io", Audience: "https://dashboard.api.infracost.io", CallbackPort: 26372}},
		{name: "dev from env", env: map[string]string{EnvironmentVar: "dev"}, want: Config{ClientID: "tpEor2E0AXg7JntyL5pCYq9KNaFdmScL", Endpoint: "login.dev.infracost.io", Audience: "https://dashboard.api.dev.infracost.io", CallbackPort: 26372}},
		{name: "local from env", env: map[string]string{EnvironmentVar: "local"}, want: Config{ClientID: "tpEor2E0AXg7JntyL5pCYq9KNaFdmScL", Endpoint: "login.dev.infracost.io", Audience: "https://dashboard.api.dev.infracost.io", CallbackPort: 26372}},
		{name: "oauth overrides", env: map[string]string{"INFRACOST_CLI_OAUTH_CLIENT_ID": "c", "INFRACOST_CLI_OAUTH_ENDPOINT": "e", "INFRACOST_CLI_OAUTH_AUDIENCE": "a", "INFRACOST_CLI_OAUTH_CALLBACK_PORT": "4000"}, want: Config{ClientID: "c", Endpoint: "e", Audience: "a", CallbackPort: 4000}},
		{name: "unknown environment", env: map[string]string{EnvironmentVar: "staging"}, err: "unknown environment"},
		{name: "bad port", env: map[string]string{"INFRACOST_CLI_OAUTH_CALLBACK_PORT": "x"}, err: "port number"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{EnvironmentVar, "INFRACOST_CLI_OAUTH_CLIENT_ID", "INFRACOST_CLI_OAUTH_ENDPOINT", "INFRACOST_CLI_OAUTH_AUDIENCE", "INFRACOST_CLI_OAUTH_CALLBACK_PORT"} {
				t.Setenv(k, tc.env[k])
			}
			c, err := New()
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			c.TokenPath, c.UserPath = "", ""
			if c != tc.want {
				t.Fatalf("got %+v\nwant %+v", c, tc.want)
			}
		})
	}
}

func TestTokenPathMatchesTheInfracostCLI(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("os.UserConfigDir reads XDG_CONFIG_HOME and HOME only on Linux")
	}
	home := t.TempDir()
	cases := []struct {
		name, xdg, home, override string
		token, user               string
	}{
		{name: "XDG config", xdg: "/x", home: home, token: "/x/infracost/token.json", user: "/x/infracost/user.json"},
		{name: "home config", home: home, token: filepath.Join(home, ".config/infracost/token.json"), user: filepath.Join(home, ".config/infracost/user.json")},
		{name: "no home", token: ".infracost/token.json", user: ".infracost/user.json"},
		{name: "override expands env", home: home, override: "$HOME/t.json", token: filepath.Join(home, "t.json"), user: filepath.Join(home, ".config/infracost/user.json")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", tc.xdg)
			t.Setenv("HOME", tc.home)
			t.Setenv("INFRACOST_CLI_OAUTH_TOKEN_CACHE_PATH", tc.override)
			t.Setenv("INFRACOST_CLI_USER_CACHE_PATH", "")
			c, err := New()
			if err != nil {
				t.Fatal(err)
			}
			if c.TokenPath != tc.token || c.UserPath != tc.user {
				t.Fatalf("got %s, %s", c.TokenPath, c.UserPath)
			}
		})
	}
}

func TestTokenFileIsSharedWithTheInfracostCLI(t *testing.T) {
	c := testConfig(t, "http://unused.invalid")
	expiry := time.Now().Add(time.Hour).Round(time.Second)
	old := &oauth2.Token{AccessToken: jwt(map[string]any{"sub": "auth0|u1"}), TokenType: "Bearer", RefreshToken: "r1", Expiry: expiry}
	writeOld(t, c, old)

	got, err := c.Saved()
	if err != nil {
		t.Fatal(err)
	}
	if got.AccessToken != old.AccessToken || got.RefreshToken != "r1" || !got.Expiry.Equal(expiry) {
		t.Fatalf("read %+v", got)
	}

	saved := (&oauth2.Token{AccessToken: "a2", TokenType: "Bearer", RefreshToken: "r2", Expiry: expiry}).WithExtra(map[string]any{"id_token": "i2"})
	if err := c.Save(saved); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(c.TokenPath)
	if err != nil {
		t.Fatal(err)
	}
	var back oauth2.Token
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.AccessToken != "a2" || back.RefreshToken != "r2" || back.TokenType != "Bearer" || !back.Expiry.Equal(expiry) {
		t.Fatalf("the infracost CLI would read %+v", back)
	}
	var fields map[string]any
	_ = json.Unmarshal(b, &fields)
	if fields["id_token"] != "i2" {
		t.Fatalf("id token not kept: %s", b)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(c.TokenPath); info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", info.Mode().Perm())
		}
	}
}

func TestSaveReplacesTheFileWhole(t *testing.T) {
	c := testConfig(t, "http://unused.invalid")
	stop := make(chan struct{})
	var torn atomic.Value
	var readers sync.WaitGroup
	readers.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(c.TokenPath)
			if err != nil {
				continue
			}
			var s stored
			if json.Unmarshal(b, &s) != nil || !strings.HasPrefix(s.AccessToken, "access-") {
				torn.Store(string(b))
			}
		}
	})
	var writers sync.WaitGroup
	for i := range 8 {
		writers.Go(func() {
			for j := range 20 {
				tok := &oauth2.Token{AccessToken: fmt.Sprintf("access-%d-%d-%s", i, j, strings.Repeat("x", 4096)), RefreshToken: "r"}
				if err := c.Save(tok); err != nil {
					t.Error(err)
				}
			}
		})
	}
	writers.Wait()
	close(stop)
	readers.Wait()
	if v := torn.Load(); v != nil {
		t.Fatalf("a reader saw a partial file: %.80q", v)
	}
	entries, _ := os.ReadDir(filepath.Dir(c.TokenPath))
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "token.json,token.json.lock" {
		t.Fatalf("left behind %v", names)
	}
}

func TestSaveWaitsForTheLock(t *testing.T) {
	c := testConfig(t, "http://unused.invalid")
	release, err := fsutil.Lock(context.Background(), c.TokenPath+".lock")
	if err != nil {
		t.Fatal(err)
	}
	saved := make(chan error, 1)
	go func() { saved <- c.Save(&oauth2.Token{AccessToken: "a"}) }()
	select {
	case err := <-saved:
		t.Fatal("saved while another process held the lock", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
}

func TestDeviceFlowPollsUntilApproved(t *testing.T) {
	f := newFakeAuth0(t)
	f.pending = 1
	c := testConfig(t, f.URL)
	var shown, opened string
	tok, err := c.Device(context.Background(), Flow{
		Show: func(url, code string) { shown = url + " " + code },
		Open: func(url string) error { opened = url; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.devicePolls.Load() != 2 {
		t.Fatalf("%d polls", f.devicePolls.Load())
	}
	if shown != f.URL+"/activate ABCD-EFGH" || opened != f.URL+"/activate?user_code=ABCD-EFGH" {
		t.Fatalf("shown %q opened %q", shown, opened)
	}
	if err := c.Save(tok); err != nil {
		t.Fatal(err)
	}
	who, err := c.Who()
	if err != nil || who.Email != "dev@example.com" {
		t.Fatal(who, err)
	}
}

func TestDeviceFlowDenied(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/device/code" {
			writeJSON(w, http.StatusOK, map[string]any{"device_code": "d", "user_code": "u", "verification_uri": "v", "interval": 1})
			return
		}
		desc := base64.StdEncoding.EncodeToString([]byte(`{"error":"unverified_email"}`))
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "access_denied", "error_description": desc})
	}))
	defer srv.Close()
	_, err := testConfig(t, srv.URL).Device(context.Background(), Flow{})
	var d *DeniedError
	if !errors.As(err, &d) || !d.UnverifiedEmail {
		t.Fatal(err)
	}
}

func TestBrowserFlowExchangesTheCallbackCode(t *testing.T) {
	f := newFakeAuth0(t)
	c := testConfig(t, f.URL)
	var page string
	tok, err := c.Browser(context.Background(), Flow{Open: func(u string) error {
		res, err := http.Get(u) // follows /authorize's redirect to the callback
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		b := new(strings.Builder)
		_, _ = fmt.Fprint(b, res.StatusCode)
		page = b.String()
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if page != "200" || tok.RefreshToken != "refresh-0" {
		t.Fatalf("page %s token %+v", page, tok)
	}
	if id, _ := tok.Extra("id_token").(string); id == "" {
		t.Fatal("no id token")
	}
}

func TestBrowserFlowIgnoresAForeignCallback(t *testing.T) {
	c := testConfig(t, "http://unused.invalid")
	ctx, cancel := context.WithCancel(context.Background())
	status := 0
	_, err := c.Browser(ctx, Flow{Open: func(string) error {
		defer cancel()
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/callback?code=x&state=forged", c.CallbackPort))
		if err != nil {
			return err
		}
		status = res.StatusCode
		return res.Body.Close()
	}})
	if status != http.StatusBadRequest || !errors.Is(err, context.Canceled) {
		t.Fatalf("status %d, err %v", status, err)
	}
}

func TestBrowserFlowReportsABusyPort(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	c := testConfig(t, "http://unused.invalid")
	c.CallbackPort = l.Addr().(*net.TCPAddr).Port
	if _, err := c.Browser(context.Background(), Flow{}); !errors.Is(err, ErrPortInUse) {
		t.Fatal(err)
	}
}

func TestWho(t *testing.T) {
	future := time.Now().Add(time.Hour)
	user := `{"email":"cached@example.com","organizations":[{"id":"o1","name":"Acme","slug":"acme"}],"selectedOrgId":"o1"}`
	cases := []struct {
		name  string
		file  *stored
		user  string
		email string
		org   string
		err   error
	}{
		{name: "email from the ID token", file: &stored{AccessToken: "a", Expiry: future, IDToken: jwt(map[string]any{"sub": "s", "email": "ID@example.com"})}, user: strings.Replace(user, "cached@", "id@", 1), email: "ID@example.com", org: "Acme"},
		{name: "user cache ignored when the token names no one", file: &stored{AccessToken: jwt(map[string]any{"sub": "auth0|s"}), RefreshToken: "r", Expiry: time.Now().Add(-time.Hour)}, user: user, email: ""},
		{name: "another user's cache is ignored", file: &stored{AccessToken: "a", Expiry: future, IDToken: jwt(map[string]any{"sub": "s", "email": "other@example.com"})}, user: user, email: "other@example.com"},
		{name: "subject when nothing names an email", file: &stored{AccessToken: jwt(map[string]any{"sub": "auth0|s"}), Expiry: future}, email: ""},
		{name: "expired with nothing to renew it", file: &stored{AccessToken: "a", Expiry: time.Now().Add(-time.Hour)}, err: ErrNotLoggedIn},
		{name: "no token", err: ErrNotLoggedIn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := testConfig(t, "http://unused.invalid")
			if tc.file != nil {
				if err := c.write(*tc.file); err != nil {
					t.Fatal(err)
				}
			}
			if tc.user != "" {
				if err := os.WriteFile(c.UserPath, []byte(tc.user), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			who, err := c.Who()
			if tc.err != nil {
				if !errors.Is(err, tc.err) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if who.Email != tc.email {
				t.Fatalf("email %q", who.Email)
			}
			if tc.email == "" && who.Name() != "auth0|s" {
				t.Fatalf("name %q", who.Name())
			}
			org := ""
			if who.Org != nil {
				org = who.Org.Name
			}
			if org != tc.org {
				t.Fatalf("org %q, want %q", org, tc.org)
			}
		})
	}
}

func TestRemove(t *testing.T) {
	c := testConfig(t, "http://unused.invalid")
	if removed, err := c.Remove(); err != nil || removed {
		t.Fatal(removed, err)
	}
	if err := c.Save(&oauth2.Token{AccessToken: "a"}); err != nil {
		t.Fatal(err)
	}
	writeUserCache(t, c, "dev@example.com")
	if removed, err := c.Remove(); err != nil || !removed {
		t.Fatal(removed, err)
	}
	if _, err := c.Who(); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.UserPath); !os.IsNotExist(err) {
		t.Fatal("user cache still present", err)
	}
}

func TestSaveKeepsOnlyTheSameUsersCache(t *testing.T) {
	cases := []struct {
		email, cached string
		kept          bool
	}{
		{"Dev@example.com", "dev@example.com", true},
		{"Dev@example.com", "other@example.com", false},
		{"", "dev@example.com", false},
		{"Dev@example.com", "", false},
	}
	for _, tc := range cases {
		c := testConfig(t, "http://unused.invalid")
		writeUserCache(t, c, tc.cached)
		claims := map[string]any{"sub": "s"}
		if tc.email != "" {
			claims["email"] = tc.email
		}
		if err := c.Save((&oauth2.Token{AccessToken: "a"}).WithExtra(map[string]any{"id_token": jwt(claims)})); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(c.UserPath); (err == nil) != tc.kept {
			t.Fatalf("token %q, cache %q: kept %v, want %v", tc.email, tc.cached, err == nil, tc.kept)
		}
	}
}

func writeUserCache(t *testing.T, c Config, email string) {
	if err := os.MkdirAll(filepath.Dir(c.UserPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.UserPath, []byte(`{"email":"`+email+`","selectedOrgId":"o1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSavedNeverRefreshes(t *testing.T) {
	f := newFakeAuth0(t)
	c := testConfig(t, f.URL)
	if _, err := c.Saved(); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("no token: %v", err)
	}
	if err := c.write(stored{AccessToken: "old", RefreshToken: "r", Expiry: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Saved(); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("expired token: %v", err)
	}
	if err := c.write(stored{AccessToken: "fresh", RefreshToken: "r", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	tok, err := c.Saved()
	if err != nil || tok.AccessToken != "fresh" {
		t.Fatalf("valid token: %v %v", tok, err)
	}
	if f.refreshes.Load() != 0 {
		t.Fatalf("Saved refreshed %d times", f.refreshes.Load())
	}
}

func TestForProduction(t *testing.T) {
	prod := tenants[Production].audience
	for name, tc := range map[string]struct {
		claims map[string]any
		want   bool
	}{
		"production audience":            {map[string]any{"aud": prod}, true},
		"production in an audience list": {map[string]any{"aud": []any{prod, "https://login.infracost.io/userinfo"}}, true},
		"development audience":           {map[string]any{"aud": tenants[Development].audience}, false},
		"no audience":                    {map[string]any{"sub": "s"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ForProduction(&oauth2.Token{AccessToken: jwt(tc.claims)}); got != tc.want {
				t.Fatalf("got %v", got)
			}
		})
	}
	if ForProduction(&oauth2.Token{AccessToken: "opaque"}) {
		t.Fatal("an opaque token passed")
	}
}

func TestRefreshRenewsAnExpiredLoginAndKeepsItsIDToken(t *testing.T) {
	f := newFakeAuth0(t)
	c := testConfig(t, f.URL)
	id := jwt(map[string]any{"sub": "auth0|u1", "email": "dev@example.com"})
	expired := (&oauth2.Token{AccessToken: "old", TokenType: "Bearer", RefreshToken: "refresh-0", Expiry: time.Now().Add(-time.Minute)}).WithExtra(map[string]any{"id_token": id})
	if err := c.Save(expired); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Saved(); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("an expired login is not saved as valid: %v", err)
	}
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	tok, err := c.Saved()
	if err != nil || tok.RefreshToken != "refresh-1" {
		t.Fatalf("token %+v, %v", tok, err)
	}
	if who, err := c.Who(); err != nil || who.Email != "dev@example.com" {
		t.Fatalf("the ID token was lost: %+v, %v", who, err)
	}
	// A valid login is left alone.
	if err := c.Refresh(context.Background()); err != nil || f.refreshes.Load() != 1 {
		t.Fatalf("%d refreshes, %v", f.refreshes.Load(), err)
	}
}

// The infracost CLI refreshes without the lock, so a refresh token can be
// spent by it between our read and our refresh.
func TestRefreshRetriesOnceWithATokenTheInfracostCLIJustSaved(t *testing.T) {
	var c Config
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		calls.Add(1)
		switch r.Form.Get("refresh_token") {
		case "spent":
			// The infracost CLI refreshed meanwhile and saved its new token.
			writeOld(t, c, &oauth2.Token{AccessToken: "theirs", RefreshToken: "theirs-refresh", Expiry: time.Now().Add(-time.Minute)})
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid_grant"})
		case "theirs-refresh":
			writeJSON(w, http.StatusOK, map[string]any{"access_token": jwt(map[string]any{"sub": "auth0|u1"}), "token_type": "Bearer", "expires_in": 3600, "refresh_token": "ours"})
		default:
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid_grant"})
		}
	}))
	t.Cleanup(srv.Close)
	c = testConfig(t, srv.URL)
	expired := func(refresh string) *oauth2.Token {
		return &oauth2.Token{AccessToken: "old", TokenType: "Bearer", RefreshToken: refresh, Expiry: time.Now().Add(-time.Minute)}
	}

	if err := c.Save(expired("spent")); err != nil {
		t.Fatal(err)
	}
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tok, err := c.Saved(); err != nil || tok.RefreshToken != "ours" || calls.Load() != 2 {
		t.Fatalf("after %d calls: %+v, %v", calls.Load(), tok, err)
	}

	// A refresh token Auth0 rejects that nobody replaced is tried once.
	calls.Store(0)
	if err := c.Save(expired("revoked")); err != nil {
		t.Fatal(err)
	}
	if err := c.Refresh(context.Background()); !errors.Is(err, ErrNotLoggedIn) || calls.Load() != 1 {
		t.Fatalf("after %d calls: %v", calls.Load(), err)
	}
	// The lock is released: a save does not wait for it.
	done := make(chan error, 1)
	go func() { done <- c.Save(expired("next")) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Refresh kept the lock")
	}
}
