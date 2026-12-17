// Package dump records HTTP responses to disk, to turn real GOG payloads into test fixtures.
//
// Transport wraps another transport, and redacts credentials from bodies and addresses before
// writing. Dumps still hold the user's email, account id and library: never commit them.
//
// Bodies are buffered whole, so never put it in front of chunk downloads.
package dump

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const redacted = "<redacted>"

// sensitiveFields are JSON properties that hold credentials, in lower case.
var sensitiveFields = map[string]bool{
	"access_token":  true,
	"refresh_token": true,
	"session_id":    true,
	"user_id":       true,
	"client_secret": true,
}

// sensitiveParams are query parameters to hide, in lower case. code is not among the fields above:
// harmless payloads have a property of that name.
var sensitiveParams = map[string]bool{
	"code":          true,
	"client_secret": true,
	"access_token":  true,
	"refresh_token": true,
	"token":         true,
	"wssecret":      true,
}

// Transport writes each response it passes on to a file in Dir.
type Transport struct {
	// Dir receives one file per response; it must exist.
	Dir string
	// Log, if set, gets a line per dump.
	Log io.Writer
	// Base sends the requests; nil means http.DefaultTransport.
	Base http.RoundTripper

	sequence atomic.Int64
}

// RoundTrip sends req and dumps the redacted body, leaving the response's own intact.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("dump: reading %s: %w", DescribeURL(req.URL), err)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))

	described := DescribeURL(req.URL)
	path := filepath.Join(t.Dir, t.fileName(described))
	if err := os.WriteFile(path, RedactBody(body), 0o600); err != nil {
		return nil, fmt.Errorf("dump: %w", err)
	}
	if t.Log != nil {
		_, _ = fmt.Fprintf(t.Log, "  dumped %d %s -> %s\n", resp.StatusCode, described, path)
	}
	return resp, nil
}

// DescribeURL hides credential values in a URL, for logging and for naming files.
func DescribeURL(u *url.URL) string {
	if u == nil {
		return "unknown"
	}
	if u.RawQuery == "" {
		return u.String()
	}
	pairs := strings.Split(u.RawQuery, "&")
	for i, pair := range pairs {
		rawKey, _, found := strings.Cut(pair, "=")
		if !found {
			continue
		}
		if key, err := url.QueryUnescape(
			rawKey,
		); err == nil &&
			sensitiveParams[strings.ToLower(key)] {
			pairs[i] = rawKey + "=" + redacted
		}
	}
	plain := *u
	plain.RawQuery = ""
	plain.Fragment = ""
	return plain.String() + "?" + strings.Join(pairs, "&")
}

// RedactBody replaces credentials in a JSON body and indents it. Anything else is returned as it
// is.
func RedactBody(body []byte) []byte {
	if len(bytes.TrimSpace(body)) == 0 {
		return body
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		// HTML error pages and the like: nothing to walk, and nothing token-shaped in them.
		return body
	}
	out, err := json.MarshalIndent(redact(v), "", "  ")
	if err != nil {
		return body
	}
	return out
}

func redact(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			if sensitiveFields[strings.ToLower(key)] {
				v[key] = redacted
			} else {
				v[key] = redact(value)
			}
		}
	case []any:
		for i, item := range v {
			v[i] = redact(item)
		}
	}
	return v
}

func (t *Transport) fileName(described string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%02d-", t.sequence.Add(1))
	for _, r := range strings.TrimPrefix(described, "https://") {
		if r < 128 &&
			(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	name := b.String()
	return name[:min(len(name), 120)] + ".json"
}
