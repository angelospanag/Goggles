// Package auth signs in to GOG with OAuth2 and keeps the session alive.
//
// Service exchanges the authorization code, refreshes tokens, and tells listeners when only signing
// in again can help. Store is where the tokens are kept. Transport signs a client's requests,
// refreshing once when GOG refuses one.
package auth

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Tokens is a stored set of credentials, with an absolute expiry rather than the wire's relative
// one.
type Tokens struct {
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	ExpiresAt    time.Time `json:"expiresAt"`
	UserID       string    `json:"userId,omitempty"`
	SessionID    string    `json:"sessionId,omitempty"`
}

// Expired reports whether the access token is expired at now, or will be within skew.
func (t Tokens) Expired(now time.Time, skew time.Duration) bool {
	return !now.Add(skew).Before(t.ExpiresAt)
}

// ErrNotSignedIn reports that no credentials are stored.
var ErrNotSignedIn = errors.New("auth: no GOG credentials are stored; sign in first")

// Error is GOG refusing a token request.
type Error struct {
	StatusCode int
	Body       string
	// SignInRequired is true when GOG refused the credentials, not for rate limiting or server
	// failures.
	SignInRequired bool
	msg            string
}

func (e *Error) Error() string { return "auth: " + e.msg }

// SignInRequired reports whether only signing in again can help: nothing is stored, or GOG refused
// it.
func SignInRequired(err error) bool {
	if errors.Is(err, ErrNotSignedIn) {
		return true
	}
	var authErr *Error
	return errors.As(err, &authErr) && authErr.SignInRequired
}

func refusal(resp *http.Response, body string) *Error {
	return &Error{
		StatusCode: resp.StatusCode,
		Body:       body,
		// Other 4xx codes (429, 408) and every 5xx say nothing about the credentials.
		SignInRequired: resp.StatusCode == http.StatusBadRequest ||
			resp.StatusCode == http.StatusUnauthorized ||
			resp.StatusCode == http.StatusForbidden,
		msg: fmt.Sprintf("GOG rejected the token request (%s)", resp.Status),
	}
}
