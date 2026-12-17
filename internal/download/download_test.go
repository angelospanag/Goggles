package download

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog/contentsystem"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
	"github.com/angelospanag/goggles/internal/manifest"
)

const chunkSize = 64

const secureLinkJSON = `{"product_id": 1, "type": "depot", "urls": [{
  "endpoint_name": "test", "url_format": "{base_url}/{path}",
  "parameters": {"base_url": "https://cdn.test", "path": "store"},
  "priority": 10, "supports_generation": [2], "fallback_only": false}]}`

// cdn is a fake CDN: chunks by compressed MD5, and a hook that can fail a chunk request.
type cdn struct {
	mu     sync.Mutex
	chunks map[string][]byte
	fail   func() int
	calls  atomic.Int32
}

func newCDN() *cdn { return &cdn{chunks: map[string][]byte{}} }

func (c *cdn) engine(opts Options) *Engine {
	tr := &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		if req.URL.Host == "content-system.gog.com" {
			return gogtest.JSON(200, secureLinkJSON)
		}
		c.calls.Add(1)
		if c.fail != nil {
			if status := c.fail(); status != 0 {
				return gogtest.Text(status, "nope")
			}
		}
		c.mu.Lock()
		chunk, ok := c.chunks[path.Base(req.URL.Path)]
		c.mu.Unlock()
		if !ok {
			return gogtest.Text(404, "missing")
		}
		return gogtest.Bytes(200, chunk)
	}}
	if opts.RetryDelay == 0 {
		opts.RetryDelay = time.Millisecond
	}
	return &Engine{
		HTTP:    tr.Client(),
		Links:   NewLinks(contentsystem.New(tr.Client())),
		Options: opts,
	}
}

type fileSpec struct {
	path    string
	content []byte
}

// build splits each file into chunks, puts them on the CDN, and describes them.
func (c *cdn) build(t *testing.T, files ...fileSpec) manifest.Build {
	t.Helper()
	var b manifest.Build
	for _, spec := range files {
		rel, err := manifest.RelativePath(spec.path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(spec.content)
		f := manifest.File{Path: rel, ProductID: 1, SHA256: hex.EncodeToString(sum[:])}
		for offset := 0; offset < len(spec.content); offset += chunkSize {
			slice := spec.content[offset:min(offset+chunkSize, len(spec.content))]
			compressed := deflate(slice)
			c.mu.Lock()
			c.chunks[md5hex(compressed)] = compressed
			c.mu.Unlock()
			f.Chunks = append(f.Chunks, manifest.Chunk{
				CompressedMD5: md5hex(compressed),
				MD5:           md5hex(slice),
				Size: int64(
					len(slice),
				),
				CompressedSize: int64(len(compressed)),
				Offset:         int64(offset),
			})
		}
		b.Files = append(b.Files, f)
	}
	return b
}

func deflate(data []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write(data)
	_ = w.Close()
	return buf.Bytes()
}

func content(n int) []byte { return []byte(rand.Text() + strings.Repeat(rand.Text(), n/26+1))[:n] }

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEveryChunkIsWrittenAtItsOffset(t *testing.T) {
	dir, c := t.TempDir(), newCDN()
	a, b := content(200), content(30)
	report, err := c.engine(Options{}).
		Download(t.Context(), c.build(t, fileSpec{"data/game.bin", a}, fileSpec{"nested/b.bin", b}), dir, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, filepath.Join(dir, "data", "game.bin")), a) ||
		!bytes.Equal(readFile(t, filepath.Join(dir, "nested", "b.bin")), b) {
		t.Error("contents differ")
	}
	if report.Downloaded != 5 || report.Skipped != 0 || report.BytesWritten != 230 ||
		report.Files != 2 {
		t.Errorf("report %+v", report)
	}
}

func TestSupportFilesGoToTheSupportDirectory(t *testing.T) {
	root, c := t.TempDir(), newCDN()
	install, support := filepath.Join(root, "install"), filepath.Join(root, "support")
	config := content(30)
	b := c.build(t, fileSpec{"game.exe", content(10)}, fileSpec{"1/app/lure.ini", config})
	b.Files[1].Flags = []string{"support"}

	if _, err := c.engine(Options{}).Download(t.Context(), b, install, "", nil); err == nil {
		t.Error("downloaded support files with nowhere to put them")
	}
	if _, err := c.engine(Options{}).Download(t.Context(), b, install, support, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, filepath.Join(support, "1", "app", "lure.ini")), config) {
		t.Error("support file differs")
	}
	if _, err := os.Stat(filepath.Join(install, "1")); !os.IsNotExist(err) {
		t.Errorf("support file in the install: %v", err)
	}
}

func TestProgressIsReportedForEveryChunk(t *testing.T) {
	c := newCDN()
	var reports []Progress
	_, err := c.engine(Options{}).
		Download(t.Context(), c.build(t, fileSpec{"game.bin", content(200)}), t.TempDir(), "",
			func(p Progress) { reports = append(reports, p) })
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 4 {
		t.Fatalf("%d reports", len(reports))
	}
	last := reports[len(reports)-1]
	if last.Bytes != 200 || last.Fraction() != 1 || last.Chunks != 4 || last.TotalChunks != 4 {
		t.Errorf("last %+v", last)
	}
}

