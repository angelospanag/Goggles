package linux

import (
	"archive/zip"
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
	"github.com/angelospanag/goggles/internal/gog/products"
	"github.com/angelospanag/goggles/internal/install"
)

const productID = 7

// script stands in for the shell script in front of the zip.
var script = []byte("#!/bin/sh\n# This is an executable installer\n" + strings.Repeat("x", 300))

type item struct {
	name, content string
	mode          fs.FileMode
}

// game is the least a GOG installer has, and some of what is around it.
func game(version string, more ...item) []item {
	return append([]item{
		{"meta/splash.png", "not the game", 0o644},
		{"data/noarch/", "", fs.ModeDir | 0o755},
		{"data/noarch/gameinfo", "Steel: Sky\n" + version + "\n", 0o644},
		{"data/noarch/start.sh", "#!/bin/bash\n", 0o755},
		{"data/noarch/game/steel.x64", "the game " + version, 0o755},
	}, more...)
}

func pack(t *testing.T, items []item) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, i := range items {
		h := &zip.FileHeader{Name: i.name, Method: zip.Deflate}
		h.SetMode(i.mode)
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(i.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return slices.Concat(script, b.Bytes())
}

// shop is a fake GOG with one product.
type shop struct {
	version string
	file    []byte
	// token is the one the CDN accepts; links carry the one current when asked for.
	token  atomic.Int32
	ranges atomic.Int32
	// expire is how many parts to serve before the address expires.
	expire atomic.Int32
	film   bool
}

const partSize = 64

func (s *shop) installers() *Installers {
	tr := &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		token := fmt.Sprint(s.token.Load())
		switch {
		case req.URL.Path == "/products/7" && s.film:
			return gogtest.JSON(200, `{"title": "A concert", "downloads": {"installers": []}}`)
		case req.URL.Path == "/products/7":
			file := func(id string) string {
				return fmt.Sprintf(
					`[{"id": %q, "size": %d, "downlink": "https://api.gog.com/link/%s"}]`,
					id,
					len(s.file),
					id,
				)
			}
			return gogtest.JSON(
				200,
				fmt.Sprintf(`{"title": "Steel: Sky™", "downloads": {"installers": [
				{"os": "windows", "language": "en", "version": "w", "files": %s},
				{"os": "linux", "language": "de", "version": "g", "files": %s},
				{"os": "linux", "language": "en", "version": %q, "files": %s}]}}`,
					file("win"), file("de"), s.version, file("en")),
			)
		case req.URL.Path == "/link/en":
			return gogtest.JSON(200, fmt.Sprintf(
				`{"downlink": "https://cdn.test/a.sh?%s", "checksum": "https://cdn.test/a.xml?%s"}`,
				token,
				token,
			))
		case req.URL.Path == "/a.xml":
			return gogtest.Text(200, s.checksum())
		case req.URL.Path == "/a.sh":
			if req.URL.RawQuery != token {
				return gogtest.Text(403, "expired")
			}
			var from, to int
			if _, err := fmt.Sscanf(
				req.Header.Get("Range"),
				"bytes=%d-%d",
				&from,
				&to,
			); err != nil {
				return gogtest.Bytes(200, s.file)
			}
			if s.expire.Add(-1) == 0 {
				s.token.Add(1)
			}
			s.ranges.Add(1)
			return gogtest.Bytes(206, s.file[from:to+1])
		}
		return gogtest.Text(404, "missing")
	}}
	return &Installers{
		Products: products.New(tr.Client()),
		Engine: &download.Engine{
			HTTP:    tr.Client(),
			Options: download.Options{RetryDelay: time.Millisecond},
		},
	}
}

func (s *shop) checksum() string {
	var b strings.Builder
	fmt.Fprintf(&b, `<file name="steel_sky.sh" md5="x" total_size="%d">`, len(s.file))
	for from := 0; from < len(s.file); from += partSize {
		to := min(from+partSize, len(s.file))
		sum := md5.Sum(s.file[from:to])
		fmt.Fprintf(&b, `<chunk from="%d" to="%d" method="md5">%s</chunk>`,
			from, to-1, hex.EncodeToString(sum[:]))
	}
	return b.String() + "</file>"
}

// fetch resolves and downloads what the shop has into root, and returns where it went.
func (s *shop) fetch(t *testing.T, root string, progress func(download.Progress)) (string, error) {
	t.Helper()
	in := s.installers()
	b, err := in.Resolve(t.Context(), productID)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, b.InstallDirectory)
	_, err = in.Download(t.Context(), b, dir, "", progress)
	return dir, err
}

