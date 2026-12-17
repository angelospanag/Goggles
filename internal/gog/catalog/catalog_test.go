package catalog

import (
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

// worms is trimmed from the live api.gog.com/v2/games/1462173886, 2026-12-05.
const worms = `{
  "inDevelopment": {"active": false},
  "description": "<p>\nThose intrepid invertebrates return with a vengeance.&nbsp;<br>\n&nbsp;\n</p>\n<ul>\n\t<li>Use over 55 weapons.</li>\n\t<li>Play a 40 mission campaign.</li>\n</ul>",
  "_links": {
    "self": {"href": "https://api.gog.com/v2/games/1462173886"},
    "backgroundImage": {"href": "https://images.gog-statics.com/5053ea4f.jpg"},
    "galaxyBackgroundImage": {"href": "https://images.gog-statics.com/027571c2.jpg"},
    "boxArtImage": {"href": "https://images.gog-statics.com/d10f734e.jpg"}
  },
  "_embedded": {
    "product": {"id": 1462173886, "title": "Worms Armageddon", "globalReleaseDate": "1999-05-31T00:00:00+02:00"},
    "screenshots": [
      {"_links": {"self": {"href": "https://images.gog-statics.com/76eac964_{formatter}.jpg", "templated": true,
                           "formatters": ["product_card_screenshot_112", "product_card_screenshot_748", "1600"]}}},
      {"_links": {"self": {"href": "http://example.com/plain_{formatter}.jpg"}}}
    ],
    "publisher": {"name": "Team17 Digital LTD.", "searchIndex": "team17-digital-ltd"},
    "developers": [{"name": "Team17 Digital Ltd.", "searchIndex": "team17-digital-ltd"}],
    "supportedOperatingSystems": [{
      "operatingSystem": {"name": "windows", "versions": "Windows"},
      "systemRequirements": [
        {"type": "recommended", "description": "",
         "requirements": [{"id": "memory", "name": "Memory:", "description": "4 GB RAM"}]},
        {"type": "minimum", "description": "XP / Vista / 7 <br>\nProcessor: Intel Core 2 Duo",
         "requirements": [
           {"id": "system", "name": "System:", "description": "Windows 10"},
           {"id": "processor", "name": "Processor:", "description": "Intel Core 2 Duo AMD 64x2 or above"},
           {"id": "other", "name": "Other:", "description": ""}
         ]}
      ]
    }],
    "tags": [{"id": 56, "name": "Strategy", "level": 1}, {"id": 57, "name": "Turn-based", "level": 2}],
    "features": [{"name": "Multi-player", "id": "multi"}, {"name": "Single-player", "id": "single"}]
  }
}`

func fetchWorms(t *testing.T) (Product, *gogtest.Transport) {
	t.Helper()
	tr := gogtest.Answer(200, worms)
	p, err := New(tr.Client()).Product(t.Context(), 1462173886, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	return p, tr
}

func TestProductReadsWhatTheGamePageShows(t *testing.T) {
	p, tr := fetchWorms(t)
	if tr.URLs()[0] != "https://api.gog.com/v2/games/1462173886?locale=en-US" {
		t.Errorf("url %s", tr.URLs()[0])
	}
	if p.Title != "Worms Armageddon" || p.Publisher != "Team17 Digital LTD." ||
		!slices.Equal(p.Developers, []string{"Team17 Digital Ltd."}) ||
		!slices.Equal(p.Genres, []string{"Strategy", "Turn-based"}) ||
		!slices.Equal(p.Features, []string{"Multi-player", "Single-player"}) {
		t.Errorf("product %+v", p)
	}
	if !p.ReleasedAt.Equal(time.Date(1999, 5, 30, 22, 0, 0, 0, time.UTC)) {
		t.Errorf("released %v", p.ReleasedAt)
	}
	if p.BackgroundImage != "https://images.gog-statics.com/027571c2.jpg" ||
		p.BoxArtImage != "https://images.gog-statics.com/d10f734e.jpg" {
		t.Errorf("images %q %q", p.BackgroundImage, p.BoxArtImage)
	}
	want := "Those intrepid invertebrates return with a vengeance.\n\n• Use over 55 weapons.\n• Play a 40 mission campaign."
	if p.Description != want {
		t.Errorf("description %q", p.Description)
	}
}

func TestProductKeepsOnlyHTTPSScreenshotTemplates(t *testing.T) {
	p, _ := fetchWorms(t)
	if len(p.Screenshots) != 1 ||
		p.Screenshots[0].At(Large) != "https://images.gog-statics.com/76eac964_1600.jpg" {
		t.Errorf("screenshots %+v", p.Screenshots)
	}
}

func TestRequirementsListMinimumFirstAndDropEmptyRows(t *testing.T) {
	p, _ := fetchWorms(t)
	windows, ok := p.RequirementsFor("windows")
	if !ok || len(windows.Sets) != 2 || windows.Sets[0].Type != "minimum" ||
		windows.Sets[1].Type != "recommended" {
		t.Fatalf("windows %+v", windows)
	}
	want := []Requirement{
		{"system", "System", "Windows 10"},
		{"processor", "Processor", "Intel Core 2 Duo AMD 64x2 or above"},
	}
	if !slices.Equal(windows.Sets[0].Items, want) {
		t.Errorf("minimum %+v", windows.Sets[0].Items)
	}
	if _, ok := p.RequirementsFor("osx"); ok {
		t.Error("osx listed")
	}
}

func TestAProductTheStoreDoesNotList(t *testing.T) {
	_, err := New(
		gogtest.Answer(http.StatusNotFound, `{"error":"not_found"}`).Client(),
	).Product(t.Context(), 1, "en-US")
	if !errors.Is(err, ErrNotListed) {
		t.Errorf("err %v", err)
	}
}

func TestOtherFailuresAreErrors(t *testing.T) {
	_, err := New(
		gogtest.Answer(http.StatusInternalServerError, "oops").Client(),
	).Product(t.Context(), 1, "en-US")
	if err == nil || errors.Is(err, ErrNotListed) {
		t.Errorf("err %v", err)
	}
}

func TestPlainText(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"   ", ""},
		{"plain", "plain"},
		{"a<br>b<br/>c", "a\nb\nc"},
		{"<p>One</p><p>Two</p>", "One\n\nTwo"},
		{"<p>\nWrapped\nin the source\n</p>", "Wrapped in the source"},
		{"Fish &amp; chips&nbsp;&nbsp;today", "Fish & chips today"},
		{"<ul><li>a</li><li>b</li></ul>after", "• a\n• b\n\nafter"},
		{`<div><img src="x.png"></div><hr><p>Text</p>`, "Text"},
		{"<style>p{color:red}</style><script>alert(1)</script>Safe", "Safe"},
		{"<p>a</p><p>&nbsp;</p><p>&nbsp;</p><p>b</p>", "a\n\nb"},
	} {
		if got := PlainText(tc.in); got != tc.want {
			t.Errorf("PlainText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
