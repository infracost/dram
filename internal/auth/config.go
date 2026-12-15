// Package auth logs in to Infracost Cloud through Auth0 and keeps the token in
// the file the infracost CLI uses, so a login with either tool works for both.
// It prints nothing: the caller shows the addresses and codes a flow hands it.
package auth

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/oauth2"
)

const (
	Production  = "prod"
	Development = "dev"
	Local       = "local"
)

// EnvironmentVar picks the Auth0 tenant: prod (the default), dev or local.
const EnvironmentVar = "INFRACOST_CLI_ENVIRONMENT"

// defaultCallbackPort is the localhost port Auth0 allows as a redirect for the
// CLI applications.
const defaultCallbackPort = 26372

// tenant is one Auth0 application. The client ids must stay the infracost
// CLI's: Auth0 binds a refresh token to the client that was issued it, so a
// different client could not refresh a token the other tool saved.
type tenant struct{ clientID, endpoint, audience string }

var tenants = map[string]tenant{
	Production:  {"uMF6vrdl42thCHGI6Os6UqMqr2Px412O", "login.infracost.io", "https://dashboard.api.infracost.io"},
	Development: {"tpEor2E0AXg7JntyL5pCYq9KNaFdmScL", "login.dev.infracost.io", "https://dashboard.api.dev.infracost.io"},
	Local:       {"tpEor2E0AXg7JntyL5pCYq9KNaFdmScL", "login.dev.infracost.io", "https://dashboard.api.dev.infracost.io"},
}

// scopes are the infracost CLI's, plus openid and email so Auth0 returns an ID
// token naming who logged in. The access token carries no email.
var scopes = []string{"openid", "email", "offline_access", "orgs:read", "policies:read", "prices:read", "runs:write"}

// Config says which Auth0 application to use and where the shared files are.
type Config struct {
	ClientID string
	// Endpoint is the Auth0 domain. A value with a scheme is used as the base
	// URL as it is, which tests use to point at a local server.
	Endpoint     string
	Audience     string
	CallbackPort int
	// TokenPath is the shared token file; UserPath is the infracost CLI's user
	// cache, read only for the selected organization of the same user.
	TokenPath string
	UserPath  string
}

// New returns the configuration for INFRACOST_CLI_ENVIRONMENT, with the
// infracost CLI's environment variable overrides applied.
func New() (Config, error) {
	environment := cmp.Or(os.Getenv(EnvironmentVar), Production)
	t, ok := tenants[environment]
	if !ok {
		return Config{}, fmt.Errorf("unknown environment %q: use prod, dev or local", environment)
	}
	c := Files()
	c.ClientID = envOr("INFRACOST_CLI_OAUTH_CLIENT_ID", t.clientID)
	c.Endpoint = envOr("INFRACOST_CLI_OAUTH_ENDPOINT", t.endpoint)
	c.Audience = envOr("INFRACOST_CLI_OAUTH_AUDIENCE", t.audience)
	c.CallbackPort = defaultCallbackPort
	if v := os.Getenv("INFRACOST_CLI_OAUTH_CALLBACK_PORT"); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port <= 0 || port > 65535 {
			return Config{}, fmt.Errorf("INFRACOST_CLI_OAUTH_CALLBACK_PORT must be a port number, got %q", v)
		}
		c.CallbackPort = port
	}
	return c, nil
}

// Files returns a Config naming only the shared files, which is all reading
// or removing the saved login needs. Every environment uses the same files.
func Files() Config {
	return Config{
		TokenPath: os.ExpandEnv(envOr("INFRACOST_CLI_OAUTH_TOKEN_CACHE_PATH", configFile("token.json"))),
		UserPath:  os.ExpandEnv(envOr("INFRACOST_CLI_USER_CACHE_PATH", configFile("user.json"))),
	}
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// configFile is where the infracost CLI keeps name: the user config
// directory, then ~/.infracost, then .infracost in the working directory.
func configFile(name string) string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "infracost", name)
	}
	if dir, err := os.UserHomeDir(); err == nil {
		return filepath.Join(dir, ".infracost", name)
	}
	return filepath.Join(".infracost", name)
}

func (c Config) baseURL() string {
	if strings.Contains(c.Endpoint, "://") {
		return strings.TrimSuffix(c.Endpoint, "/")
	}
	return "https://" + c.Endpoint
}

func (c Config) oauth2() *oauth2.Config {
	base := c.baseURL()
	return &oauth2.Config{
		ClientID: c.ClientID,
		Endpoint: oauth2.Endpoint{
			AuthURL:       base + "/authorize",
			DeviceAuthURL: base + "/oauth/device/code",
			TokenURL:      base + "/oauth/token",
			// A public client has no secret, so client_id goes in the form.
			// Auto-detection would send a failed Basic header first, and
			// repeat a refresh Auth0 rejected.
			AuthStyle: oauth2.AuthStyleInParams,
		},
		RedirectURL: fmt.Sprintf("http://localhost:%d/callback", c.CallbackPort),
		Scopes:      scopes,
	}
}