func read(t *testing.T, parts ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func missing(parts ...string) bool {
	_, err := os.Lstat(filepath.Join(parts...))
	return errors.Is(err, fs.ErrNotExist)
}

func TestInstall(t *testing.T) {
	root := t.TempDir()
	s := &shop{version: "1.0", file: pack(t, game("1.0"))}
	s.expire.Store(3) // the address expires partway through
	var last download.Progress
	dir, err := s.fetch(t, root, func(p download.Progress) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "Steel Sky - Linux"); dir != want {
		t.Errorf("installed to %s, want %s", dir, want)
	}
	if got := read(t, dir, "game", "steel.x64"); got != "the game 1.0" {
		t.Errorf("the game is %q", got)
	}
	if info, err := os.Stat(filepath.Join(dir, "start.sh")); err != nil ||
		runtime.GOOS != "windows" && info.Mode()&0o100 == 0 {
		t.Errorf("start.sh cannot be run: %v, %v", info, err)
	}
	if !missing(dir, "splash.png") || !missing(dir+partialSuffix) {
		t.Error("left the installer, or its own files, behind")
	}
	if !last.Unpacking || last.Chunks != last.TotalChunks || last.Bytes != last.TotalBytes {
		t.Errorf("ended at %+v", last)
	}

	found, ok := install.Library{Root: root}.Find(productID)
	if !ok || found.Platform != Platform || found.Name != "Steel: Sky" || found.Path != dir {
		t.Fatalf("found %+v, %v", found, ok)
	}
	st, err := s.installers().CheckUpdate(t.Context(), productID, found.BuildID)
	if err != nil || st.Available {
		t.Errorf("a new install has an update: %+v, %v", st, err)
	}
}

func TestUpdate(t *testing.T) {
	root := t.TempDir()
	old := &shop{version: "1.0", file: pack(t, game("1.0",
		item{"data/noarch/game/mods/old.pak", "old", 0o644}))}
	dir, err := old.fetch(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	save := filepath.Join(dir, "game", "mods", "save.dat")
	if err := os.WriteFile(save, []byte("my save"), 0o600); err != nil {
		t.Fatal(err)
	}

	s := &shop{version: "1.1", file: pack(t, game("1.1"))}
	found, _ := install.Library{Root: root}.Find(productID)
	st, err := s.installers().CheckUpdate(t.Context(), productID, found.BuildID)
	if err != nil || !st.Available || st.Latest.VersionName != "1.1" {
		t.Fatalf("got %+v, %v", st, err)
	}
	if _, err := s.fetch(t, root, nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "game", "steel.x64"); got != "the game 1.1" {
		t.Errorf("the game is %q", got)
	}
	if !missing(dir, "game", "mods", "old.pak") {
		t.Error("kept a file the new version dropped")
	}
	if got := read(t, save); got != "my save" {
		t.Errorf("the save is %q", got)
	}
}

func TestResume(t *testing.T) {
	root := t.TempDir()
	s := &shop{version: "1.0", file: pack(t, game("1.0"))}
	dir := filepath.Join(root, "Steel Sky - Linux")
	// All but the first part arrived.
	partial := slices.Clone(s.file)
	partial[0] ^= 0xff
	if err := os.WriteFile(dir+partialSuffix, partial, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.fetch(t, root, nil); err != nil {
		t.Fatal(err)
	}
	if n := s.ranges.Load(); n != 1 {
		t.Errorf("fetched %d parts, want only the one missing", n)
	}
}

// An update that fails must not leave a half-new game that reads as installed.
func TestAFailedUpdateIsNotAnInstall(t *testing.T) {
	root := t.TempDir()
	if _, err := (&shop{version: "1", file: pack(t, game("1"))}).fetch(t, root, nil); err != nil {
		t.Fatal(err)
	}
	bad := pack(
		t,
		game("2", item{"data/noarch/game/lib.so", "/etc/passwd", fs.ModeSymlink | 0o777}),
	)
	if _, err := (&shop{version: "2", file: bad}).fetch(t, root, nil); !errors.Is(err, ErrLayout) {
		t.Fatalf("got %v", err)
	}
	if found, ok := (install.Library{Root: root}).Find(productID); ok {
		t.Errorf("still installed: %+v", found)
	}
}

func TestAReplacedInstallerIsRefused(t *testing.T) {
	s := &shop{version: "1.0", file: pack(t, game("1.0"))}
	in := s.installers()
	b, err := in.Resolve(t.Context(), productID)
	if err != nil {
		t.Fatal(err)
	}
	s.version = "1.1"
	dir := filepath.Join(t.TempDir(), "x")
	if _, err := in.Download(t.Context(), b, dir, "", nil); !errors.Is(err, ErrReplaced) {
		t.Errorf("got %v", err)
	}
}

func TestAFilmHasNoInstaller(t *testing.T) {
	s := &shop{film: true}
	if _, err := s.installers().Resolve(t.Context(), productID); !errors.Is(err, ErrNoInstaller) {
		t.Errorf("got %v", err)
	}
}

func TestSplitFilesAreJoined(t *testing.T) {
	s := &shop{version: "1", file: pack(t, game("1",
		item{"data/noarch/game/big.dat.split01", "B", 0o644},
		item{"data/noarch/game/big.dat.split02", "C", 0o644},
		item{"data/noarch/game/big.dat.split00", "A", 0o644},
		item{"data/noarch/game/dlc.dat.split00", "D", 0o644},
		item{"data/noarch/support/split_files", "./game/big.dat\n\n./game/gone.dat\n", 0o644},
		item{"data/noarch/support/split_files_dlc", "./game/dlc.dat", 0o644},
	))}
	root := t.TempDir()
	dir, err := s.fetch(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "game", "big.dat"); got != "ABC" {
		t.Errorf("joined to %q", got)
	}
	if got := read(t, dir, "game", "dlc.dat"); got != "D" {
		t.Errorf("the DLC's joined to %q", got)
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, "game", "*.split*")); len(parts) > 0 {
		t.Errorf("left %v", parts)
	}
	var files []string
	if err := json.Unmarshal([]byte(read(t, dir, fileList)), &files); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(files, filepath.Join("game", "big.dat")) {
		t.Errorf("an update would not know big.dat: %v", files)
	}
}

func TestLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a privilege there, and no game is unpacked there")
	}
	for _, tt := range []struct {
		target string
		ok     bool
	}{
		{"libz.so.1", true},
		{"../start.sh", true},
		{"../../outside", false},
		{"/etc/passwd", false},
	} {
		t.Run(tt.target, func(t *testing.T) {
			s := &shop{version: "1", file: pack(t, game("1",
				item{"data/noarch/game/link", tt.target, fs.ModeSymlink | 0o777}))}
			dir, err := s.fetch(t, t.TempDir(), nil)
			if (err == nil) != tt.ok {
				t.Fatalf("got %v", err)
			}
			if got, _ := os.Readlink(
				filepath.Join(dir, "game", "link"),
			); tt.ok &&
				got != tt.target {
				t.Errorf("links to %q", got)
			}
		})
	}
}

