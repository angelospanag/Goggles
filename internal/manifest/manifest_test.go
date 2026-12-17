package manifest

import (
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/angelospanag/goggles/internal/gog/contentsystem"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

const buildLink = "https://cdn.test/meta/build"

const builds = `{"items": [
  {"build_id": "beta-build", "branch": "beta", "generation": 2, "link": "` + buildLink + `"},
  {"build_id": "public-build", "branch": null, "generation": 2, "version_name": "1.0", "link": "` + buildLink + `"}
]}`

const buildBlobJSON = `{
  "version": 2, "baseProductId": "1", "buildId": "public-build", "platform": "windows",
  "installDirectory": "Absolute Drift", "clientId": "52472569771423029",
  "depots": [
    {"manifest": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "productId": "1", "languages": ["*"], "osBitness": ["64"]},
    {"manifest": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "productId": "1", "languages": ["de-DE"], "osBitness": []},
    {"manifest": "cccccccccccccccccccccccccccccccc", "productId": "999", "languages": ["*"], "osBitness": []}
  ]
}`

const commonDepot = `{"version": 2, "depot": {"items": [
  {"path": "game.exe", "type": "DepotFile", "sha256": "abc123", "flags": ["executable"],
   "chunks": [{"md5": "m1", "compressedMd5": "c1", "size": 10, "compressedSize": 5}]},
  {"path": "data\\big.bin", "type": "DepotFile", "chunks": [
    {"md5": "m2", "compressedMd5": "c2", "size": 100, "compressedSize": 10},
    {"md5": "m3", "compressedMd5": "c3", "size": 150, "compressedSize": 12},
    {"md5": "m4", "compressedMd5": "c4", "size": 50, "compressedSize": 8}]},
  {"path": "app\\lure.ini", "type": "DepotFile", "flags": ["support"],
   "chunks": [{"md5": "m5", "compressedMd5": "c5", "size": 20, "compressedSize": 6}]},
  {"path": "data", "type": "DepotDirectory"},
  {"path": "link", "type": "DepotLink"}
]}}`

const germanDepot = `{"version": 2, "depot": {"items": [
  {"path": "german.pak", "type": "DepotFile", "chunks": [{"md5": "m5", "compressedMd5": "c5", "size": 20, "compressedSize": 9}]},
  {"path": "GAME.exe", "type": "DepotFile", "chunks": [{"md5": "zz", "compressedMd5": "zz", "size": 99, "compressedSize": 9}]}
]}}`

// dlcDepot is a DLC bundled into the same build, belonging to another product.
const dlcDepot = `{"version": 2, "depot": {"items": [
  {"path": "dlc.pak", "type": "DepotFile", "chunks": [{"md5": "m9", "compressedMd5": "c9", "size": 5, "compressedSize": 3}]}
]}}`

func server(buildList string) *gogtest.Transport {
	return &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		p := req.URL.Path
		switch {
		case req.URL.Host == "content-system.gog.com":
			return gogtest.JSON(200, buildList)
		case p == "/meta/build":
			return gogtest.JSON(200, buildBlobJSON)
		case strings.HasSuffix(p, "aaaa"):
			return gogtest.JSON(200, commonDepot)
		case strings.HasSuffix(p, "bbbb"):
			return gogtest.JSON(200, germanDepot)
		case strings.HasSuffix(p, "cccc"):
			return gogtest.JSON(200, dlcDepot)
		}
		return gogtest.JSON(404, "{}")
	}}
}

