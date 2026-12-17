// Package gog holds what every GOG client shares: the hosts, StatusError for a refused request, and
// reading a JSON answer.
//
// Each host speaks its own JSON dialect, so each has a package of its own (account, auth, catalog,
// …) with its own types. Package library reconciles them.
package gog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// The hosts Goggles talks to.
const (
	// AuthHost serves OAuth2 authorization and tokens.
	AuthHost = "https://auth.gog.com"
	// EmbedHost serves the legacy account endpoints: the owned library, user data.
	EmbedHost = "https://embed.gog.com"
	// APIHost serves product metadata and the store catalogue.
	APIHost = "https://api.gog.com"
	// ContentSystemHost serves build lists and secure links.
	ContentSystemHost = "https://content-system.gog.com"
	// CDNHost serves manifests and depot chunks.
	CDNHost = "https://cdn.gog.com"
	// GameplayHost serves achievements, stats and play sessions. Undocumented.
	GameplayHost = "https://gameplay.gog.com"
	// RemoteConfigHost serves per-client settings, among them where a game keeps its saves.
	RemoteConfigHost = "https://remote-config.gog.com"
	// CloudStorageHost serves cloud saves: OpenStack Swift, by user and game client id.
	CloudStorageHost = "https://cloudstorage.gog.com"
)

// UserAgent identifies Goggles to GOG.
const UserAgent = "Goggles/0.1"

// StatusError is a GOG endpoint answering with something other than success.
type StatusError struct {
	Method     string
	URL        string
	StatusCode int
	Body       string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf(
		"gog: %s %s: %d %s",
		e.Method,
		e.URL,
		e.StatusCode,
		http.StatusText(e.StatusCode),
	)
}

// IsStatus reports whether err is a StatusError with the given code.
func IsStatus(err error, code int) bool {
	var status *StatusError
	return errors.As(err, &status) && status.StatusCode == code
}

// maxErrorBody bounds how much of a refused request's body an error keeps.
const maxErrorBody = 64 << 10

// CheckResponse returns a *StatusError for a response outside 2xx. The caller closes the body.
func CheckResponse(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	return &StatusError{
		Method:     resp.Request.Method,
		URL:        resp.Request.URL.Redacted(),
		StatusCode: resp.StatusCode,
		Body:       string(body),
	}
}

// Get sends a GET with ctx and returns the response once it has checked the status.
func Get(
	ctx context.Context,
	client *http.Client,
	url string,
	header http.Header,
) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("gog: %w", err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gog: %w", err)
	}
	if err := CheckResponse(resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// GetJSON fetches url and decodes its JSON body into v. A body that is not JSON is an error.
func GetJSON(ctx context.Context, client *http.Client, url string, v any) error {
	resp, err := Get(ctx, client, url, http.Header{"Accept": {"application/json"}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return DecodeJSON(resp, v)
}

// DecodeJSON decodes a response's JSON body into v.
func DecodeJSON(resp *http.Response, v any) error {
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf(
			"gog: %s %s: unreadable body: %w",
			resp.Request.Method,
			resp.Request.URL.Redacted(),
			err,
		)
	}
	return nil
}

// ParseTime reads a time as GOG writes it: RFC 3339, or with no colon in the offset.
func ParseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05-0700", "2006-01-02T15:04:05.999999999-0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
