package auth

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

const freshTokenJSON = `{"access_token": "fresh-access", "refresh_token": "fresh-refresh", "expires_in": 3600}`

func signedClient(inner *gogtest.Transport, expiresIn time.Duration) (*http.Client, *Service) {
	s := NewService(gogtest.Answer(200, freshTokenJSON).Client(), NewMemoryStore(stored(expiresIn)))
	return &http.Client{Transport: &signingByHost{s: s, inner: inner}}, s
}

func get(t *testing.T, c *http.Client, url string) *http.Response {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp
}

func TestTransportAttachesTheStoredToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := gogtest.Answer(200, `{"ok":true}`)
		c, _ := signedClient(inner, 30*time.Minute)
		get(t, c, "https://api.gog.com/products/1207658930")
		if got := inner.Authorizations(); !slices.Equal(got, []string{"Bearer stored-access"}) {
			t.Errorf("authorizations %q", got)
		}
	})
}

func TestTransportRefreshesAndRetriesOnceOn401(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := &gogtest.Transport{Respond: func(_ *http.Request, call int) *http.Response {
			if call == 1 {
				return gogtest.JSON(http.StatusUnauthorized, `{"error":"unauthorized"}`)
			}
			return gogtest.JSON(200, `{"ok":true}`)
		}}
		c, _ := signedClient(inner, 30*time.Minute)
		if resp := get(
			t,
			c,
			"https://api.gog.com/products/1207658930",
		); resp.StatusCode != http.StatusOK {
			t.Errorf("status %d", resp.StatusCode)
		}
		want := []string{"Bearer stored-access", "Bearer fresh-access"}
		if got := inner.Authorizations(); !slices.Equal(got, want) {
			t.Errorf("authorizations %q", got)
		}
	})
}

func TestTransportReplaysTheBodyOnRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := &gogtest.Transport{Respond: func(_ *http.Request, call int) *http.Response {
			if call == 1 {
				return gogtest.JSON(http.StatusUnauthorized, "{}")
			}
			return gogtest.JSON(200, `{"ok":true}`)
		}}
		c, _ := signedClient(inner, 30*time.Minute)
		req, _ := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"https://embed.gog.com/friends/search",
			strings.NewReader(`{"query":"someone"}`),
		)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		bodies := inner.Bodies()
		if len(bodies) != 2 || string(bodies[0]) != `{"query":"someone"}` ||
			string(bodies[1]) != `{"query":"someone"}` {
			t.Errorf("bodies %q", bodies)
		}
	})
}

func TestTransportDoesNotRetryTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := gogtest.Answer(http.StatusUnauthorized, "{}")
		c, _ := signedClient(inner, 30*time.Minute)
		if resp := get(
			t,
			c,
			"https://api.gog.com/products/1207658930",
		); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("status %d", resp.StatusCode)
		}
		if inner.Calls() != 2 {
			t.Errorf("%d calls", inner.Calls())
		}
	})
}

func TestTransportRefreshesAnExpiredTokenFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := gogtest.Answer(200, `{"ok":true}`)
		c, _ := signedClient(inner, -time.Minute)
		get(t, c, "https://api.gog.com/products/1207658930")
		if got := inner.Authorizations(); !slices.Equal(got, []string{"Bearer fresh-access"}) {
			t.Errorf("authorizations %q", got)
		}
	})
}

func TestTransportRetriesTheEmbedLoginPageWithAFreshToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := &gogtest.Transport{Respond: func(_ *http.Request, call int) *http.Response {
			if call == 1 {
				return gogtest.HTML(200, "<html><body>Log in</body></html>")
			}
			return gogtest.JSON(200, "{}")
		}}
		c, s := signedClient(inner, 30*time.Minute)
		signals := countSignals(s)
		get(t, c, "https://embed.gog.com/userData.json")
		if inner.Calls() != 2 || inner.Authorizations()[1] != "Bearer fresh-access" ||
			*signals != 0 {
			t.Errorf("%d calls, %q, %d signals", inner.Calls(), inner.Authorizations(), *signals)
		}
	})
}

func TestTransportReportsALoginPageThatSurvivesARefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := &gogtest.Transport{Respond: func(*http.Request, int) *http.Response {
			return gogtest.HTML(200, "<html><body>Log in</body></html>")
		}}
		c, s := signedClient(inner, 30*time.Minute)
		signals := countSignals(s)
		get(t, c, "https://embed.gog.com/userData.json")
		if *signals != 1 {
			t.Errorf("%d signals", *signals)
		}
	})
}

func TestTransportSignsNobodyOutOverA401ThatSurvivesARefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := gogtest.Answer(http.StatusUnauthorized, "{}")
		c, s := signedClient(inner, 30*time.Minute)
		signals := countSignals(s)
		get(t, c, "https://gameplay.gog.com/clients/1/users/2/achievements")
		if *signals != 0 {
			t.Errorf("%d signals", *signals)
		}
	})
}

func TestTransportLeavesHTMLFromOtherHostsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := &gogtest.Transport{Respond: func(*http.Request, int) *http.Response {
			return gogtest.HTML(200, "<html></html>")
		}}
		c, _ := signedClient(inner, 30*time.Minute)
		get(t, c, "https://www.gog.com/en/game/witcher_3")
		if inner.Calls() != 1 {
			t.Errorf("%d calls", inner.Calls())
		}
	})
}

// signingByHost signs whichever host a test asks.
type signingByHost struct {
	s     *Service
	inner http.RoundTripper
}

func (h *signingByHost) RoundTrip(req *http.Request) (*http.Response, error) {
	return (&Transport{Auth: h.s, Base: h.inner, Host: req.URL.Hostname()}).RoundTrip(req)
}

func TestTransportLeavesOtherHostsUnsigned(t *testing.T) {
	inner := gogtest.Answer(200, "{}")
	s := NewService(gogtest.Answer(200, freshTokenJSON).Client(), NewMemoryStore(nil))
	c := &http.Client{Transport: &Transport{Auth: s, Base: inner, Host: "embed.gog.com"}}
	get(t, c, "https://gog-cdn-fastly.gog.com/secure/extras/manual.pdf")
	if got := inner.Authorizations(); !slices.Equal(got, []string{""}) {
		t.Errorf("authorizations %q", got)
	}
}
