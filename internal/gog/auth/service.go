package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
)

// Client is an OAuth2 client of GOG's: Galaxy's own, or a game's.
type Client struct {
	ID     string
	Secret string
}

// Galaxy is GOG Galaxy's client. Its secret is public: GOG registers no third-party clients, so
// every community client uses it.
var Galaxy = Client{ // a published, shared client secret, not a credential of ours
	ID:     "46899977096215655",
	Secret: "9d85c43b1482497dbbce61f6e4aa173a433796eeae2ca8c5f6129f2dc4de46d9",
}

// RedirectURL is where GOG sends the browser after sign-in. GOG refuses any other address, loopback
// included, so the app must watch the browser arrive here; see CodeFromRedirect.
const RedirectURL = "https://embed.gog.com/on_login_success?origin=client"

// expirySkew is how long before its real expiry a token is treated as expired.
const expirySkew = time.Minute

// Service drives the OAuth2 flow and keeps a usable access token.
//
// Its http.Client must not sign requests with Transport, which would recurse.
type Service struct {
	client  *http.Client
	store   Store
	refresh chan struct{} // held while a refresh runs, so concurrent callers make one

	mu        sync.Mutex
	listeners []func()
}

// NewService returns a service that asks GOG through client and keeps tokens in store.
func NewService(client *http.Client, store Store) *Service {
	return &Service{client: client, store: store, refresh: make(chan struct{}, 1)}
}

// OnSignInRequired registers f to run when only signing in again can help. It runs on whichever
// goroutine noticed, and maybe several times for one expiry.
func (s *Service) OnSignInRequired(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listeners = append(s.listeners, f)
}

// ReportSignInRequired tells the listeners the session is dead, when an API noticed first.
func (s *Service) ReportSignInRequired() {
	s.mu.Lock()
	listeners := append([]func(){}, s.listeners...)
	s.mu.Unlock()
	for _, f := range listeners {
		f()
	}
}

// AuthorizationURL is the page to open in a browser to sign in.
func (s *Service) AuthorizationURL() string {
	return tokenURL("auth", url.Values{
		"client_id":     {Galaxy.ID},
		"redirect_uri":  {RedirectURL},
		"response_type": {"code"},
		"layout":        {"client2"},
	})
}

// CodeFromRedirect returns the authorization code in GOG's redirect address, and false for any
// other.
func CodeFromRedirect(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	want, _ := url.Parse(RedirectURL)
	if !strings.EqualFold(u.Scheme, want.Scheme) || !strings.EqualFold(u.Host, want.Host) ||
		!strings.EqualFold(u.Path, want.Path) {
		return "", false
	}
	for key, values := range u.Query() {
		if strings.EqualFold(key, "code") && len(values) > 0 && values[0] != "" {
			return values[0], true
		}
	}
	return "", false
}

// ExchangeCode trades an authorization code for tokens and stores them. A refused code does not run
// the sign-in listeners: the user is signing in already.
func (s *Service) ExchangeCode(ctx context.Context, code string) (Tokens, error) {
	t, err := s.requestTokens(ctx, url.Values{
		"client_id":     {Galaxy.ID},
		"client_secret": {Galaxy.Secret},
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {RedirectURL},
	})
	if err != nil {
		return Tokens{}, err
	}
	if err := s.store.Save(t); err != nil {
		return Tokens{}, err
	}
	return t, nil
}

// Stored returns the stored credentials as they are, or ErrNotSignedIn.
func (s *Service) Stored() (Tokens, error) { return s.store.Load() }

// Token returns a token valid now, refreshing the stored one first if it has expired.
func (s *Service) Token(ctx context.Context) (Tokens, error) {
	t, err := s.signal(s.store.Load())
	if err != nil {
		return Tokens{}, err
	}
	if t.Expired(time.Now(), expirySkew) {
		return s.Refresh(ctx, t.AccessToken)
	}
	return t, nil
}

// Refresh refreshes the stored credentials, unless another caller has already replaced stale.
func (s *Service) Refresh(ctx context.Context, stale string) (Tokens, error) {
	select {
	case s.refresh <- struct{}{}:
	case <-ctx.Done():
		return Tokens{}, fmt.Errorf("auth: %w", ctx.Err())
	}
	defer func() { <-s.refresh }()

	current, err := s.signal(s.store.Load())
	if err != nil {
		return Tokens{}, err
	}
	if current.AccessToken != stale && !current.Expired(time.Now(), expirySkew) {
		return current, nil
	}
	refreshed, err := s.signal(s.requestTokens(ctx, url.Values{
		"client_id":     {Galaxy.ID},
		"client_secret": {Galaxy.Secret},
		"grant_type":    {"refresh_token"},
		"refresh_token": {current.RefreshToken},
	}))
	if err != nil {
		return Tokens{}, err
	}
	if err := s.store.Save(refreshed); err != nil {
		return Tokens{}, err
	}
	return refreshed, nil
}

// TokenForClient trades the refresh token for a token issued to another client: a game's own, which
// its Galaxy SDK expects. It leaves the user's session alone, and is not stored.
//
// A refusal never runs the sign-in listeners: a 403 means the account does not own the game.
func (s *Service) TokenForClient(ctx context.Context, c Client, openID bool) (Tokens, error) {
	if c.ID == "" || c.Secret == "" {
		return Tokens{}, errors.New("auth: a client needs an id and a secret")
	}
	current, err := s.signal(s.store.Load())
	if err != nil {
		return Tokens{}, err
	}
	query := url.Values{
		"client_id":           {c.ID},
		"client_secret":       {c.Secret},
		"grant_type":          {"refresh_token"},
		"refresh_token":       {current.RefreshToken},
		"without_new_session": {"1"},
	}
	if openID {
		query.Set("scope", "openid")
	}
	t, err := s.requestTokens(ctx, query)
	if refused, ok := errors.AsType[*Error](err); ok {
		refused.SignInRequired = false
		refused.msg = fmt.Sprintf(
			"GOG refused a token for client %s (%d)",
			c.ID,
			refused.StatusCode,
		)
	}
	return t, err
}

// SignOut forgets the stored credentials.
func (s *Service) SignOut() error { return s.store.Clear() }

// signal runs the sign-in listeners if err calls for it, and passes its arguments on.
func (s *Service) signal(t Tokens, err error) (Tokens, error) {
	if SignInRequired(err) {
		s.ReportSignInRequired()
	}
	return t, err
}

// tokenResponse is the body of auth.gog.com/token.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	UserID       string `json:"user_id"`
	SessionID    string `json:"session_id"`
}

func (s *Service) requestTokens(ctx context.Context, query url.Values) (Tokens, error) {
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		tokenURL("token", query),
		http.NoBody,
	)
	if err != nil {
		return Tokens{}, fmt.Errorf("auth: %w", err)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return Tokens{}, fmt.Errorf("auth: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return Tokens{}, refusal(resp, string(body))
	}
	var payload tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return Tokens{}, fmt.Errorf("auth: unreadable token response: %w", err)
	}
	if payload.AccessToken == "" || payload.RefreshToken == "" {
		return Tokens{}, errors.New("auth: GOG returned a token response with no usable tokens")
	}
	return Tokens{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(payload.ExpiresIn) * time.Second),
		UserID:       payload.UserID,
		SessionID:    payload.SessionID,
	}, nil
}

func tokenURL(path string, query url.Values) string {
	return gog.AuthHost + "/" + path + "?" + query.Encode()
}
