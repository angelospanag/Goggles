// Package contentsystem is a client of the two hosts builds come from.
//
// Client talks to content-system.gog.com: it lists a product's builds and signs download addresses
// (SecureLink, whose Endpoints address chunks), and needs a signed-in user. CDN fetches the builds'
// metadata; its addresses are public, and it must never be sent a bearer token.
package contentsystem

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
)

// generation is the only manifest format Goggles reads; older titles may have just generation 1.
const generation = 2

// Client is a client of content-system.gog.com.
type Client struct {
	http *http.Client
}

// New returns a client that sends its requests through c, which signs them.
func New(c *http.Client) *Client { return &Client{http: c} }

// Builds lists a product's builds for os ("windows" or "osx"), all branches, newest first. GOG
// answers 404 for "linux", whatever the product.
func (c *Client) Builds(ctx context.Context, productID int64, os string) (BuildList, error) {
	u := fmt.Sprintf(
		"%s/products/%d/os/%s/builds?generation=%d",
		gog.ContentSystemHost,
		productID,
		url.PathEscape(os),
		generation,
	)
	data, err := gog.GetJSON(ctx, c.http, u)
	if err != nil {
		return BuildList{}, err
	}
	var list BuildList
	if err := json.Unmarshal(data, &list); err != nil {
		return BuildList{}, fmt.Errorf(
			"contentsystem: reading the builds of %d: %w",
			productID,
			err,
		)
	}
	return list, nil
}

// SecureLink returns a product's signed CDN endpoints. They are short-lived: ask per download.
func (c *Client) SecureLink(ctx context.Context, productID int64) (SecureLink, error) {
	data, err := c.SecureLinkJSON(ctx, productID, "/")
	if err != nil {
		return SecureLink{}, err
	}
	var link SecureLink
	if err := json.Unmarshal(data, &link); err != nil {
		return SecureLink{}, fmt.Errorf(
			"contentsystem: reading the secure link of %d: %w",
			productID,
			err,
		)
	}
	return link, nil
}

// SecureLinkJSON returns the secure link of path, "/" for the root, as GOG sends it.
func (c *Client) SecureLinkJSON(ctx context.Context, productID int64, path string) ([]byte, error) {
	query := url.Values{"generation": {strconv.Itoa(generation)}, "path": {path}, "_version": {"2"}}
	resp, err := gog.Get(
		ctx,
		c.http,
		fmt.Sprintf(
			"%s/products/%d/secure_link?%s",
			gog.ContentSystemHost,
			productID,
			query.Encode(),
		),
		nil,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("contentsystem: %w", err)
	}
	return data, nil
}

// BuildList is the body of products/{id}/os/{os}/builds.
type BuildList struct {
	TotalCount         int     `json:"total_count"`
	Count              int     `json:"count"`
	HasPrivateBranches bool    `json:"has_private_branches"`
	Items              []Build `json:"items"`
}

// Build is one build of a BuildList.
type Build struct {
	BuildID   string `json:"build_id"`
	ProductID string `json:"product_id"`
	OS        string `json:"os"`
	// Branch is nil for the default, public branch.
	Branch        *string   `json:"branch"`
	VersionName   string    `json:"version_name"`
	Public        bool      `json:"public"`
	Generation    int       `json:"generation"`
	DatePublished Timestamp `json:"date_published"`
	// Link is where the build's metadata is; follow it rather than derive the address.
	Link string   `json:"link"`
	Tags []string `json:"tags"`
	// LegacyBuildID is the generation 1 build id: a string in the docs, a number in practice.
	LegacyBuildID json.Number `json:"legacy_build_id"`
}

// BranchName returns the build's branch, "" for the default one.
func (b Build) BranchName() string {
	if b.Branch == nil {
		return ""
	}
	return *b.Branch
}

// Timestamp is a time as 2023-09-19T18:36:09+0000, whose offset RFC 3339 refuses. One that cannot
// be read is zero, rather than failing the list.
type Timestamp struct {
	time.Time
}

// UnmarshalJSON implements json.Unmarshaler.
func (t *Timestamp) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*t = Timestamp{}
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("contentsystem: a timestamp must be a string: %w", err)
	}
	parsed, _ := gog.ParseTime(s)
	*t = Timestamp{parsed}
	return nil
}