func resolve(t *testing.T, opts Options) Build {
	t.Helper()
	tr := server(builds)
	r := Resolver{Builds: contentsystem.New(tr.Client()), CDN: contentsystem.NewCDN(tr.Client())}
	if opts.OS == "" {
		opts.OS = "windows"
	}
	b, err := r.Resolve(t.Context(), 1, opts)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func paths(b Build) []string {
	out := make([]string, len(b.Files))
	for i, f := range b.Files {
		out[i] = f.Path
	}
	return out
}

func file(t *testing.T, b Build, p string) File {
	t.Helper()
	i := slices.IndexFunc(b.Files, func(f File) bool { return f.Path == p })
	if i < 0 {
		t.Fatalf("no %s in %v", p, paths(b))
	}
	return b.Files[i]
}

func TestTheNewestBuildOnTheDefaultBranchIsResolved(t *testing.T) {
	b := resolve(t, Options{})
	if b.ID != "public-build" || b.VersionName != "1.0" || b.Platform != "windows" ||
		b.InstallDirectory != "Absolute Drift" || b.ClientID != "52472569771423029" {
		t.Errorf("build %+v", b)
	}
}

func TestFilesAreFlattenedWithChunkOffsets(t *testing.T) {
	b := resolve(t, Options{})
	// Windows separators become this platform's.
	big := file(t, b, filepath.Join("data", "big.bin"))
	var offsets []int64
	for _, c := range big.Chunks {
		offsets = append(offsets, c.Offset)
	}
	if !slices.Equal(offsets, []int64{0, 100, 250}) || big.Size() != 300 ||
		big.DownloadSize() != 30 {
		t.Errorf("offsets %v, size %d, download %d", offsets, big.Size(), big.DownloadSize())
	}
	// A directory and a link are not files; the DLC depot adds one.
	if len(b.Files) != 4 {
		t.Errorf("files %v", paths(b))
	}
	exe := file(t, b, "game.exe")
	if !exe.Executable() || exe.SHA256 != "abc123" {
		t.Errorf("game.exe %+v", exe)
	}
}

func TestDepotsFollowOwnership(t *testing.T) {
	tests := []struct {
		name    string
		owned   map[int64]bool
		withDLC bool
	}{
		// Unknown ownership keeps everything: for inspecting a build.
		{"unknown", nil, true},
		// GOG will not sign downloads of a product not bought.
		{"base only", map[int64]bool{1: true}, false},
		{"dlc owned", map[int64]bool{1: true, 999: true}, true},
		// Resolving a game implies owning it; an incomplete set must not empty the install.
		{"base missing from the set", map[int64]bool{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := resolve(t, Options{Owned: tt.owned})
			if !slices.Contains(paths(b), "game.exe") {
				t.Error("lost the game")
			}
			if slices.Contains(paths(b), "dlc.pak") != tt.withDLC {
				t.Errorf("files %v", paths(b))
			}
			if tt.withDLC && file(t, b, "dlc.pak").ProductID != 999 {
				t.Error("DLC file not signed for the DLC")
			}
		})
	}
}

func TestSupportFilesGoUnderTheirProductID(t *testing.T) {
	b := resolve(t, Options{})
	var support []File
	for _, f := range b.Files {
		if f.Support() {
			support = append(support, f)
		}
	}
	// Relative to the support directory, where each product's script finds its own.
	if len(support) != 1 || support[0].Path != filepath.Join("1", "app", "lure.ini") {
		t.Errorf("support %+v", support)
	}
}

func TestDepotsAreChosenByLanguageAndBitness(t *testing.T) {
	if slices.Contains(paths(resolve(t, Options{})), "german.pak") {
		t.Error("German depot for an English install")
	}
	for _, lang := range []string{"de-DE", "de"} {
		b := resolve(t, Options{Language: lang})
		if !slices.Contains(paths(b), "german.pak") {
			t.Errorf("%s: no German depot", lang)
		}
		// The first depot to claim a path keeps it, whatever its case.
		if exe := file(
			t,
			b,
			"game.exe",
		); exe.Size() != 10 ||
			slices.Contains(paths(b), "GAME.exe") {
			t.Errorf("%s: game.exe taken over: %v", lang, paths(b))
		}
	}
	if slices.Contains(paths(resolve(t, Options{Bitness: "32"})), "game.exe") {
		t.Error("64-bit depot in a 32-bit install")
	}
}

func TestRelativePath(t *testing.T) {
	for _, bad := range []string{`..\..\etc\passwd`, "a/../../b", "", `\`} {
		if got, err := RelativePath(bad); err == nil {
			t.Errorf("%q became %q", bad, got)
		}
	}
	// A leading separator is stripped rather than read as rooted.
	if got, err := RelativePath(
		`\data\file.bin`,
	); err != nil ||
		got != filepath.Join("data", "file.bin") {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestResolvingFailsWithoutAUsableBuild(t *testing.T) {
	tests := []struct {
		list string
		opts Options
		want error
	}{
		{builds, Options{OS: "windows", Branch: "nope"}, ErrNoBuild},
		{
			strings.ReplaceAll(builds, `"generation": 2`, `"generation": 1`),
			Options{OS: "windows"},
			ErrUnsupportedGeneration,
		},
	}
	for _, tt := range tests {
		tr := server(tt.list)
		r := Resolver{
			Builds: contentsystem.New(tr.Client()),
			CDN:    contentsystem.NewCDN(tr.Client()),
		}
		if _, err := r.Resolve(t.Context(), 1, tt.opts); !errors.Is(err, tt.want) {
			t.Errorf("err %v, want %v", err, tt.want)
		}
	}
}
