package auth

import (
	"cmp"
	"context"
	"fmt"

	"golang.org/x/oauth2"
)

// Device logs in with the device authorization flow: the user enters a code
// at an Auth0 address on any device while this polls for the token. It needs
// no browser or port on this machine.
func (c Config) Device(ctx context.Context, f Flow) (*oauth2.Token, error) {
	o := c.oauth2()
	verifier := oauth2.GenerateVerifier()
	da, err := o.DeviceAuth(ctx, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("audience", c.Audience))
	if err != nil {
		return nil, fmt.Errorf("could not start the device login: %w", deniedFromOAuth(err))
	}
	// The complete address carries the code, so a browser opened at it only
	// asks the user to confirm.
	open := cmp.Or(da.VerificationURIComplete, da.VerificationURI)
	f.show(da.VerificationURI, da.UserCode, open)
	token, err := o.DeviceAccessToken(ctx, da, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, deniedFromOAuth(err)
	}
	return token, nil
}
