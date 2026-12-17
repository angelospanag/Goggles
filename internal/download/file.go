package download

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/manifest"
	"golang.org/x/sync/errgroup"
)

// DownloadFile fetches f to path from one plain address, f's chunks being ranges of it as it is
// served. It checks, retries and resumes as Download does. address gives the signed address, and is
// asked again when GOG refuses one that has expired.
func (e *Engine) DownloadFile(
	ctx context.Context,
	f manifest.File,
	path string,
	address func(context.Context) (string, error),
	progress func(Progress),
) (Report, error) {
	started := time.Now()
	if err := prepare(path, f.Size()); err != nil {
		return Report{}, err
	}
	t := tally{
		progress: progress,
		total:    Progress{TotalBytes: f.Size(), TotalChunks: len(f.Chunks)},
	}
	signed := &signedAddress{ask: address}
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(cmp.Or(e.Parallel, 4))
	for _, c := range f.Chunks {
		g.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			skipped := intact(path, c)
			if !skipped {
				data, err := e.fetchRange(ctx, signed, c)
				if err != nil {
					return fmt.Errorf("download: %q: %w", f.Path, err)
				}
				if err := write(path, data, c.Offset); err != nil {
					return err
				}
			}
			t.settle(c.Size, skipped, f.Path)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return Report{}, err
	}
	return Report{
		Files:        1,
		Downloaded:   t.downloaded,
		Skipped:      t.skipped,
		BytesWritten: t.total.Bytes - t.total.SkippedBytes,
		Duration:     time.Since(started),
	}, nil
}

// fetchRange fetches and checks one range, retrying.
func (e *Engine) fetchRange(
	ctx context.Context,
	signed *signedAddress,
	c manifest.Chunk,
) ([]byte, error) {
	attempts := cmp.Or(e.Attempts, 3)
	var last error
	for attempt := range attempts {
		if attempt > 0 {
			select {
			case <-time.After(cmp.Or(e.RetryDelay, 2*time.Second)):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		u, err := signed.get(ctx)
		if err != nil {
			return nil, err
		}
		data, err := e.getRange(ctx, u, c)
		if err == nil {
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		last = err
		if gog.IsStatus(err, http.StatusForbidden) {
			signed.drop(u)
		}
	}
	return nil, fmt.Errorf("gave up at byte %d after %d attempts: %w", c.Offset, attempts, last)
}

func (e *Engine) getRange(ctx context.Context, u string, c manifest.Chunk) ([]byte, error) {
	resp, err := gog.Get(ctx, e.HTTP, u, http.Header{
		"Range": {fmt.Sprintf("bytes=%d-%d", c.Offset, c.Offset+c.Size-1)},
	})
	if err != nil {
		return nil, err // a gog.StatusError, kept whole for IsStatus
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("asked for part of the file and got status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.Size+1))
	if err != nil {
		return nil, err
	}
	if got := md5hex(data); !strings.EqualFold(got, c.MD5) {
		return nil, fmt.Errorf("%w: the part at byte %d arrived as %s", ErrCorrupt, c.Offset, got)
	}
	return data, nil
}

// signedAddress keeps an address for the workers to share until one finds it expired.
type signedAddress struct {
	ask func(context.Context) (string, error)

	mu  sync.Mutex
	url string
}

func (s *signedAddress) get(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.url == "" {
		u, err := s.ask(ctx)
		if err != nil {
			return "", err
		}
		s.url = u
	}
	return s.url, nil
}

// drop forgets u, unless another worker has replaced it already.
func (s *signedAddress) drop(u string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.url == u {
		s.url = ""
	}
}
