package telemetry

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// Keep a developer's own infracost CLI install id out of the tests.
	sharedIDFile = ""
	os.Exit(m.Run())
}

func on(state, endpoint string) Options {
	return Options{State: state, Version: "v1.2.3", Endpoint: endpoint, Consent: func() Status { return Status{Mode: On} }}
}

func TestFinishSendsEachEvent(t *testing.T) {
	c := &collector{}
	state := t.TempDir()
	Send(context.Background(), on(state, c.server(t)), []Event{ReportViewed{Format: FormatTerminal}, LoggedIn{Method: LoginBrowser}})
	if len(c.bodies) != 2 {
		t.Fatalf("sent %d", len(c.bodies))
	}
	env, _ := c.bodies[0]["env"].(map[string]any)
	id, _ := installID(state)
	if c.bodies[0]["event"] != "dram-report-viewed" || env["format"] != "terminal" || env["installId"] != id || env["version"] != "1.2.3" || env["fullVersion"] != nil || len(fmt.Sprint(env["eventId"])) != 32 {
		t.Fatalf("body %v", c.bodies[0])
	}
}

func TestFinishGivesUpQuietlyWhenTheEndpointIsDown(t *testing.T) {
	start := time.Now()
	Send(context.Background(), on(t.TempDir(), TestEndpoint), []Event{LoggedIn{Method: LoginBrowser}, LoggedIn{Method: LoginDevice}})
	if d := time.Since(start); d >= sendTimeout {
		t.Fatalf("telemetry took %s", d)
	}
}

func TestFinishStopsAtTheFirstRejectedEvent(t *testing.T) {
	posts := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posts++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(s.Close)
	Send(context.Background(), on(t.TempDir(), s.URL), []Event{LoggedIn{Method: LoginBrowser}, LoggedIn{Method: LoginDevice}})
	if posts != 1 {
		t.Fatalf("posted %d events after a rejection", posts)
	}
}

func TestFinishReadsConsentOnce(t *testing.T) {
	c := &collector{}
	o := on(t.TempDir(), c.server(t))
	calls := 0
	o.Consent = func() Status { calls++; return Status{Mode: On} }
	Send(context.Background(), o, []Event{LoggedIn{Method: LoginBrowser}, LoggedIn{Method: LoginDevice}})
	if calls != 1 || len(c.bodies) != 2 {
		t.Fatalf("consent read %d times, sent %d", calls, len(c.bodies))
	}
}

func TestOptOutSendsNothingAndDeletesTheInstallID(t *testing.T) {
	c := &collector{}
	state := t.TempDir()
	endpoint := c.server(t)
	Send(context.Background(), on(state, endpoint), []Event{LoggedIn{Method: LoginBrowser}})
	first, _ := installID(state)
	off := on(state, endpoint)
	off.Consent = func() Status { return Status{Mode: Off, Reason: EnvDoNotTrack} }
	Send(context.Background(), off, []Event{LoggedIn{Method: LoginBrowser}})
	if len(c.bodies) != 1 {
		t.Fatalf("sent %d after the opt-out", len(c.bodies)-1)
	}
	if _, err := os.Stat(filepath.Join(state, installIDFile)); !os.IsNotExist(err) {
		t.Fatal("the install id survived the opt-out")
	}
	Send(context.Background(), on(state, endpoint), []Event{LoggedIn{Method: LoginBrowser}})
	if again, _ := installID(state); again == first {
		t.Fatal("opting back in kept the old install id")
	}
}

func TestInstallIDPrefersTheInfracostCLIID(t *testing.T) {
	const cliID = "6f1c2a9e-3b4d-4e5f-8a7b-9c0d1e2f3a4b"
	for _, tc := range []struct {
		name, saved string
		shared      bool
	}{
		{"cli id", cliID + "\n", true},
		{"no cli id", "", false},
		{"nil uuid the cli writes on failure", "00000000-0000-0000-0000-000000000000", false},
		{"not a uuid", "not-an-install-id", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "installId")
			if tc.saved != "" {
				if err := os.WriteFile(path, []byte(tc.saved), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			sharedIDFile = path
			t.Cleanup(func() { sharedIDFile = "" })
			state := t.TempDir()
			id, err := installID(state)
			if err != nil {
				t.Fatal(err)
			}
			_, ownErr := os.Stat(filepath.Join(state, installIDFile))
			if tc.shared && (id != cliID || !os.IsNotExist(ownErr)) {
				t.Fatalf("id %q, own id file err %v; want the cli id and no own id", id, ownErr)
			}
			if !tc.shared && (len(id) != 32 || ownErr != nil) {
				t.Fatalf("id %q, own id file err %v; want dram's own id", id, ownErr)
			}
		})
	}
}