// Nothing is written through a link out of the install, whoever put it there.
func TestNothingIsWrittenOutside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a privilege there, and no game is unpacked there")
	}
	root, outside := t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "Steel Sky - Linux")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "game")); err != nil {
		t.Fatal(err)
	}
	if _, err := (&shop{version: "1", file: pack(t, game("1"))}).fetch(t, root, nil); err == nil {
		t.Error("installed through a link")
	}
	if !missing(outside, "steel.x64") {
		t.Error("wrote outside the install")
	}
}

func TestInstallersGogglesCannotUnpack(t *testing.T) {
	for name, file := range map[string][]byte{
		"not a zip": script,
		"no start script": pack(t, []item{
			{"data/noarch/game/steel.x64", "the game", 0o755},
		}),
		"a path that climbs": pack(t, game("1", item{"data/noarch/../../x", "x", 0o644})),
	} {
		t.Run(name, func(t *testing.T) {
			dir, err := (&shop{version: "1", file: file}).fetch(t, t.TempDir(), nil)
			if !errors.Is(err, ErrLayout) {
				t.Errorf("got %v", err)
			}
			if !missing(dir) {
				t.Error("unpacked some of it")
			}
		})
	}
}

// Past 4 GB a zip ends with a zip64 record, whose locator does not count the script either.
func TestZip64BehindAScript(t *testing.T) {
	plain := pack(t, game("1"))[len(script):]
	end := plain[len(plain)-22:]
	le := binary.LittleEndian
	entries := uint64(le.Uint16(end[10:]))
	size, offset := uint64(le.Uint32(end[12:])), uint64(le.Uint32(end[16:]))

	record := make([]byte, 56)
	le.PutUint32(record, 0x06064b50)
	le.PutUint64(record[4:], 44)
	le.PutUint64(record[24:], entries)
	le.PutUint64(record[32:], entries)
	le.PutUint64(record[40:], size)
	le.PutUint64(record[48:], offset)
	locator := make([]byte, 20)
	le.PutUint32(locator, 0x07064b50)
	le.PutUint64(locator[8:], offset+size)
	le.PutUint32(locator[16:], 1)
	end = slices.Clone(end)
	le.PutUint32(end[16:], 0xffffffff)

	file := slices.Concat(script, plain[:len(plain)-22], record, locator, end)
	if _, err := zip.NewReader(bytes.NewReader(file), int64(len(file))); err == nil {
		t.Log("archive/zip reads this by itself now")
	}
	dir, err := (&shop{version: "1", file: file}).fetch(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "game", "steel.x64"); got != "the game 1" {
		t.Errorf("the game is %q", got)
	}
}

func TestDirectory(t *testing.T) {
	for title, want := range map[string]string{
		"Amnesia: The Dark Descent": "Amnesia The Dark Descent - Linux",
		"Disney's $HOME/`x` (2020)": "Disneys HOMEx 2020 - Linux",
		"../..":                     "7 - Linux",
		"™":                         "7 - Linux",
	} {
		if got := directory(title, productID); got != want {
			t.Errorf("%q goes in %q, want %q", title, got, want)
		}
	}
}
