package library

import (
	"context"
	"errors"
	"sync"

	"github.com/angelospanag/goggles/internal/gog/catalog"
	"github.com/angelospanag/goggles/internal/jsonfile"
)

const maxBoxArtLookups = 6

// BoxArt finds games' portrait covers. GOG lists them only in the store catalogue, one game at a
// time, so each answer is kept in a file, "no cover" included.
//
// The data is public, so the file survives signing out.
type BoxArt struct {
	catalog *catalog.Client
	path    string
	lookups chan struct{}

	mu      sync.Mutex
	entries map[int64]string
}

// NewBoxArt returns an index kept at path that looks covers up in c.
func NewBoxArt(c *catalog.Client, path string) *BoxArt {
	return &BoxArt{catalog: c, path: path, lookups: make(chan struct{}, maxBoxArtLookups)}
}

// Known returns the cover on file, "" for none, and whether the game has been looked up.
func (b *BoxArt) Known(id int64) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	u, ok := b.load()[id]
	return u, ok
}

// Get returns the game's cover, or "". A failed lookup is not remembered.
func (b *BoxArt) Get(ctx context.Context, id int64) string {
	if u, ok := b.Known(id); ok {
		return u
	}
	select {
	case b.lookups <- struct{}{}:
	case <-ctx.Done():
		return ""
	}
	defer func() { <-b.lookups }()
	// Another lookup of the same game may have finished while this one waited.
	if u, ok := b.Known(id); ok {
		return u
	}

	product, err := b.catalog.Product(ctx, id, "en-US")
	if err != nil && !errors.Is(err, catalog.ErrNotListed) {
		return ""
	}
	b.remember(id, product.BoxArtImage)
	return product.BoxArtImage
}

func (b *BoxArt) remember(id int64, u string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()[id] = u
	// Kept in memory if the write fails; the next launch looks it up again.
	_ = jsonfile.Write(b.path, b.entries)
}

func (b *BoxArt) load() map[int64]string {
	if b.entries == nil {
		if err := jsonfile.Read(b.path, &b.entries); err != nil || b.entries == nil {
			b.entries = map[int64]string{}
		}
	}
	return b.entries
}
