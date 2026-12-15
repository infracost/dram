package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"syscall"
	"time"

	"golang.org/x/oauth2"
)

// ErrPortInUse is returned by the browser flow when the localhost callback
// port is taken or cannot be opened; the device flow needs no port.
var ErrPortInUse = errors.New("the login callback port is in use")

// Flow is how a login reaches the user.
type Flow struct {
	// Show is given the address to visit and, for the device flow, the code
	// to enter there. It is called once, before the flow waits.
	Show func(url, code string)
	// Open opens a browser at url. When it is nil or fails, the user opens
	// the address Show was given.
	Open func(url string) error
}

func (f Flow) show(url, code, open string) {
	if f.Show != nil {
		f.Show(url, code)
	}
	if f.Open != nil {
		_ = f.Open(open)
	}
}

type callback struct {
	code string
	err  error
}

// Browser logs in with the authorization code flow and PKCE: Auth0 redirects
// the browser to a server on localhost with a code, exchanged for a token.
func (c Config) Browser(ctx context.Context, f Flow) (*oauth2.Token, error) {
	listeners, err := c.listen()
	if err != nil {
		return nil, err
	}
	o := c.oauth2()
	verifier := oauth2.GenerateVerifier()
	state := rand.Text()
	authURL := o.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("audience", c.Audience),
		oauth2.SetAuthURLParam("icSource", "cli"))

	done := make(chan callback, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			// Not this login's redirect, perhaps an old tab: keep waiting.
			w.WriteHeader(http.StatusBadRequest)
			page(w, "Login failed", "This page did not come from the login you started. Use the browser window your terminal opened.")
			return
		}
		var result callback
		switch {
		case q.Get("error") != "":
			d := denied(q.Get("error"), q.Get("error_description"))
			result.err = d
			page(w, "Login failed", d.Error())
		case q.Get("code") == "":
			result.err = errors.New("the login callback carried no code; log in again")
			page(w, "Login failed", "Auth0 returned no code. Log in again from your terminal.")
		default:
			result.code = q.Get("code")
			page(w, "Logged in", "You can close this window and return to your terminal.")
		}
		select {
		case done <- result:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	serveErr := make(chan error, len(listeners))
	for _, l := range listeners {
		go func() {
			if err := server.Serve(l); !errors.Is(err, http.ErrServerClosed) {
				serveErr <- err
			}
		}()
	}
	defer func() {
		// Shutdown lets the browser finish loading the page before closing.
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()

	f.show(authURL, "", authURL)
	var result callback
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-serveErr:
		return nil, fmt.Errorf("the login callback server stopped: %w", err)
	case result = <-done:
	}
	if result.err != nil {
		return nil, result.err
	}
	token, err := o.Exchange(ctx, result.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("could not exchange the login code for a token: %w", deniedFromOAuth(err))
	}
	return token, nil
}

// listen opens the callback port on IPv4 and IPv6 loopback, since localhost
// may resolve to either.
func (c Config) listen() ([]net.Listener, error) {
	addrs := [][2]string{{"tcp4", fmt.Sprintf("127.0.0.1:%d", c.CallbackPort)}, {"tcp6", fmt.Sprintf("[::1]:%d", c.CallbackPort)}}
	// Another process may hold the port on one family only; a listener on
	// the other would never see the callback.
	for _, a := range addrs {
		if conn, err := net.DialTimeout(a[0], a[1], 100*time.Millisecond); err == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("%w (port %d)", ErrPortInUse, c.CallbackPort)
		}
	}
	var listeners []net.Listener
	var last error
	for _, a := range addrs {
		l, err := net.Listen(a[0], a[1])
		if errors.Is(err, syscall.EADDRINUSE) {
			for _, open := range listeners {
				_ = open.Close()
			}
			return nil, fmt.Errorf("%w (port %d)", ErrPortInUse, c.CallbackPort)
		}
		if err != nil {
			last = err
			continue
		}
		listeners = append(listeners, l)
	}
	if len(listeners) == 0 {
		return nil, fmt.Errorf("%w (port %d): %w", ErrPortInUse, c.CallbackPort, last)
	}
	return listeners, nil
}

func page(w http.ResponseWriter, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = pageTemplate.Execute(w, struct{ Title, Body string }{title, body})
}

var pageTemplate = template.Must(template.New("callback").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Infracost</title>
<style>
body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
       background: #F5F5F9; color: #0E0E26; display: flex; align-items: center;
       justify-content: center; height: 100vh; margin: 0; }
.card { background: #fff; border: 1px solid #DCD8E1; border-radius: 8px;
        padding: 32px 40px; max-width: 480px; text-align: center; }
h1 { color: #2A2A5B; margin: 0 0 12px; font-size: 22px; }
p  { color: #55567D; margin: 0; line-height: 1.5; }
</style>
</head>
<body>
<div class="card"><h1>{{.Title}}</h1><p>{{.Body}}</p></div>
</body>
</html>`))