// SecureLink is the body of products/{id}/secure_link: CDN endpoints with short-lived tokens.
type SecureLink struct {
	ProductID int64 `json:"product_id"`
	// Type has been seen as "depot".
	Type string     `json:"type"`
	URLs []Endpoint `json:"urls"`
}

// Endpoints returns the generation 2 endpoints in the order to try: by priority, then the
// fallbacks. That the highest priority goes first is assumed, not documented.
func (l SecureLink) Endpoints() []Endpoint {
	var out []Endpoint
	for _, e := range l.URLs {
		if slices.Contains(e.SupportsGeneration, generation) {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b Endpoint) int {
		if a.FallbackOnly != b.FallbackOnly {
			if a.FallbackOnly {
				return 1
			}
			return -1
		}
		return cmp.Compare(b.Priority, a.Priority)
	})
	return out
}

// Endpoint is one CDN endpoint of a SecureLink.
type Endpoint struct {
	Name string `json:"endpoint_name"`
	// URLFormat is a template, as
	// {base_url}/token=nva={expires_at}~dirs={dirs}~token={token}{path}.
	URLFormat string `json:"url_format"`
	// Parameters mixes strings and numbers, so they stay as raw JSON.
	Parameters         map[string]json.RawMessage `json:"parameters"`
	Priority           int                        `json:"priority"`
	MaxFails           int                        `json:"max_fails"`
	FallbackOnly       bool                       `json:"fallback_only"`
	SupportsGeneration []int                      `json:"supports_generation"`
}

// ChunkURL returns the signed address of a chunk, by its compressed MD5.
//
// The chunk extends the path parameter, not the address: gcore's template puts a query after it.
func (e Endpoint) ChunkURL(compressedMD5 string) (string, error) {
	if e.URLFormat == "" {
		return "", fmt.Errorf("contentsystem: endpoint %q has no address template", e.Name)
	}
	shard, err := Shard(compressedMD5)
	if err != nil {
		return "", err
	}
	u := e.URLFormat
	for key, raw := range e.Parameters {
		value := parameter(raw)
		if key == "path" {
			value += "/" + shard
		}
		u = strings.ReplaceAll(u, "{"+key+"}", value)
	}
	return u, nil
}

func parameter(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// Shard returns where content with hash lives below a store: ab/cd/abcd….
func Shard(hash string) (string, error) {
	hash = strings.TrimSpace(hash)
	if len(hash) < 4 {
		return "", fmt.Errorf("contentsystem: %q is too short to be a content hash", hash)
	}
	return hash[:2] + "/" + hash[2:4] + "/" + hash, nil
}

// CDN is a client of the CDN's metadata. Its http.Client must not add a token.
type CDN struct {
	http *http.Client
}

// NewCDN returns a CDN client that sends its requests through c.
func NewCDN(c *http.Client) *CDN { return &CDN{http: c} }

// MetaURL returns where a metadata blob lives, by its hash.
func MetaURL(hash string) (string, error) {
	shard, err := Shard(hash)
	if err != nil {
		return "", err
	}
	return gog.CDNHost + "/content-system/v2/meta/" + shard, nil
}

// Meta fetches the metadata blob with hash and inflates it.
func (c *CDN) Meta(ctx context.Context, hash string) ([]byte, error) {
	u, err := MetaURL(hash)
	if err != nil {
		return nil, err
	}
	return c.MetaAt(ctx, u)
}

// MetaAt fetches the metadata blob at u, typically a Build's Link, and inflates it.
func (c *CDN) MetaAt(ctx context.Context, u string) ([]byte, error) {
	resp, err := gog.Get(ctx, c.http, u, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("contentsystem: %w", err)
	}
	return Inflate(payload)
}

// Inflate unwraps a payload: zlib, gzip or nothing, told from its bytes, as GOG sends all three.
func Inflate(payload []byte) ([]byte, error) {
	var r io.ReadCloser
	var err error
	switch {
	case len(payload) == 0:
		return []byte{}, nil
	case payload[0] == 0x78:
		r, err = zlib.NewReader(bytes.NewReader(payload))
	case len(payload) > 1 && payload[0] == 0x1f && payload[1] == 0x8b:
		r, err = gzip.NewReader(bytes.NewReader(payload))
	default:
		return payload, nil
	}
	if err != nil {
		return nil, fmt.Errorf("contentsystem: inflating: %w", err)
	}
	defer func() { _ = r.Close() }()
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("contentsystem: inflating: %w", err)
	}
	return out, nil
}
