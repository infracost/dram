package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"golang.org/x/oauth2"
)

// DeniedError is Auth0 refusing a login: the browser callback carried an
// error, or the device flow's token request returned one.
type DeniedError struct {
	Code        string
	Description string
	// UnverifiedEmail is set when Auth0's post-login action denied the login
	// because the email is not verified yet.
	UnverifiedEmail bool
}

func (e *DeniedError) Error() string {
	switch {
	case e.UnverifiedEmail:
		return "your email is not verified yet: open the verification link Infracost sent you, then log in again"
	case e.Description != "":
		return "login was denied: " + e.Description
	}
	return fmt.Sprintf("login was denied (%s)", e.Code)
}

// denied reads Auth0's error. The post-login action encodes some reasons as
// base64 JSON such as {"error":"unverified_email"}; any other description is
// kept as Auth0 sent it.
func denied(code, description string) *DeniedError {
	e := &DeniedError{Code: code, Description: description}
	b, err := base64.StdEncoding.DecodeString(description)
	if err != nil || description == "" {
		return e
	}
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &payload) == nil && payload.Error == "unverified_email" {
		e.UnverifiedEmail = true
		e.Description = payload.Error
	}
	return e
}

// deniedFromOAuth turns an OAuth error response into a DeniedError and leaves
// any other error alone.
func deniedFromOAuth(err error) error {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) && re.ErrorCode != "" {
		return denied(re.ErrorCode, re.ErrorDescription)
	}
	return err
}
