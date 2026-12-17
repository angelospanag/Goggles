// Package download fetches a build to disk.
//
// Engine downloads chunks in parallel, checks each before and after decompressing it, and writes it
// at its offset in a file sized up front. It resumes by re-hashing what is on disk, so there is no
// state file to go wrong. Links caches the signed CDN addresses it downloads from. DownloadFile does
// the same for a single file at one address, such as an offline installer.
package download

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"context"
	"crypto/md5" // GOG's manifests name chunks by MD5
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/contentsystem"
	"github.com/angelospanag/goggles/internal/manifest"
	"golang.org/x/sync/errgroup"
)

// ErrCorrupt is returned, wrapped, for data that does not match its manifest.
var ErrCorrupt = errors.New("download: data does not match the manifest")

// Engine downloads builds. Its zero Options are the defaults.
type Engine struct {
	// HTTP fetches chunks. It must not sign requests: chunk addresses carry their own signature.
	HTTP  *http.Client
	Links *Links
	Options
}

// Options tune an Engine.
type Options struct {
	// Parallel is how many chunks are fetched at once; 0 means 4. GOG tolerates only a handful.
	Parallel int
	// Attempts is how many times a chunk is tried, rotating CDN endpoints; 0 means 3.
	Attempts int
	// RetryDelay is the wait between attempts; 0 means 2 seconds.
	RetryDelay time.Duration
	// VerifyFiles re-reads every file to check its SHA-256 at the end, though chunks are verified
	// already.
	VerifyFiles bool
}

// Progress is reported as each chunk settles.
type Progress struct {
	Bytes       int64
	TotalBytes  int64
	Chunks      int
	TotalChunks int
	// SkippedBytes did not need fetching because they were on disk already.
	SkippedBytes int64
	// Path is the file the chunk belongs to.
	Path string
	// Unpacking says the download is done and an offline installer is being unpacked: the counts
	// are then of what comes out of it, and its files.
	Unpacking bool
}

// Fraction returns how much is done, from 0 to 1.
func (p Progress) Fraction() float64 {
	if p.TotalBytes == 0 {
		return 1
	}
	return float64(p.Bytes) / float64(p.TotalBytes)
}

// Report is what a finished download did.
type Report struct {
	Files      int
	Downloaded int
	Skipped    int
	// BytesWritten counts what was fetched, not what was found intact.
	BytesWritten int64
	Duration     time.Duration
}

// Download fetches b into dir, and its support files into supportDir, creating both. progress, if
// not nil, is called after each chunk, one call at a time. Cancelled, it leaves partial files to
// resume.
func (e *Engine) Download(
	ctx context.Context, b manifest.Build, dir, supportDir string, progress func(Progress),
) (Report, error) {
	started := time.Now()
	target := func(f manifest.File) string {
		if f.Support() {
			return filepath.Join(supportDir, f.Path)
		}
		return filepath.Join(dir, f.Path)
	}
	for _, f := range b.Files {
		if f.Support() && supportDir == "" {
			return Report{}, errors.New(
				"download: the build has support files, so it needs a support directory",
			)
		}
	}

	// A file created here is all zeroes, so only those already on disk are worth hashing.
	existing := map[string]bool{}
	for _, f := range b.Files {
		if _, err := os.Stat(target(f)); err == nil {
			existing[target(f)] = true
		}
	}
	for _, f := range b.Files {
		if err := prepare(target(f), f.Size()); err != nil {
			return Report{}, err
		}
	}

	t := tally{
		progress: progress,
		total:    Progress{TotalBytes: b.Size(), TotalChunks: b.ChunkCount()},
	}
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(cmp.Or(e.Parallel, 4))
	for _, f := range b.Files {
		path := target(f)
		for _, c := range f.Chunks {
			g.Go(func() error {
				// Chunks still queued when the download is cancelled or fails start nothing.
				if err := ctx.Err(); err != nil {
					return err
				}
				skipped := existing[path] && intact(path, c)
				if !skipped {
					if err := e.fetch(ctx, f, c, path); err != nil {
						return err
					}
				}
				t.settle(c.Size, skipped, f.Path)
				return nil
			})
		}
	}
	if err := g.Wait(); err != nil {
		return Report{}, err
	}

	if e.VerifyFiles {
		for _, f := range b.Files {
			if err := verifyFile(target(f), f); err != nil {
				return Report{}, err
			}
		}
	}
	if runtime.GOOS != "windows" {
		for _, f := range b.Files {
			if f.Executable() {
				if err := makeExecutable(target(f)); err != nil {
					return Report{}, err
				}
			}
		}
	}
	return Report{
		Files:        len(b.Files),
		Downloaded:   t.downloaded,
		Skipped:      t.skipped,
		BytesWritten: t.total.Bytes - t.total.SkippedBytes,
		Duration:     time.Since(started),
	}, nil
}

