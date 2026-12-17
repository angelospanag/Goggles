// Package products is a client of api.gog.com/products/{id}, which lists a product's offline
// installers: the files GOG's website offers, and the only form its Linux versions come in.
//
// Listing is public; Link needs a signed-in user who owns the product, and gives addresses on GOG's
// CDN that carry their own signature. The shapes were captured from live answers (2026-12-17).
package products

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/angelospanag/goggles/internal/gog"
)

// Client is a client of api.gog.com/products.
type Client struct {
	http *http.Client
}

// New returns a client that sends its requests through c, which signs those to api.gog.com.
func New(c *http.Client) *Client { return &Client{http: c} }

// Product is a product and its offline installers.
type Product struct {
	Title      string
	Installers []Installer
}

// Installer is one offline installer, for one platform and language.
type Installer struct {
	// OS is "windows", "mac" or "linux": not the content system's "osx".
	OS string `json:"os"`
	// Language is a short code, as "en".
	Language string `json:"language"`
	Version  string `json:"version"`
	// Files are its parts. Windows installers often have several; Linux ones have had one.
	Files []File `json:"files"`
}

// File is one file of an installer.
type File struct {
	ID string `json:"id"`
	// Size is rounded to a whole MiB; Checksum has the exact one.
	Size int64 `json:"size"`
	// Downlink is the address that answers with a Link.
	Downlink string `json:"downlink"`
}

// Link is where a file can be fetched from for now: both addresses expire.
type Link struct {
	URL         string `json:"downlink"`
	ChecksumURL string `json:"checksum"`
}

// Checksum describes a file exactly, for checking it piece by piece.
type Checksum struct {
	Name   string  `xml:"name,attr"`
	MD5    string  `xml:"md5,attr"`
	Size   int64   `xml:"total_size,attr"`
	Chunks []Chunk `xml:"chunk"`
}

// Chunk is a range of a file, To included, and its hash.
type Chunk struct {
	From   int64  `xml:"from,attr"`
	To     int64  `xml:"to,attr"`
	Method string `xml:"method,attr"`
	Hash   string `xml:",chardata"`
}

// Product returns a product with its installers for every platform and language.
func (c *Client) Product(ctx context.Context, productID int64) (Product, error) {
	data, err := gog.GetJSON(
		ctx,
		c.http,
		fmt.Sprintf("%s/products/%d?expand=downloads", gog.APIHost, productID),
	)
	if err != nil {
		return Product{}, err
	}
	var raw struct {
		Title     string `json:"title"`
		Downloads struct {
			Installers []Installer `json:"installers"`
		} `json:"downloads"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return Product{}, fmt.Errorf("products: reading product %d: %w", productID, err)
	}
	return Product{Title: raw.Title, Installers: raw.Downloads.Installers}, nil
}

// Link asks where f can be fetched from.
func (c *Client) Link(ctx context.Context, f File) (Link, error) {
	// GOG's input, requested with the bearer token.
	if !strings.HasPrefix(f.Downlink, gog.APIHost+"/") {
		return Link{}, fmt.Errorf("products: refusing to ask %q for a download", f.Downlink)
	}
	data, err := gog.GetJSON(ctx, c.http, f.Downlink)
	if err != nil {
		return Link{}, err
	}
	var l Link
	if err := json.Unmarshal(data, &l); err != nil {
		return Link{}, fmt.Errorf("products: reading the link of %s: %w", f.ID, err)
	}
	for _, address := range []string{l.URL, l.ChecksumURL} {
		if u, err := url.Parse(address); err != nil || u.Scheme != "https" {
			return Link{}, fmt.Errorf("products: GOG gave no usable address for %s", f.ID)
		}
	}
	return l, nil
}

// maxChecksum bounds a checksum file: one for 100 GB is about 1 MB.
const maxChecksum = 16 << 20

// Checksum fetches the checksum l names, and refuses one that does not cover the whole file.
func (c *Client) Checksum(ctx context.Context, l Link) (Checksum, error) {
	resp, err := gog.Get(ctx, c.http, l.ChecksumURL, nil)
	if err != nil {
		return Checksum{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var sum Checksum
	if err := xml.NewDecoder(io.LimitReader(resp.Body, maxChecksum)).Decode(&sum); err != nil {
		return Checksum{}, fmt.Errorf("products: reading a checksum: %w", err)
	}
	var at int64
	for i := range sum.Chunks {
		ch := &sum.Chunks[i]
		ch.Hash = strings.TrimSpace(ch.Hash)
		if ch.From != at || ch.To < ch.From || ch.Method != "md5" || ch.Hash == "" {
			return Checksum{}, fmt.Errorf("products: the checksum of %q makes no sense", sum.Name)
		}
		at = ch.To + 1
	}
	if at != sum.Size || at == 0 {
		return Checksum{}, fmt.Errorf(
			"products: the checksum of %q covers %d bytes of %d",
			sum.Name,
			at,
			sum.Size,
		)
	}
	return sum, nil
}