func TestOptOutKeepsTheInfracostCLIID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "installId")
	if err := os.WriteFile(path, []byte("6f1c2a9e-3b4d-4e5f-8a7b-9c0d1e2f3a4b"), 0o600); err != nil {
		t.Fatal(err)
	}
	sharedIDFile = path
	t.Cleanup(func() { sharedIDFile = "" })
	off := on(t.TempDir(), TestEndpoint)
	off.Consent = func() Status { return Status{Mode: Off, Reason: EnvDoNotTrack} }
	Send(context.Background(), off, []Event{LoggedIn{Method: LoginBrowser}})
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the opt-out removed the cli install id: %v", err)
	}
}

func TestConcurrentCommandsShareOneInstallID(t *testing.T) {
	state := t.TempDir()
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids[i], _ = installID(state)
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if len(id) != 32 || id != ids[0] {
			t.Fatalf("install ids %v", ids)
		}
	}
}

// asLoginEndpoint makes url stand in for DefaultEndpoint for one test.
func asLoginEndpoint(t *testing.T, url string) string {
	loginEndpoint = url
	t.Cleanup(func() { loginEndpoint = DefaultEndpoint })
	return url
}

func TestFinishSendsTheLoginWithEachEvent(t *testing.T) {
	c := &collector{}
	o := on(t.TempDir(), asLoginEndpoint(t, c.server(t)))
	calls := 0
	o.Identity = func() Identity { calls++; return Identity{Token: "tok", OrgID: "org-1"} }
	Send(context.Background(), o, []Event{LoggedIn{Method: LoginBrowser}, ReportViewed{Format: FormatTerminal}})
	if len(c.headers) != 2 || calls != 1 {
		t.Fatalf("sent %d, identity read %d times", len(c.headers), calls)
	}
	for _, h := range c.headers {
		if h.Get("Authorization") != "Bearer tok" || h.Get("X-Infracost-Org-Id") != "org-1" {
			t.Fatalf("headers %v", h)
		}
	}
}

func TestFinishSendsTheLoginOnlyToTheDefaultEndpoint(t *testing.T) {
	asLoginEndpoint(t, (&collector{}).server(t))
	c := &collector{}
	o := on(t.TempDir(), c.server(t))
	read := false
	o.Identity = func() Identity { read = true; return Identity{Token: "tok", OrgID: "org-1"} }
	Send(context.Background(), o, []Event{ReportViewed{Format: FormatTerminal}})
	if read || len(c.headers) != 1 || c.headers[0].Get("Authorization") != "" || c.headers[0].Get("X-Infracost-Org-Id") != "" {
		t.Fatalf("identity read %v, headers %v", read, c.headers)
	}
}

func TestFinishSendsNoLoginHeadersWithoutAToken(t *testing.T) {
	c := &collector{}
	o := on(t.TempDir(), asLoginEndpoint(t, c.server(t)))
	o.Identity = func() Identity { return Identity{OrgID: "org-1"} }
	Send(context.Background(), o, []Event{ReportViewed{Format: FormatTerminal}})
	if len(c.headers) != 1 || c.headers[0].Get("Authorization") != "" || c.headers[0].Get("X-Infracost-Org-Id") != "" {
		t.Fatalf("headers %v", c.headers)
	}
}

func TestFinishDoesNotFollowRedirects(t *testing.T) {
	followed := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	t.Cleanup(target.Close)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/event", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirect.Close)
	o := on(t.TempDir(), asLoginEndpoint(t, redirect.URL))
	o.Identity = func() Identity { return Identity{Token: "tok"} }
	Send(context.Background(), o, []Event{ReportViewed{Format: FormatTerminal}})
	if followed {
		t.Fatal("followed the redirect")
	}
}
