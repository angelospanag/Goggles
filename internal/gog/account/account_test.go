package account

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

func TestUserDataReadsTheIdentityAndChecksums(t *testing.T) {
	tr := gogtest.Answer(200, `{
	  "country": "GB", "isLoggedIn": true,
	  "userId": "48485266454929432", "galaxyUserId": "48485266454929432",
	  "username": "someone", "email": "someone@example.com",
	  "checksum": {"cart": "0", "games": "abc123", "wishlist": "def456",
	               "games_rating": "ghi789", "reviews_votes": "jkl012"},
	  "purchasedItems": {"games": 42, "movies": 1}
	}`)
	u, err := New(tr.Client()).UserData(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !u.IsLoggedIn || u.Username != "someone" || u.Checksum.Games != "abc123" ||
		u.PurchasedItems.Games != 42 {
		t.Errorf("user %+v", u)
	}
	// These two keys are snake_case where the rest is camelCase.
	if u.Checksum.GamesRating != "ghi789" || u.Checksum.ReviewsVotes != "jkl012" {
		t.Errorf("checksum %+v", u.Checksum)
	}
	if got := tr.URLs(); !slices.Equal(got, []string{"https://embed.gog.com/userData.json"}) {
		t.Errorf("urls %q", got)
	}
}

func TestOwnedProductIDs(t *testing.T) {
	tr := gogtest.Answer(200, `{"owned":[1207658930,1207666633,3000]}`)
	ids, err := New(tr.Client()).OwnedProductIDs(t.Context())
	if err != nil || !slices.Equal(ids, []int64{1207658930, 1207666633, 3000}) {
		t.Errorf("ids %v, %v", ids, err)
	}
	if tr.URLs()[0] != "https://embed.gog.com/user/data/games" {
		t.Errorf("url %s", tr.URLs()[0])
	}
}

const onePageOfProducts = `{
  "page": 1, "totalPages": 2, "totalProducts": 51, "productsPerPage": 50,
  "moviesCount": 0, "sortBy": "date_purchased",
  "tags": [{"id": "12", "name": "FAVORITE", "productCount": 3}],
  "products": [{
    "id": 1207658930, "title": "Baldur's Gate", "slug": "baldurs_gate",
    "url": "/game/baldurs_gate", "image": "//images.gog.com/abc123",
    "category": "Role-playing", "dlcCount": 0, "isGame": true, "isMovie": false,
    "isHidden": false, "isGalaxyCompatible": true,
    "worksOn": {"Windows": true, "Mac": true, "Linux": false},
    "availability": {"isAvailable": true, "isAvailableInAccount": true},
    "tags": []
  }]
}`

func TestFilteredProductsSendsThePagingParameters(t *testing.T) {
	tr := gogtest.Answer(200, onePageOfProducts)
	if _, err := New(tr.Client()).FilteredProducts(t.Context(), 3, true); err != nil {
		t.Fatal(err)
	}
	q := tr.Requests()[0].URL.Query()
	if q.Get("mediaType") != "1" || q.Get("page") != "3" || q.Get("hiddenFlag") != "1" {
		t.Errorf("query %v", q)
	}
}

func TestFilteredProductsReadsAPage(t *testing.T) {
	p, err := New(
		gogtest.Answer(200, onePageOfProducts).Client(),
	).FilteredProducts(t.Context(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.TotalPages != 2 || p.TotalProducts != 51 || len(p.Products) != 1 {
		t.Fatalf("page %+v", p)
	}
	g := p.Products[0]
	if g.ID != 1207658930 || g.Title != "Baldur's Gate" || !g.WorksOn.Windows || g.WorksOn.Linux ||
		!g.Availability.IsAvailableInAccount {
		t.Errorf("product %+v", g)
	}
	if p.Tags[0].Name != "FAVORITE" || p.Tags[0].ProductCount != 3 {
		t.Errorf("tags %+v", p.Tags)
	}
}

func TestFilteredProductsRefusesAPageBelowOne(t *testing.T) {
	tr := gogtest.Answer(200, onePageOfProducts)
	if _, err := New(
		tr.Client(),
	).FilteredProducts(t.Context(), 0, false); err == nil ||
		tr.Calls() != 0 {
		t.Errorf("err %v after %d calls", err, tr.Calls())
	}
}

func TestProductTagsAreReadInEveryShape(t *testing.T) {
	for _, tags := range []string{`["12","34"]`, `[{"id":"12","name":"FAVORITE"},{"id":"34","name":"BACKLOG"}]`, `[12,34]`} {
		tr := gogtest.Answer(
			200,
			`{"totalPages": 1, "products": [{"id": 1, "title": "A Game", "tags": `+tags+`}]}`,
		)
		p, err := New(tr.Client()).FilteredProducts(t.Context(), 1, false)
		if err != nil || !slices.Equal(p.Products[0].Tags, TagIDs{"12", "34"}) {
			t.Errorf("%s: %v, %v", tags, p.Products, err)
		}
	}
}

func TestGameDetailsReadsDetailExtrasAndDLCs(t *testing.T) {
	tr := gogtest.Answer(200, `{
	  "title": "Baldur's Gate II: Enhanced Edition", "releaseTimestamp": 1431993600,
	  "extras": [
	    {"manualUrl": "/downloads/baldurs_gate_2_enhanced_edition/36323", "name": "manual",
	     "type": "manuals", "info": 1, "size": "5 MB"},
	    {"manualUrl": "/downloads/baldurs_gate_2_enhanced_edition/36343", "name": "wallpapers",
	     "type": "wallpapers", "info": 10, "size": "7 MB"}
	  ],
	  "dlcs": [{"title": "Hearts of Stone"}, {"title": "Blood and Wine"}]
	}`)
	d, err := New(tr.Client()).GameDetails(t.Context(), 1207666373)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Extras) != 2 || d.Extras[1] != (Extra{
		ManualURL: "/downloads/baldurs_gate_2_enhanced_edition/36343",
		Name:      "wallpapers", Type: "wallpapers", Info: 10, Size: "7 MB",
	}) {
		t.Errorf("extras %+v", d.Extras)
	}
	if len(d.DLCs) != 2 || d.DLCs[1].Title != "Blood and Wine" {
		t.Errorf("dlcs %+v", d.DLCs)
	}
	if tr.URLs()[0] != "https://embed.gog.com/account/gameDetails/1207666373.json" {
		t.Errorf("url %s", tr.URLs()[0])
	}
}

func TestGameDetailsOfAnUnownedProduct(t *testing.T) {
	if _, err := New(
		gogtest.Answer(200, "null").Client(),
	).GameDetails(t.Context(), 1); !errors.Is(
		err,
		ErrNotOwned,
	) {
		t.Errorf("err %v", err)
	}
}

func TestDownloadExtraSavesUnderTheNameGOGRedirectedTo(t *testing.T) {
	payload := []byte{1, 2, 3, 4, 5}
	tr := &gogtest.Transport{Respond: func(req *http.Request, call int) *http.Response {
		if call == 1 {
			resp := gogtest.Response(http.StatusFound, "", nil)
			resp.Header.Set(
				"Location",
				"https://gog-cdn-fastly.gog.com/secure/extras/baldurs_gate_2_avatars.zip?token=x",
			)
			return resp
		}
		return gogtest.Bytes(200, payload)
	}}
	dir := t.TempDir()
	got, err := New(
		tr.Client(),
	).DownloadExtra(t.Context(), "/downloads/baldurs_gate_2_enhanced_edition/36333", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(dir, "baldurs_gate_2_avatars.zip") {
		t.Errorf("path %s", got)
	}
	if data, _ := os.ReadFile(got); !slices.Equal(data, payload) {
		t.Errorf("contents %v", data)
	}
	if _, err := os.Stat(got + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("partial file: %v", err)
	}
	if tr.URLs()[0] != "https://embed.gog.com/downloads/baldurs_gate_2_enhanced_edition/36333" {
		t.Errorf("urls %q", tr.URLs())
	}
}

func TestDownloadExtraRefusesAnythingButAnEmbedDownloadsPath(t *testing.T) {
	for _, manualURL := range []string{"//evil.example/downloads/x/1", "https://evil.example/downloads/x/1", "/account/userData.json"} {
		tr := gogtest.Answer(200, "{}")
		if _, err := New(
			tr.Client(),
		).DownloadExtra(t.Context(), manualURL, t.TempDir(), nil); err == nil ||
			tr.Calls() != 0 {
			t.Errorf("%s: err %v after %d calls", manualURL, err, tr.Calls())
		}
	}
}

func TestDownloadExtraDoesNotSaveAWebPage(t *testing.T) {
	tr := &gogtest.Transport{Respond: func(*http.Request, int) *http.Response {
		return gogtest.HTML(200, "<html>Sign in</html>")
	}}
	dir := filepath.Join(t.TempDir(), "goodies")
	if _, err := New(
		tr.Client(),
	).DownloadExtra(t.Context(), "/downloads/game/1", dir, nil); err == nil {
		t.Error("saved a web page")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("directory: %v", err)
	}
}

func TestExtraFileNameIsABareFileName(t *testing.T) {
	for _, tc := range []struct{ disposition, final, want string }{
		{`attachment; filename="manual.pdf"`, "", "manual.pdf"},
		{`attachment; filename="../../etc/passwd"`, "", "passwd"},
		{"", "https://cdn.gog.com/a/b/soundtrack%20mp3.zip", "soundtrack mp3.zip"},
		{"", "https://cdn.gog.com/", "extra-36323"},
	} {
		resp := gogtest.Bytes(200, nil)
		if tc.disposition != "" {
			resp.Header.Set("Content-Disposition", tc.disposition)
		}
		if tc.final != "" {
			resp.Request, _ = http.NewRequest(http.MethodGet, tc.final, http.NoBody)
		}
		if got := ExtraFileName(resp, "/downloads/game/36323"); got != tc.want {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}

func TestAFailedRequestCarriesTheStatusAndBody(t *testing.T) {
	_, err := New(
		gogtest.Answer(http.StatusForbidden, `{"error":"nope"}`).Client(),
	).UserData(t.Context())
	var status *gog.StatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusForbidden ||
		!strings.Contains(status.Body, "nope") {
		t.Errorf("err %v", err)
	}
}

func TestALoginPageWithA200IsAnError(t *testing.T) {
	tr := gogtest.Answer(200, "<!DOCTYPE html><html><body>Sign in</body></html>")
	if _, err := New(
		tr.Client(),
	).UserData(t.Context()); err == nil ||
		!strings.Contains(err.Error(), "could not be read") {
		t.Errorf("err %v", err)
	}
}

func TestPHPTime(t *testing.T) {
	for _, tc := range []struct {
		in   PHPTime
		want time.Time
	}{
		{PHPTime{Date: "1996-09-09 00:00:00.000000", TimezoneType: 1, Timezone: "+02:00"}, time.Date(1996, 9, 9, 0, 0, 0, 0, time.FixedZone("", 2*3600))},
		{PHPTime{Date: "2020-01-02 03:04:05.000000", Timezone: "-05:00"}, time.Date(2020, 1, 2, 3, 4, 5, 0, time.FixedZone("", -5*3600))},
		{PHPTime{Date: "2020-06-01 12:00:00.000000", TimezoneType: 3, Timezone: "Europe/Warsaw"}, time.Date(2020, 6, 1, 10, 0, 0, 0, time.UTC)},
		{PHPTime{Date: "2020-06-01 12:00:00", Timezone: "+00:00"}, time.Date(2020, 6, 1, 12, 0, 0, 0, time.UTC)},
		{PHPTime{Date: "2020-06-01 12:00:00.000000", Timezone: "Mars/Olympus"}, time.Date(2020, 6, 1, 12, 0, 0, 0, time.UTC)},
	} {
		got, ok := tc.in.Time()
		if !ok || !got.Equal(tc.want) {
			t.Errorf("%+v: got %v, %v", tc.in, got, ok)
		}
	}
	for _, date := range []string{"", "not a date"} {
		if _, ok := (PHPTime{Date: date, Timezone: "+02:00"}).Time(); ok {
			t.Errorf("%q read as a date", date)
		}
	}
}
