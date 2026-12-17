package download

import (
	"context"
	"fmt"
	"sync"

	"github.com/angelospanag/goggles/internal/gog/contentsystem"
)

// Links hands out CDN endpoints per product, since a build's depots can span several. The
// signatures are short-lived: when the CDN refuses one, Invalidate the product and ask again.
type Links struct {
	client *contentsystem.Client

	mu      sync.Mutex
	entries map[int64]*linkEntry
}

// linkEntry is one product's fetch, shared by every worker that asks while it is under way.
type linkEntry struct {
	done      chan struct{}
	endpoints []contentsystem.Endpoint
	err       error
}

// NewLinks returns a Links that fetches through c, which signs its requests.
func NewLinks(c *contentsystem.Client) *Links {
	return &Links{client: c, entries: map[int64]*linkEntry{}}
}

// Endpoints returns the product's CDN endpoints in the order to try them.
func (l *Links) Endpoints(ctx context.Context, productID int64) ([]contentsystem.Endpoint, error) {
	l.mu.Lock()
	e, ok := l.entries[productID]
	if !ok {
		e = &linkEntry{done: make(chan struct{})}
		l.entries[productID] = e
		go l.fetch(ctx, productID, e)
	}
	l.mu.Unlock()

	select {
	case <-e.done:
		return e.endpoints, e.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Invalidate forgets a product's link, so the next ask fetches a freshly signed one.
func (l *Links) Invalidate(productID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, productID)
}

func (l *Links) fetch(ctx context.Context, productID int64, e *linkEntry) {
	defer close(e.done)
	link, err := l.client.SecureLink(ctx, productID)
	if err == nil {
		if e.endpoints = link.Endpoints(); len(e.endpoints) == 0 {
			err = fmt.Errorf(
				"download: GOG offered no generation 2 CDN endpoint for product %d",
				productID,
			)
		}
	}
	if err != nil {
		e.err = err
		// A failure is not kept: the next ask tries again.
		l.mu.Lock()
		if l.entries[productID] == e {
			delete(l.entries, productID)
		}
		l.mu.Unlock()
	}
}