// prepare sizes the file exactly: a longer one, from another build, would keep a garbage tail.
func prepare(path string, size int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o644) // game files are not secret
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil && info.Size() != size {
		err = f.Truncate(size)
	}
	return errors.Join(err, f.Close())
}

// fetch downloads, verifies and writes one chunk, retrying on other endpoints.
func (e *Engine) fetch(ctx context.Context, f manifest.File, c manifest.Chunk, path string) error {
	endpoints, err := e.Links.Endpoints(ctx, f.ProductID)
	if err != nil {
		return err
	}
	attempts := cmp.Or(e.Attempts, 3)
	var last error
	for attempt := range attempts {
		if attempt > 0 {
			select {
			case <-time.After(cmp.Or(e.RetryDelay, 2*time.Second)):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		// Rotating endpoints keeps one sick CDN node from failing the whole download.
		data, err := e.get(ctx, endpoints[attempt%len(endpoints)], c)
		if err == nil {
			return write(path, data, c.Offset)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		last = err
		// A refused signature usually means the token aged out mid-download.
		if gog.IsStatus(err, http.StatusForbidden) {
			e.Links.Invalidate(f.ProductID)
			if endpoints, err = e.Links.Endpoints(ctx, f.ProductID); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf(
		"download: gave up on chunk %s of %q after %d attempts: %w",
		c.CompressedMD5,
		f.Path,
		attempts,
		last,
	)
}

// get fetches a chunk and checks it on both sides of decompression.
func (e *Engine) get(
	ctx context.Context,
	endpoint contentsystem.Endpoint,
	c manifest.Chunk,
) ([]byte, error) {
	u, err := endpoint.ChunkURL(c.CompressedMD5)
	if err != nil {
		return nil, err
	}
	resp, err := gog.Get(ctx, e.HTTP, u, nil)
	if err != nil {
		return nil, err // a gog.StatusError, kept whole for IsStatus
	}
	defer func() { _ = resp.Body.Close() }()
	// Never read more than the manifest promises, from the network or out of zlib.
	compressed, err := io.ReadAll(io.LimitReader(resp.Body, c.CompressedSize+1))
	if err != nil {
		return nil, fmt.Errorf("download: chunk %s: %w", c.CompressedMD5, err)
	}
	if got := md5hex(compressed); !strings.EqualFold(got, c.CompressedMD5) {
		return nil, fmt.Errorf("%w: chunk %s arrived as %s", ErrCorrupt, c.CompressedMD5, got)
	}
	z, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("%w: chunk %s: %w", ErrCorrupt, c.CompressedMD5, err)
	}
	plain, err := io.ReadAll(io.LimitReader(z, c.Size+1))
	if err != nil {
		return nil, fmt.Errorf("%w: chunk %s: %w", ErrCorrupt, c.CompressedMD5, err)
	}
	if int64(len(plain)) != c.Size {
		return nil, fmt.Errorf(
			"%w: chunk %s inflated to %d bytes, not %d",
			ErrCorrupt,
			c.CompressedMD5,
			len(plain),
			c.Size,
		)
	}
	if c.MD5 != "" {
		if got := md5hex(plain); !strings.EqualFold(got, c.MD5) {
			return nil, fmt.Errorf(
				"%w: chunk %s inflated to %s, not %s",
				ErrCorrupt,
				c.CompressedMD5,
				got,
				c.MD5,
			)
		}
	}
	return plain, nil
}

// write puts a chunk at its offset. Workers write different ranges of one file at once.
func write(path string, data []byte, offset int64) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(data, offset)
	return errors.Join(err, f.Close())
}

// intact reports whether a chunk is already on disk; an unreadable one is not.
func intact(path string, c manifest.Chunk) bool {
	if c.MD5 == "" {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, c.Size)
	if _, err := f.ReadAt(buf, c.Offset); err != nil {
		return false
	}
	return strings.EqualFold(md5hex(buf), c.MD5)
}

func verifyFile(path string, f manifest.File) error {
	if f.SHA256 == "" {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, f.SHA256) {
		return fmt.Errorf(
			"%w: %q failed verification: SHA-256 %s, not %s",
			ErrCorrupt,
			f.Path,
			got,
			f.SHA256,
		)
	}
	return nil
}

func makeExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.Chmod(path, info.Mode()|fs.FileMode(0o100))
}

func md5hex(data []byte) string {
	sum := md5.Sum(data) // GOG's manifests name chunks by MD5
	return hex.EncodeToString(sum[:])
}

// tally counts settled chunks across workers and reports progress one call at a time.
type tally struct {
	progress func(Progress)

	mu         sync.Mutex
	total      Progress
	downloaded int
	skipped    int
}

func (t *tally) settle(size int64, skipped bool, path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.total.Bytes += size
	t.total.Chunks++
	t.total.Path = path
	if skipped {
		t.skipped++
		t.total.SkippedBytes += size
	} else {
		t.downloaded++
	}
	if t.progress != nil {
		t.progress(t.total)
	}
}