func TestResuming(t *testing.T) {
	data := content(200)
	tests := []struct {
		name       string
		damage     func(path string) error
		downloaded int
	}{
		{"an intact install downloads nothing", func(string) error { return nil }, 0},
		{"a damaged chunk alone is fetched again", func(p string) error {
			f, err := os.OpenFile(p, os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			_, err = f.WriteAt(make([]byte, chunkSize), 2*chunkSize)
			return errors.Join(err, f.Close())
		}, 1},
		{
			"a truncated file is finished, not restarted",
			func(p string) error { return os.Truncate(p, 2*chunkSize) },
			2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, c := t.TempDir(), newCDN()
			e, b := c.engine(Options{}), c.build(t, fileSpec{"game.bin", data})
			if _, err := e.Download(t.Context(), b, dir, "", nil); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(dir, "game.bin")
			if err := tt.damage(p); err != nil {
				t.Fatal(err)
			}
			before := c.calls.Load()
			report, err := e.Download(t.Context(), b, dir, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if report.Downloaded != tt.downloaded || report.Skipped != 4-tt.downloaded ||
				int(c.calls.Load()-before) != tt.downloaded || !bytes.Equal(readFile(t, p), data) {
				t.Errorf("report %+v after %d chunk requests", report, c.calls.Load()-before)
			}
			if tt.downloaded == 0 && report.BytesWritten != 0 {
				t.Errorf("wrote %d bytes", report.BytesWritten)
			}
		})
	}
}

func TestAShorterFileInANewBuildLeavesNoTail(t *testing.T) {
	dir, c := t.TempDir(), newCDN()
	e := c.engine(Options{})
	older := content(200)
	if _, err := e.Download(
		t.Context(),
		c.build(t, fileSpec{"game.bin", older}),
		dir,
		"",
		nil,
	); err != nil {
		t.Fatal(err)
	}
	// The new build keeps the first two chunks and is shorter.
	newer := bytes.Clone(older[:2*chunkSize+10])
	newer[len(newer)-1] ^= 0xFF
	report, err := e.Download(t.Context(), c.build(t, fileSpec{"game.bin", newer}), dir, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, filepath.Join(dir, "game.bin")), newer) || report.Skipped != 2 ||
		report.Downloaded != 1 {
		t.Errorf("report %+v", report)
	}
}

func TestAFailingChunkIsRetried(t *testing.T) {
	dir, c := t.TempDir(), newCDN()
	var requests atomic.Int32
	c.fail = func() int {
		if requests.Add(1) == 1 {
			return 500
		}
		return 0
	}
	data := content(64)
	report, err := c.engine(Options{}).
		Download(t.Context(), c.build(t, fileSpec{"game.bin", data}), dir, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Downloaded != 1 || !bytes.Equal(readFile(t, filepath.Join(dir, "game.bin")), data) {
		t.Errorf("report %+v", report)
	}
}

func TestGivingUpAfterTheAttemptLimit(t *testing.T) {
	c := newCDN()
	c.fail = func() int { return 500 }
	_, err := c.engine(Options{}).
		Download(t.Context(), c.build(t, fileSpec{"game.bin", content(64)}), t.TempDir(), "", nil)
	if err == nil || !strings.Contains(err.Error(), "gave up on chunk") || c.calls.Load() != 3 {
		t.Errorf("err %v after %d requests", err, c.calls.Load())
	}
}

func TestAChunkThatDoesNotMatchIsRejected(t *testing.T) {
	c := newCDN()
	b := c.build(t, fileSpec{"game.bin", content(64)})
	// Serve something plausible but wrong.
	for hash := range c.chunks {
		c.chunks[hash] = deflate(content(64))
	}
	if _, err := c.engine(Options{}).
		Download(t.Context(), b, t.TempDir(), "", nil); !errors.Is(
		err,
		ErrCorrupt,
	) {
		t.Errorf("err %v", err)
	}
}

func TestFileHashesAreVerifiedWhenAsked(t *testing.T) {
	c := newCDN()
	b := c.build(t, fileSpec{"game.bin", content(100)})
	b.Files[0].SHA256 = strings.Repeat("0", 64)
	if _, err := c.engine(Options{}).Download(t.Context(), b, t.TempDir(), "", nil); err != nil {
		t.Errorf("verified unasked: %v", err)
	}
	_, err := c.engine(Options{VerifyFiles: true}).Download(t.Context(), b, t.TempDir(), "", nil)
	if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "failed verification") {
		t.Errorf("err %v", err)
	}
}

func TestExecutablesAreMadeExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no executable bit")
	}
	dir, c := t.TempDir(), newCDN()
	b := c.build(t, fileSpec{"game.bin", content(64)})
	b.Files[0].Flags = []string{"executable"}
	if _, err := c.engine(Options{}).Download(t.Context(), b, dir, "", nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "game.bin"))
	if err != nil || info.Mode()&0o100 == 0 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
}

func TestCancellingStopsTheDownload(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := newCDN()
	c.fail = func() int { cancel(); return 0 }
	_, err := c.engine(Options{}).
		Download(ctx, c.build(t, fileSpec{"game.bin", content(640)}), t.TempDir(), "", nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err %v", err)
	}
	if n := c.calls.Load(); n > 4 {
		t.Errorf("%d chunk requests after cancelling", n)
	}
}

func TestARefusedSignatureFetchesANewLink(t *testing.T) {
	dir, c := t.TempDir(), newCDN()
	var requests atomic.Int32
	c.fail = func() int {
		if requests.Add(1) == 1 {
			return http.StatusForbidden
		}
		return 0
	}
	e := c.engine(Options{})
	links := 0
	inner := e.HTTP.Transport.(*gogtest.Transport)
	if _, err := e.Download(
		t.Context(),
		c.build(t, fileSpec{"game.bin", content(64)}),
		dir,
		"",
		nil,
	); err != nil {
		t.Fatal(err)
	}
	for _, r := range inner.Requests() {
		if strings.HasSuffix(r.URL.Path, "secure_link") {
			links++
		}
	}
	if links != 2 {
		t.Errorf("%d secure links fetched", links)
	}
}
