package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	a "github.com/infracost/analytics-go"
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
	Send(context.Background(), on(state, c.server(t)), []Event{Of(a.TrackDramReportViewed, a.DramReportViewedProperties{Format: a.DramReportViewedFormat_Terminal}), Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser})})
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
	Send(context.Background(), on(t.TempDir(), TestEndpoint), []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser}), Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Device})})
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
	Send(context.Background(), on(t.TempDir(), s.URL), []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser}), Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Device})})
	if posts != 1 {
		t.Fatalf("posted %d events after a rejection", posts)
	}
}

func TestARefreshSendsItsRunBeforeEachRecommendationsEvents(t *testing.T) {
	var mu sync.Mutex
	var names []string
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body struct{ Event string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		names = append(names, body.Event)
		mu.Unlock()
	}))
	t.Cleanup(s.Close)
	events := []Event{}
	for range 50 {
		events = append(events, Of(a.TrackDramRecommendationCreated, a.DramRecommendationCreatedProperties{Kind: a.DramRecommendationCreatedKind_Config}))
	}
	events = append(events, Of(a.TrackDramRunCompleted, a.DramRunCompletedProperties{Trigger: a.DramRunCompletedTrigger_Refresh}))
	Send(context.Background(), on(t.TempDir(), s.URL), events)
	// One at a time, 51 posts of 50ms would pass the deadline before the run.
	if len(names) != 51 || names[0] != "dram-run-completed" {
		t.Fatalf("sent %d events, first %q", len(names), names[0])
	}
}

func TestARejectedRecommendationEventStopsTheRest(t *testing.T) {
	var posts atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Event string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		posts.Add(1)
		if body.Event != "dram-run-completed" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(s.Close)
	events := []Event{Of(a.TrackDramRunCompleted, a.DramRunCompletedProperties{Trigger: a.DramRunCompletedTrigger_Refresh})}
	for range 50 {
		events = append(events, Of(a.TrackDramRecommendationCreated, a.DramRecommendationCreatedProperties{Kind: a.DramRecommendationCreatedKind_Config}))
	}
	Send(context.Background(), on(t.TempDir(), s.URL), events)
	if n := posts.Load(); n > 1+postsInFlight {
		t.Fatalf("posted %d events after a rejection", n)
	}
}

func TestFinishReadsConsentOnce(t *testing.T) {
	c := &collector{}
	o := on(t.TempDir(), c.server(t))
	calls := 0
	o.Consent = func() Status { calls++; return Status{Mode: On} }
	Send(context.Background(), o, []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser}), Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Device})})
	if calls != 1 || len(c.bodies) != 2 {
		t.Fatalf("consent read %d times, sent %d", calls, len(c.bodies))
	}
}

func TestOptOutSendsNothingAndDeletesTheInstallID(t *testing.T) {
	c := &collector{}
	state := t.TempDir()
	endpoint := c.server(t)
	Send(context.Background(), on(state, endpoint), []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser})})
	first, _ := installID(state)
	off := on(state, endpoint)
	off.Consent = func() Status { return Status{Mode: Off, Reason: ReasonSetting} }
	Send(context.Background(), off, []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser})})
	if len(c.bodies) != 1 {
		t.Fatalf("sent %d after the opt-out", len(c.bodies)-1)
	}
	if _, err := os.Stat(filepath.Join(state, installIDFile)); !os.IsNotExist(err) {
		t.Fatal("the install id survived the opt-out")
	}
	Send(context.Background(), on(state, endpoint), []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser})})
	if again, _ := installID(state); again == first {
		t.Fatal("opting back in kept the old install id")
	}
}

func TestAnEnvironmentOptOutKeepsTheIDs(t *testing.T) {
	state := t.TempDir()
	Send(context.Background(), on(state, TestEndpoint), []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser})})
	first, _ := installID(state)
	salt := RecIDOf(state, "key")
	off := on(state, TestEndpoint)
	off.Consent = func() Status { return Status{Mode: Off, Reason: EnvDoNotTrack} }
	Send(context.Background(), off, nil)
	if again, _ := installID(state); again != first || RecIDOf(state, "key") != salt {
		t.Fatal("DO_NOT_TRACK for one command reset the install id or the recId salt")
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
	Send(context.Background(), off, []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser})})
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
	Send(context.Background(), o, []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser}), Of(a.TrackDramReportViewed, a.DramReportViewedProperties{Format: a.DramReportViewedFormat_Terminal})})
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
	Send(context.Background(), o, []Event{Of(a.TrackDramReportViewed, a.DramReportViewedProperties{Format: a.DramReportViewedFormat_Terminal})})
	if read || len(c.headers) != 1 || c.headers[0].Get("Authorization") != "" || c.headers[0].Get("X-Infracost-Org-Id") != "" {
		t.Fatalf("identity read %v, headers %v", read, c.headers)
	}
}

func TestFinishSendsNoLoginHeadersWithoutAToken(t *testing.T) {
	c := &collector{}
	o := on(t.TempDir(), asLoginEndpoint(t, c.server(t)))
	o.Identity = func() Identity { return Identity{OrgID: "org-1"} }
	Send(context.Background(), o, []Event{Of(a.TrackDramReportViewed, a.DramReportViewedProperties{Format: a.DramReportViewedFormat_Terminal})})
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
	Send(context.Background(), o, []Event{Of(a.TrackDramReportViewed, a.DramReportViewedProperties{Format: a.DramReportViewedFormat_Terminal})})
	if followed {
		t.Fatal("followed the redirect")
	}
}

func TestEveryEventCarriesTheInstallStateAndItsOwnPropertiesWin(t *testing.T) {
	c := &collector{}
	o := on(t.TempDir(), c.server(t))
	reads := 0
	o.Install = func() InstallState {
		reads++
		return InstallState{SinceFirstSetup: SinceUnder1d, ScheduleOn: true, PacksAdded: 3, InstallMethod: InstallGo}
	}
	Send(context.Background(), o, []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser}), Of(a.TrackDramSetupCompleted, a.DramSetupCompletedProperties{ScheduleOn: false})})
	if len(c.bodies) != 2 || reads != 1 {
		t.Fatalf("sent %d, read the install state %d times", len(c.bodies), reads)
	}
	login, setup := c.bodies[0]["env"].(map[string]any), c.bodies[1]["env"].(map[string]any)
	if login["sinceFirstSetup"] != "under-1d" || login["scheduleOn"] != true || login["packsAdded"] != float64(3) || login["pluginInstalled"] != false || login["installMethod"] != "go" {
		t.Fatalf("login env %v", login)
	}
	if setup["scheduleOn"] != false {
		t.Fatalf("the event's own scheduleOn lost to the install state: %v", setup)
	}
}

func TestNoInstallStateIsReadWhenTelemetryIsOff(t *testing.T) {
	o := on(t.TempDir(), TestEndpoint)
	o.Consent = func() Status { return Status{Mode: Off} }
	o.Install = func() InstallState { t.Fatal("read the install state with telemetry off"); return InstallState{} }
	Send(context.Background(), o, []Event{Of(a.TrackDramLogin, a.DramLoginProperties{Method: a.DramLoginMethod_Browser})})
}
