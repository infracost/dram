package telemetry

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/infracost/dram/internal/fsutil"
)

const (
	// DefaultEndpoint is Infracost's API, the one endpoint a login is sent to.
	DefaultEndpoint = "https://dashboard.api.infracost.io"
	sendTimeout     = 2 * time.Second
	installIDFile   = "install-id"
)

// loginEndpoint is the one endpoint a login is sent to. Tests point it at a
// local server.
var loginEndpoint = DefaultEndpoint

// sharedIDFile is the install id the infracost CLI and LSP share. Dram only
// reads it, so an opt-out in dram does not reset their id.
var sharedIDFile = sharedIDPath()

// Options say where a command's events go and how consent is read. An empty
// Endpoint is DefaultEndpoint. Identity, when set, is read once before sending,
// and only for DefaultEndpoint: another endpoint never receives the login.
type Options struct {
	State    string
	Version  string
	Endpoint string
	Consent  func() Status
	Identity func() Identity
}

// Identity is the Infracost Cloud login events are sent with, so the API can
// attach the events to the user. A zero Identity sends them without one.
type Identity struct {
	Token string
	OrgID string
}

// Send reads consent once and sends one command's events when telemetry is
// on. Failures are ignored.
func Send(ctx context.Context, o Options, events []Event) {
	switch o.Consent().Mode {
	case Off:
		// Opting back in starts with a new install id.
		_ = os.Remove(filepath.Join(o.State, installIDFile))
	case On:
		send(ctx, o, events)
	}
}

// send posts each event, and stops at the first that fails.
func send(ctx context.Context, o Options, events []Event) {
	if len(events) == 0 {
		return
	}
	id, err := installID(o.State)
	if err != nil {
		slog.Debug("telemetry not sent", "err", err)
		return
	}
	endpoint := cmp.Or(o.Endpoint, DefaultEndpoint)
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	// A redirect could carry the login to another scheme or host.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var who Identity
	if o.Identity != nil && endpoint == loginEndpoint {
		who = o.Identity()
	}
	base := baseEnv(o.Version, id)
	for _, e := range events {
		if err := post(ctx, client, endpoint, e, base, who); err != nil {
			slog.Debug("telemetry not sent", "event", e.Name(), "err", err)
			return
		}
	}
}

func post(ctx context.Context, client *http.Client, endpoint string, e Event, base map[string]any, who Identity) error {
	props, err := json.Marshal(e)
	if err != nil {
		return nil
	}
	env := maps.Clone(base)
	if err := json.Unmarshal(props, &env); err != nil {
		return nil
	}
	env["eventId"] = randomID()
	body, err := json.Marshal(map[string]any{"event": e.Name(), "env": env})
	if err != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(endpoint, "/")+"/event", bytes.NewReader(body)) // #nosec G704 -- the telemetry endpoint, overridable only by the environment
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if who.Token != "" {
		req.Header.Set("Authorization", "Bearer "+who.Token)
		if who.OrgID != "" {
			req.Header.Set("X-Infracost-Org-Id", who.OrgID)
		}
	}
	resp, err := client.Do(req) // #nosec G704 -- the telemetry endpoint, overridable only by the environment
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("telemetry endpoint: %s", resp.Status)
	}
	return nil
}

func baseEnv(cliVersion, installID string) map[string]any {
	return map[string]any{
		"caller":    "dram",
		"version":   string(VersionOf(cliVersion)),
		"installId": installID,
		"os":        string(OSOf(runtime.GOOS)),
		"arch":      runtime.GOARCH,
	}
}

// installID is the id the infracost CLI and LSP share, if one is saved. Else
// it is dram's own random id kept in state, made on first use under a lock,
// so two commands finishing together agree on one id.
func installID(state string) (string, error) {
	if id, ok := readSharedID(sharedIDFile); ok {
		return id, nil
	}
	path := filepath.Join(state, installIDFile)
	if id, ok := readInstallID(path); ok {
		return id, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	release, err := fsutil.Lock(ctx, path+".lock")
	if err != nil {
		return "", err
	}
	defer release()
	if id, ok := readInstallID(path); ok {
		return id, nil
	}
	id := randomID()
	return id, fsutil.AtomicBytes(path, []byte(id+"\n"))
}

func readInstallID(path string) (string, bool) {
	b, err := os.ReadFile(path) // #nosec G304 G703 -- the install id file in the state directory
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(b))
	return id, len(id) == 32
}

// readSharedID accepts only a UUID other than the nil UUID, which the CLI
// writes when it cannot save an id.
func readSharedID(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	b, err := os.ReadFile(path) // #nosec G304 G703 -- the infracost CLI's install id file
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(b))
	return id, len(id) == 36 && strings.Count(id, "-") == 4 && id != "00000000-0000-0000-0000-000000000000"
}

// sharedIDPath is where the infracost CLI and LSP keep their install id.
func sharedIDPath() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "infracost", "installId")
	}
	if dir, err := os.UserHomeDir(); err == nil {
		return filepath.Join(dir, ".infracost", "installId")
	}
	return filepath.Join(".infracost", "installId")
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
