package auth

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// Transport signs requests with the user's bearer token, refreshing it and retrying once when GOG
// refuses: with a 401, or embed.gog.com's HTML login page and a 200.
//
// A login page after a refresh means the session is dead, and runs the sign-in listeners. A 401
// does not: endpoints refuse single products.
type Transport struct {
	Auth *Service
	// Host is the one host whose requests are signed. Redirects pass through here too, and the
	// token must not follow one to the CDN.
	Host string
	// Base sends the requests; nil means http.DefaultTransport.
	Base http.RoundTripper
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.EqualFold(req.URL.Hostname(), t.Host) {
		return t.base().RoundTrip(req)
	}

	// A retry needs the body again.
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}

	tokens, err := t.Auth.Token(req.Context())
	if err != nil {
		return nil, err
	}
	resp, err := t.base().RoundTrip(sign(req, tokens.AccessToken, body))
	if err != nil || !refused(req, resp) {
		return resp, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	refreshed, err := t.Auth.Refresh(req.Context(), tokens.AccessToken)
	if err != nil {
		return nil, err
	}
	retried, err := t.base().RoundTrip(sign(req, refreshed.AccessToken, body))
	if err == nil && loginPage(req, retried) {
		t.Auth.ReportSignInRequired()
	}
	return retried, err
}

func (t *Transport) base() http.RoundTripper {
	if t.Base == nil {
		return http.DefaultTransport
	}
	return t.Base
}

func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	body, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("auth: reading the request body: %w", err)
	}
	return body, nil
}

// sign returns a copy of req with the token, as a RoundTripper must not change its request.
func sign(req *http.Request, token string, body []byte) *http.Request {
	signed := req.Clone(req.Context())
	signed.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		signed.Body = io.NopCloser(bytes.NewReader(body))
		signed.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	}
	return signed
}

func refused(req *http.Request, resp *http.Response) bool {
	return resp.StatusCode == http.StatusUnauthorized || loginPage(req, resp)
}

// loginPage reports whether resp is embed.gog.com's answer to a signed-out session: HTML and a 200.
func loginPage(req *http.Request, resp *http.Response) bool {
	if resp.StatusCode < 200 || resp.StatusCode > 299 ||
		!strings.EqualFold(req.URL.Host, "embed.gog.com") {
		return false
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return mediaType == "text/html"
}
