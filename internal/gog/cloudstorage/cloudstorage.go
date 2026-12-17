// Package cloudstorage is a client of cloudstorage.gog.com, where cloud saves live: list, upload
// and download the files in a game's container. It is OpenStack Swift, one container per user and
// game.
//
// Files are stored gzipped, with their own modification time as metadata. The listing's hash covers
// the gzipped bytes, so it cannot be compared with a file on disk.
//
// Requests carry a token issued to the game's client, so the http.Client must not sign them
// (auth.Transport), nor decompress: objects are inflated here.
package cloudstorage

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5" // Swift's Etag is an MD5 of the body; it is not used for security
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
)

const localLastModifiedHeader = "X-Object-Meta-LocalLastModified"

// File is one file in a game's cloud storage, as the listing describes it.
type File struct {
	// Name is prefixed with its save location's name: saves/SaveGame.dat.
	Name string
	// Hash is the MD5 of the stored object, which is the gzipped file.
	Hash string
	// Bytes is the size of the stored, gzipped object.
	Bytes int64
	// Uploaded is when it was uploaded, not when the file itself last changed.
	Uploaded time.Time
}

// Content is a file fetched from cloud storage, inflated.
type Content struct {
	Data []byte
	// LocalLastModified is the modification time the uploader recorded, zero if it recorded none.
	LocalLastModified time.Time
	// Hash is the stored object's hash (its ETag), as the listing shows it.
	Hash string
}

// Client is a client of cloudstorage.gog.com.
type Client struct {
	http *http.Client
}

// New returns a client that sends its requests through c, which must not decompress them.
func New(c *http.Client) *Client { return &Client{http: c} }

// List returns the files a game keeps in the user's cloud storage.
func (c *Client) List(ctx context.Context, userID, clientID, token string) ([]File, error) {
	u, err := container(userID, clientID)
	if err != nil {
		return nil, err
	}
	resp, err := c.send(
		ctx,
		http.MethodGet,
		u,
		token,
		nil,
		http.Header{"Accept": {"application/json"}},
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var raw []struct {
		Name         string `json:"name"`
		Hash         string `json:"hash"`
		Bytes        int64  `json:"bytes"`
		LastModified string `json:"last_modified"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("cloudstorage: listing the saves of client %s: %w", clientID, err)
	}
	files := make([]File, 0, len(raw))
	for _, f := range raw {
		if f.Name == "" || f.Hash == "" {
			continue
		}
		files = append(
			files,
			File{Name: f.Name, Hash: f.Hash, Bytes: f.Bytes, Uploaded: parseTime(f.LastModified)},
		)
	}
	return files, nil
}

// Download fetches a file and inflates it.
func (c *Client) Download(
	ctx context.Context,
	userID, clientID, name, token string,
) (Content, error) {
	u, err := object(userID, clientID, name)
	if err != nil {
		return Content{}, err
	}
	resp, err := c.send(ctx, http.MethodGet, u, token, nil, nil)
	if err != nil {
		return Content{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	stored, err := io.ReadAll(resp.Body)
	if err != nil {
		return Content{}, fmt.Errorf("cloudstorage: downloading %s: %w", name, err)
	}
	data := stored
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") ||
		bytes.HasPrefix(stored, []byte{0x1f, 0x8b}) {
		if data, err = gunzip(stored); err != nil {
			return Content{}, fmt.Errorf("cloudstorage: inflating %s: %w", name, err)
		}
	}
	return Content{
		Data:              data,
		LocalLastModified: parseTime(resp.Header.Get(localLastModifiedHeader)),
		Hash:              strings.Trim(resp.Header.Get("ETag"), `"`),
	}, nil
}

// Upload stores data gzipped, with its modification time, and returns the stored object's hash.
func (c *Client) Upload(
	ctx context.Context,
	userID, clientID, name string,
	data []byte,
	modified time.Time,
	token string,
) (string, error) {
	u, err := object(userID, clientID, name)
	if err != nil {
		return "", err
	}
	compressed, err := gzipped(data)
	if err != nil {
		return "", err
	}
	sum := md5.Sum(compressed) // Swift's Etag
	hash := hex.EncodeToString(sum[:])
	header := http.Header{
		"Content-Encoding": {"gzip"},
		// Swift refuses a body that does not match its Etag (422). Unquoted, as gogdl sends it.
		"Etag":                  {hash},
		localLastModifiedHeader: {modified.UTC().Format("2006-01-02T15:04:05.000000+00:00")},
	}
	resp, err := c.send(ctx, http.MethodPut, u, token, compressed, header)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	return hash, nil
}

// Delete removes a file.
func (c *Client) Delete(ctx context.Context, userID, clientID, name, token string) error {
	u, err := object(userID, clientID, name)
	if err != nil {
		return err
	}
	resp, err := c.send(ctx, http.MethodDelete, u, token, nil, nil)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func (c *Client) send(
	ctx context.Context,
	method, u, token string,
	body []byte,
	header http.Header,
) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("cloudstorage: %w", err)
	}
	for k, v := range header {
		// Set, not a map write: lookups expect canonical keys.
		req.Header.Set(k, v[0])
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cloudstorage: %w", err)
	}
	if err := gog.CheckResponse(resp); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// container returns the address of a game's container. The ids become a path: digits only.
func container(userID, clientID string) (string, error) {
	if !digits(userID) || !digits(clientID) {
		return "", fmt.Errorf("cloudstorage: not a GOG id: user %q, client %q", userID, clientID)
	}
	return gog.CloudStorageHost + "/v1/" + userID + "/" + clientID, nil
}

// object returns a file's address, refusing a name that climbs out of the container.
func object(userID, clientID, name string) (string, error) {
	u, err := container(userID, clientID)
	if err != nil {
		return "", err
	}
	segments := strings.Split(name, "/")
	for i, s := range segments {
		if s == "" || s == "." || s == ".." {
			return "", fmt.Errorf("cloudstorage: not a cloud save name: %q", name)
		}
		segments[i] = url.PathEscape(s)
	}
	return u + "/" + strings.Join(segments, "/"), nil
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// parseTime reads Swift's times, which may come without an offset; those are UTC.
func parseTime(s string) time.Time {
	if t, ok := gog.ParseTime(s); ok {
		return t
	}
	if t, err := time.Parse("2006-01-02T15:04:05.999999999", s); err == nil {
		return t
	}
	return time.Time{}
}

func gzipped(data []byte) ([]byte, error) {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		return nil, fmt.Errorf("cloudstorage: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("cloudstorage: %w", err)
	}
	return b.Bytes(), nil
}

func gunzip(data []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(r)
}
