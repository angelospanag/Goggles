package products

import (
	"net/http"
	"strings"
	"testing"

	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

const productJSON = `{"id": 1207659259, "title": "Amnesia: The Dark Descent", "downloads": {
  "installers": [
    {"id": "installer_windows_en", "os": "windows", "language": "en", "version": "1.41b",
     "files": [{"id": "en1installer0", "size": 10, "downlink": "https://api.gog.com/products/1/downlink/installer/en1installer0"}]},
    {"id": "installer_linux_en", "os": "linux", "language": "en", "version": null, "total_size": 1373634560,
     "files": [{"id": "en3installer0", "size": 1373634560,
       "downlink": "https://api.gog.com/products/1207659259/downlink/installer/en3installer0"}]}
  ], "patches": [], "language_packs": [], "bonus_content": []}}`

func TestProduct(t *testing.T) {
	tr := gogtest.Answer(200, productJSON)
	p, err := New(tr.Client()).Product(t.Context(), 1207659259)
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://api.gog.com/products/1207659259?expand=downloads"; tr.URLs()[0] != want {
		t.Errorf("asked %s, want %s", tr.URLs()[0], want)
	}
	if p.Title != "Amnesia: The Dark Descent" || len(p.Installers) != 2 {
		t.Fatalf("got %+v", p)
	}
	linux := p.Installers[1]
	if linux.OS != "linux" || linux.Version != "" || linux.Files[0].Size != 1373634560 {
		t.Errorf("got %+v", linux)
	}
}

func TestLink(t *testing.T) {
	const downlink = "https://api.gog.com/products/1/downlink/installer/en3installer0"
	good := `{"downlink": "https://cdn.test/a.sh?token=x", "checksum": "https://cdn.test/a.sh.xml?token=y"}`
	for _, tt := range []struct {
		name, downlink, answer string
		ok                     bool
	}{
		{"good", downlink, good, true},
		{"another host", "https://elsewhere.test/products/1", good, false},
		{"a host that starts alike", "https://api.gog.com.evil.test/x", good, false},
		{"plain http", downlink, strings.Replace(good, "https", "http", 1), false},
		{"nothing", downlink, `{}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr := gogtest.Answer(200, tt.answer)
			l, err := New(tr.Client()).Link(t.Context(), File{ID: "f", Downlink: tt.downlink})
			if (err == nil) != tt.ok {
				t.Fatalf("got %+v, %v", l, err)
			}
			if tt.ok && l.ChecksumURL != "https://cdn.test/a.sh.xml?token=y" {
				t.Errorf("got %+v", l)
			}
			if tt.downlink != downlink && tr.Calls() != 0 {
				t.Error("sent the request")
			}
		})
	}
}

func TestChecksum(t *testing.T) {
	const good = `<file name="a.sh" available="1" md5="ff" chunks="2" total_size="15">
	<chunk id="0" from="0" to="9" method="md5">aa</chunk>
	<chunk id="1" from="10" to="14" method="md5">bb</chunk>
</file>`
	for _, tt := range []struct {
		name, xml string
		ok        bool
	}{
		{"good", good, true},
		{"a gap", strings.Replace(good, `from="10"`, `from="11"`, 1), false},
		{"short", strings.Replace(good, `total_size="15"`, `total_size="16"`, 1), false},
		{"another hash", strings.Replace(good, `"md5">bb`, `"sha1">bb`, 1), false},
		{"no chunks", `<file name="a.sh" total_size="0"></file>`, false},
		{"not xml", `{}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr := &gogtest.Transport{Respond: func(*http.Request, int) *http.Response {
				return gogtest.Text(200, tt.xml)
			}}
			sum, err := New(
				tr.Client(),
			).Checksum(t.Context(), Link{ChecksumURL: "https://cdn.test/a"})
			if (err == nil) != tt.ok {
				t.Fatalf("got %+v, %v", sum, err)
			}
			if tt.ok && (sum.Size != 15 || len(sum.Chunks) != 2 || sum.Chunks[1].Hash != "bb") {
				t.Errorf("got %+v", sum)
			}
		})
	}
}
