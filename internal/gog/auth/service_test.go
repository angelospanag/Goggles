package auth

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

const tokenJSON = `{
  "access_token": "access-1",
  "refresh_token": "refresh-1",
  "expires_in": 3600,
  "token_type": "bearer",
  "user_id": "48485266454929432",
  "session_id": "session-1"
}`

func stored(expiresIn time.Duration) *Tokens {
	return &Tokens{
		AccessToken:  "stored-access",
		RefreshToken: "stored-refresh",
		ExpiresAt:    time.Now().Add(expiresIn),
	}
}

func newService(tr *gogtest.Transport, initial *Tokens) (*Service, *MemoryStore) {
	store := NewMemoryStore(initial)
	return NewService(tr.Client(), store), store
}

func countSignals(s *Service) *int {
	n := new(int)
	var mu sync.Mutex
	s.OnSignInRequired(func() { mu.Lock(); *n++; mu.Unlock() })
	return n
}

func TestAuthorizationURLCarriesGalaxysParameters(t *testing.T) {
	s, _ := newService(gogtest.Answer(200, tokenJSON), nil)
	u, err := url.Parse(s.AuthorizationURL())
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != "https://auth.gog.com/auth" {
		t.Errorf("endpoint %q", got)
	}
	q := u.Query()
	for key, want := range map[string]string{
		"client_id":     "46899977096215655",
		"response_type": "code",
		"layout":        "client2",
		"redirect_uri":  "https://embed.gog.com/on_login_success?origin=client",
	} {
		if q.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
}

func TestCodeFromRedirect(t *testing.T) {
	code, ok := CodeFromRedirect("https://embed.gog.com/on_login_success?origin=client&code=abc123")
	if !ok || code != "abc123" {
		t.Errorf("got %q, %v", code, ok)
	}
	for _, other := range []string{
		"https://auth.gog.com/auth?client_id=46899977096215655",
		"https://embed.gog.com/on_login_success?origin=client",
		"https://embed.gog.com/something_else?code=abc123",
	} {
		if code, ok := CodeFromRedirect(other); ok || code != "" {
			t.Errorf("%s: got %q, %v", other, code, ok)
		}
	}
}

func TestExchangeCodeStoresTokensWithAnAbsoluteExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := gogtest.Answer(200, tokenJSON)
		s, store := newService(tr, nil)

		got, err := s.ExchangeCode(t.Context(), "the-code")
		if err != nil {
			t.Fatal(err)
		}
		if got.AccessToken != "access-1" || got.RefreshToken != "refresh-1" ||
			got.UserID != "48485266454929432" {
			t.Errorf("tokens %+v", got)
		}
		if !got.ExpiresAt.Equal(time.Now().Add(time.Hour)) {
			t.Errorf("expires at %v", got.ExpiresAt)
		}
		if saved, _ := store.Load(); saved != got {
			t.Errorf("stored %+v", saved)
		}
		q := tr.Requests()[0].URL.Query()
		if q.Get("grant_type") != "authorization_code" || q.Get("code") != "the-code" ||
			q.Get("client_secret") == "" {
			t.Errorf("query %v", q)
		}
	})
}

func TestARefusedCodeIsReportedWithItsBodyAndRunsNoListener(t *testing.T) {
	s, _ := newService(gogtest.Answer(http.StatusBadRequest, `{"error":"invalid_grant"}`), nil)
	signals := countSignals(s)

	_, err := s.ExchangeCode(t.Context(), "stale-code")
	var refused *Error
	if !errors.As(err, &refused) {
		t.Fatalf("err %v", err)
	}
	if refused.StatusCode != http.StatusBadRequest ||
		!strings.Contains(refused.Body, "invalid_grant") ||
		!refused.SignInRequired {
		t.Errorf("error %+v", refused)
	}
	if *signals != 0 {
		t.Errorf("%d sign-in signals", *signals)
	}
}

func TestATransientFailureDoesNotRequireSigningInAgain(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusRequestTimeout, http.StatusServiceUnavailable} {
		synctest.Test(t, func(t *testing.T) {
			s, _ := newService(gogtest.Answer(status, "{}"), stored(-time.Minute))
			signals := countSignals(s)

			_, err := s.Token(t.Context())
			if err == nil || SignInRequired(err) {
				t.Errorf("%d: err %v", status, err)
			}
			if *signals != 0 {
				t.Errorf("%d: %d sign-in signals", status, *signals)
			}
		})
	}
}

