package auth

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"golang.org/x/oauth2"
)

// ErrNotLoggedIn is returned when there is no token, or it expired and cannot
// be refreshed.
var ErrNotLoggedIn = errors.New("not logged in to Infracost Cloud")

// lockWait is how long to wait for another dram process holding the
// token lock.
const lockWait = 10 * time.Second

// stored is the token file. Its fields are oauth2.Token's JSON, which is what
// the infracost CLI reads and writes, plus the ID token. The infracost CLI
// ignores id_token and drops it when it rewrites the file.
type stored struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
	ExpiresIn    int64     `json:"expires_in,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
}

func (s stored) oauth2() *oauth2.Token {
	return &oauth2.Token{AccessToken: s.AccessToken, TokenType: s.TokenType, RefreshToken: s.RefreshToken, Expiry: s.Expiry, ExpiresIn: s.ExpiresIn}
}

func (s stored) usable() bool { return s.oauth2().Valid() }

// fromOAuth2 is t as the token file stores it. A refresh response can leave
// out the ID token and the refresh token, so previous supplies them.
func fromOAuth2(t *oauth2.Token, previous stored) stored {
	s := stored{AccessToken: t.AccessToken, TokenType: t.TokenType, RefreshToken: cmp.Or(t.RefreshToken, previous.RefreshToken), Expiry: t.Expiry, ExpiresIn: t.ExpiresIn, IDToken: previous.IDToken}
	if id, _ := t.Extra("id_token").(string); id != "" {
		s.IDToken = id
	}
	return s
}

// load reads the token file; a missing file is a zero token and no error.
// The infracost CLI rewrites the file in place without the lock, so a read
// that lands mid-write is tried once more before it is reported.
func (c Config) load() (stored, error) {
	s, err := c.read()
	if syntax := (*json.SyntaxError)(nil); errors.As(err, &syntax) {
		time.Sleep(50 * time.Millisecond)
		s, err = c.read()
	}
	return s, err
}

func (c Config) read() (stored, error) {
	b, err := os.ReadFile(c.TokenPath)
	if errors.Is(err, os.ErrNotExist) {
		return stored{}, nil
	}
	if err != nil {
		return stored{}, fmt.Errorf("could not read the Infracost token %s: %w", c.TokenPath, err)
	}
	var s stored
	if err := json.Unmarshal(b, &s); err != nil {
		return stored{}, fmt.Errorf("the Infracost token %s is not valid JSON (log in again to replace it): %w", c.TokenPath, err)
	}
	return s, nil
}

// write replaces the token file in one rename. The caller holds the lock.
func (c Config) write(s stored) error {
	b, err := json.Marshal(s) // #nosec G117 -- the token file holds the token; it is written 0600
	if err != nil {
		return err
	}
	if err := fsutil.AtomicBytes(c.TokenPath, append(b, '\n')); err != nil {
		return fmt.Errorf("could not save the Infracost token %s: %w", c.TokenPath, err)
	}
	return nil
}

func (c Config) lock() (func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	return fsutil.Lock(ctx, c.TokenPath+".lock")
}

// Save stores a token a login returned. The infracost CLI's user cache is
// removed unless it names the same user, so another user's organization is
// not used with this login; the infracost CLI fetches it again.
func (c Config) Save(t *oauth2.Token) error {
	release, err := c.lock()
	if err != nil {
		return err
	}
	defer release()
	s := fromOAuth2(t, stored{})
	if err := c.write(s); err != nil {
		return err
	}
	if !c.user().belongsTo(s.email()) {
		return c.removeUserCache()
	}
	return nil
}

// Remove deletes the token file and the infracost CLI's user cache, as the
// infracost CLI's logout does. It reports whether there was a token.
func (c Config) Remove() (bool, error) {
	release, err := c.lock()
	if err != nil {
		return false, err
	}
	defer release()
	if err := c.removeUserCache(); err != nil {
		return false, err
	}
	err = os.Remove(c.TokenPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("could not remove the Infracost token %s: %w", c.TokenPath, err)
	}
	return true, nil
}

func (c Config) removeUserCache() error {
	if err := os.Remove(c.UserPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("could not remove the infracost CLI's user cache %s: %w", c.UserPath, err)
	}
	return nil
}

// refreshTimeout bounds a refresh, which holds the lock while it waits on
// Auth0.
const refreshTimeout = 30 * time.Second

// Refresh renews an expired saved login, so the next Saved finds it valid.
// It does nothing without a login or while the access token is valid. The
// refresh happens under the lock and after a second read, so a token another
// process just refreshed is used instead of spending (and, with Auth0's
// rotation, invalidating) the same refresh token twice. The infracost CLI
// does not take the lock, so a refresh Auth0 rejects is tried once more when
// the file has a different refresh token by then.
func (c Config) Refresh(ctx context.Context) error {
	if s, err := c.load(); err != nil || s.usable() || s.RefreshToken == "" {
		return err
	}
	release, err := c.lock()
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	spent := ""
	for {
		s, err := c.load()
		if err != nil || s.usable() {
			return err
		}
		if s.RefreshToken == "" || s.RefreshToken == spent {
			return fmt.Errorf("%w: the saved login has expired", ErrNotLoggedIn)
		}
		fresh, err := c.oauth2().TokenSource(ctx, &oauth2.Token{RefreshToken: s.RefreshToken}).Token()
		if re := (*oauth2.RetrieveError)(nil); errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
			spent = s.RefreshToken
			continue
		}
		if err != nil {
			return fmt.Errorf("could not refresh the Infracost login: %w", err)
		}
		return c.write(fromOAuth2(fresh, s))
	}
}

// Saved returns the saved access token while it is still valid, and never
// refreshes it, so a caller on a short deadline cannot spend the refresh
// token.
func (c Config) Saved() (*oauth2.Token, error) {
	s, err := c.load()
	if err != nil {
		return nil, err
	}
	if !s.usable() {
		return nil, ErrNotLoggedIn
	}
	return s.oauth2(), nil
}

// ForProduction reports whether t is for the production API, read from its
// audience without checking the signature.
func ForProduction(t *oauth2.Token) bool {
	want := tenants[Production].audience
	switch aud := claims(t.AccessToken)["aud"].(type) {
	case string:
		return aud == want
	case []any:
		for _, a := range aud {
			if a == want {
				return true
			}
		}
	}
	return false
}

// Identity is who the saved token belongs to, read without a network call.
type Identity struct {
	Email   string `json:"email,omitempty"`
	Subject string `json:"subject,omitempty"`
	// Expires is when the access token expires; a refresh token renews it.
	Expires time.Time `json:"expires"`
	// Org is the infracost CLI's selected organization, when it saved one.
	Org *Org `json:"org,omitempty"`
}

// Name is the email when known, otherwise the Auth0 subject.
func (i Identity) Name() string {
	if i.Email != "" {
		return i.Email
	}
	return i.Subject
}

// Who reads the token file and names its owner. It returns ErrNotLoggedIn
// when there is no token, or its access token expired with nothing to renew it.
func (c Config) Who() (*Identity, error) {
	s, err := c.load()
	if err != nil {
		return nil, err
	}
	if !s.usable() && s.RefreshToken == "" {
		return nil, ErrNotLoggedIn
	}
	id := &Identity{Expires: s.Expiry, Email: s.email()}
	id.Subject, _ = claims(s.IDToken)["sub"].(string)
	if id.Subject == "" {
		id.Subject, _ = claims(s.AccessToken)["sub"].(string)
	}
	// The user cache is the infracost CLI's and may be from an earlier login.
	if user := c.user(); user.belongsTo(id.Email) {
		id.Org = user.selected()
	}
	return id, nil
}

// email is the ID token's email, else the access token's.
func (s stored) email() string {
	if e := emailClaim(claims(s.IDToken)); e != "" {
		return e
	}
	return emailClaim(claims(s.AccessToken))
}

// claims decodes a JWT's payload without checking its signature: it only
// names the user, and the API checks the token on every request.
func claims(jwt string) map[string]any {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

// emailClaim reads email, or a namespaced custom claim ending in /email.
func emailClaim(m map[string]any) string {
	if v, ok := m["email"].(string); ok {
		return v
	}
	for k, v := range m {
		if s, ok := v.(string); ok && strings.HasSuffix(k, "/email") {
			return s
		}
	}
	return ""
}