func TestARefusedRefreshRequiresSigningInAgain(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden} {
		synctest.Test(t, func(t *testing.T) {
			s, _ := newService(
				gogtest.Answer(status, `{"error":"invalid_grant"}`),
				stored(-time.Minute),
			)
			signals := countSignals(s)

			if _, err := s.Token(t.Context()); !SignInRequired(err) {
				t.Errorf("%d: err %v", status, err)
			}
			if *signals != 1 {
				t.Errorf("%d: %d sign-in signals", status, *signals)
			}
		})
	}
}

func TestTokenWithNothingStored(t *testing.T) {
	s, _ := newService(gogtest.Answer(200, tokenJSON), nil)
	signals := countSignals(s)

	if _, err := s.Token(t.Context()); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("err %v", err)
	}
	if *signals != 1 {
		t.Errorf("%d sign-in signals", *signals)
	}
}

func TestTokenReturnsALiveTokenWithoutAskingGOG(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := gogtest.Answer(200, tokenJSON)
		s, _ := newService(tr, stored(30*time.Minute))

		got, err := s.Token(t.Context())
		if err != nil || got.AccessToken != "stored-access" || tr.Calls() != 0 {
			t.Errorf("got %+v, %v after %d calls", got, err, tr.Calls())
		}
	})
}

func TestTokenRefreshesATokenAboutToExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := gogtest.Answer(200, tokenJSON)
		s, store := newService(tr, stored(30*time.Second))

		got, err := s.Token(t.Context())
		if err != nil || got.AccessToken != "access-1" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if saved, _ := store.Load(); saved != got {
			t.Errorf("stored %+v", saved)
		}
		q := tr.Requests()[0].URL.Query()
		if q.Get("grant_type") != "refresh_token" || q.Get("refresh_token") != "stored-refresh" {
			t.Errorf("query %v", q)
		}
	})
}

func TestConcurrentCallersMakeOneRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		tr := &gogtest.Transport{Respond: func(*http.Request, int) *http.Response {
			<-release
			return gogtest.JSON(200, tokenJSON)
		}}
		s, _ := newService(tr, stored(-5*time.Minute))

		results := make(chan string, 8)
		for range 8 {
			go func() {
				got, err := s.Token(t.Context())
				if err != nil {
					t.Error(err)
				}
				results <- got.AccessToken
			}()
		}
		synctest.Wait()
		close(release)
		for range 8 {
			if got := <-results; got != "access-1" {
				t.Errorf("token %q", got)
			}
		}
		if tr.Calls() != 1 {
			t.Errorf("%d refreshes", tr.Calls())
		}
	})
}

func TestRefreshKeepsATokenAnotherCallerFetched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := gogtest.Answer(200, tokenJSON)
		s, _ := newService(tr, stored(30*time.Minute))

		got, err := s.Refresh(t.Context(), "a-token-from-an-earlier-request")
		if err != nil || got.AccessToken != "stored-access" || tr.Calls() != 0 {
			t.Errorf("got %+v, %v after %d calls", got, err, tr.Calls())
		}
	})
}

func TestTokenForClientNeverRequiresSigningIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := gogtest.Answer(http.StatusForbidden, `{"error":"not owned"}`)
		s, _ := newService(tr, stored(30*time.Minute))
		signals := countSignals(s)

		_, err := s.TokenForClient(
			t.Context(),
			Client{ID: "52472569771423029", Secret: "game-secret"},
			false,
		)
		if err == nil || SignInRequired(err) || *signals != 0 {
			t.Errorf("err %v, %d signals", err, *signals)
		}
		q := tr.Requests()[0].URL.Query()
		if q.Get("client_id") != "52472569771423029" || q.Get("without_new_session") != "1" ||
			q.Has("scope") {
			t.Errorf("query %v", q)
		}
	})
}

func TestSignOutClearsTheStore(t *testing.T) {
	s, store := newService(gogtest.Answer(200, tokenJSON), stored(30*time.Minute))
	if err := s.SignOut(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("err %v", err)
	}
}
