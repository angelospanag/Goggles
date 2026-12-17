package library

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog/account"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

const firstPage = `{
  "page": 1, "totalPages": 2, "totalProducts": 3, "hasHiddenProducts": true,
  "products": [
    {
      "id": 1, "title": "Baldur's Gate", "slug": "baldurs_gate", "image": "//images.gog.com/abc123",
      "category": "Role-playing", "rating": 4, "dlcCount": 2, "isGalaxyCompatible": true,
      "worksOn": { "Windows": true, "Mac": true, "Linux": false },
      "releaseDate": { "date": "1998-12-21 00:00:00.000000", "timezone_type": 1, "timezone": "+02:00" },
      "tags": ["12"]
    },
    { "id": 2, "title": "A Game With Nothing Set" }
  ]
}`

const secondPage = `{
  "page": 2, "totalPages": 2, "totalProducts": 3,
  "products": [
    { "id": 3, "title": "Papers, Please", "image": "//images.gog.com/xyz789",
      "worksOn": { "Windows": true, "Mac": false, "Linux": true } }
  ]
}`

// library serves a two-page visible library and a one-page hidden one.
func library(checksum string) *gogtest.Transport {
	return &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		switch q := req.URL.RawQuery; {
		case strings.HasSuffix(req.URL.Path, "userData.json"):
			return gogtest.JSON(
				200,
				fmt.Sprintf(`{"username":"someone","checksum":{"games":%q}}`, checksum),
			)
		case strings.Contains(q, "hiddenFlag=1"):
			return gogtest.JSON(
				200,
				`{"page":1,"totalPages":1,"products":[{"id":99,"title":"Hidden Thing","isHidden":true}]}`,
			)
		case strings.Contains(q, "page=1"):
			return gogtest.JSON(200, firstPage)
		default:
			return gogtest.JSON(200, secondPage)
		}
	}}
}

func ids(games []Game) []int64 {
	out := make([]int64, len(games))
	for i, g := range games {
		out[i] = g.ID
	}
	return out
}

func queried(tr *gogtest.Transport, part string) bool {
	return slices.ContainsFunc(
		tr.Requests(),
		func(r *http.Request) bool { return strings.Contains(r.URL.RawQuery, part) },
	)
}

func TestAnUnchangedChecksumSkipsTheFetch(t *testing.T) {
	tr := library("abc123")
	got, err := Sync(t.Context(), account.New(tr.Client()), "abc123", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Changed || got.Checksum != "abc123" || len(got.Games) != 0 || tr.Calls() != 1 {
		t.Errorf("got %+v after %d calls", got, tr.Calls())
	}
	// The account name comes with the checksum, so it is there on this path too.
	if got.AccountName != "someone" {
		t.Errorf("account %q", got.AccountName)
	}
}

func TestAChangedOrUnknownChecksumFetchesEveryPage(t *testing.T) {
	for _, known := range []string{"", "abc123"} {
		tr := library("def456")
		got, err := Sync(t.Context(), account.New(tr.Client()), known, false)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Changed || got.Checksum != "def456" || got.AccountName != "someone" ||
			got.Pages != 2 ||
			!slices.Equal(ids(got.Games), []int64{1, 2, 3}) {
			t.Errorf("known %q: %+v", known, got)
		}
	}
}

func TestPagesFetchedTogetherKeepGOGsOrder(t *testing.T) {
	// Six pages: the first alone, then two batches. Page n holds the game with id n.
	tr := &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		if strings.HasSuffix(req.URL.Path, "userData.json") {
			return gogtest.JSON(200, `{"checksum":{"games":"abc123"}}`)
		}
		page := req.URL.Query().Get("page")
		return gogtest.JSON(
			200,
			fmt.Sprintf(`{"totalPages":6,"products":[{"id":%s,"title":"Game %s"}]}`, page, page),
		)
	}}
	got, err := Sync(t.Context(), account.New(tr.Client()), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids(got.Games), []int64{1, 2, 3, 4, 5, 6}) || got.Pages != 6 {
		t.Errorf("got %v in %d pages", ids(got.Games), got.Pages)
	}
}

func TestAnEmptyPromisedPageStopsTheWalk(t *testing.T) {
	// Claims five pages but serves nothing after the first.
	tr := &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		switch {
		case strings.HasSuffix(req.URL.Path, "userData.json"):
			return gogtest.JSON(200, `{"checksum":{"games":"abc123"}}`)
		case req.URL.Query().Get("page") == "1":
			return gogtest.JSON(200, `{"totalPages":5,"products":[{"id":1,"title":"One"}]}`)
		}
		return gogtest.JSON(200, `{"totalPages":5,"products":[]}`)
	}}
	got, err := Sync(t.Context(), account.New(tr.Client()), "", false)
	if err != nil {
		t.Fatal(err)
	}
	// userData, page 1, and one batch of pages 2 to 5.
	if len(got.Games) != 1 || tr.Calls() != 1+1+4 {
		t.Errorf("%d games after %d calls", len(got.Games), tr.Calls())
	}
}

func TestHiddenProductsOnlyWhenAsked(t *testing.T) {
	tr := library("abc123")
	got, err := Sync(t.Context(), account.New(tr.Client()), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(
		got.Games,
		func(g Game) bool { return g.ID == 99 },
	); i < 0 ||
		!got.Games[i].Hidden {
		t.Errorf("hidden game missing: %v", ids(got.Games))
	}

	tr = library("abc123")
	got, err = Sync(t.Context(), account.New(tr.Client()), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(ids(got.Games), 99) || queried(tr, "hiddenFlag=1") {
		t.Errorf("hidden products fetched unasked")
	}
}

func TestTheHiddenWalkIsSkippedWhenNothingIsHidden(t *testing.T) {
	tr := &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		if strings.HasSuffix(req.URL.Path, "userData.json") {
			return gogtest.JSON(200, `{"checksum":{"games":"abc123"}}`)
		}
		return gogtest.JSON(
			200,
			`{"totalPages":1,"hasHiddenProducts":false,"products":[{"id":1,"title":"One"}]}`,
		)
	}}
	if _, err := Sync(t.Context(), account.New(tr.Client()), "", true); err != nil {
		t.Fatal(err)
	}
	if queried(tr, "hiddenFlag=1") {
		t.Error("asked for hidden products the account does not have")
	}
}

func TestAProductMapsOntoAGame(t *testing.T) {
	got, err := Sync(t.Context(), account.New(library("abc123").Client()), "", false)
	if err != nil {
		t.Fatal(err)
	}
	g := got.Games[0]
	released := time.Date(1998, 12, 21, 0, 0, 0, 0, time.FixedZone("", 2*60*60))
	if g.ID != 1 ||
		g.Title != "Baldur's Gate" ||
		g.Slug != "baldurs_gate" ||
		g.Category != "Role-playing" ||
		g.Platforms != Windows|Mac ||
		g.CommunityRating != 4 ||
		g.DLCCount != 2 ||
		!g.GalaxyReady ||
		!slices.Equal(g.TagIDs, []string{"12"}) ||
		!g.ReleasedAt.Equal(released) {
		t.Errorf("game %+v", g)
	}
	// Protocol-relative images become https; a game without one, or without worksOn, has none.
	if g.ImageBase != "https://images.gog.com/abc123" || got.Games[1].ImageBase != "" ||
		got.Games[1].Platforms != 0 {
		t.Errorf(
			"images %q %q, platforms %v",
			g.ImageBase,
			got.Games[1].ImageBase,
			got.Games[1].Platforms,
		)
	}
}

func TestCancellingStopsTheWalk(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	tr := &gogtest.Transport{Respond: func(req *http.Request, _ int) *http.Response {
		calls.Add(1)
		if req.URL.Query().Get("page") == "2" {
			cancel()
		}
		if strings.HasSuffix(req.URL.Path, "userData.json") {
			return gogtest.JSON(200, `{"checksum":{"games":"abc123"}}`)
		}
		return gogtest.JSON(200, `{"totalPages":9,"products":[{"id":1,"title":"One"}]}`)
	}}
	_, err := Sync(ctx, account.New(tr.Client()), "", false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	// userData, page 1 and at most the batch in flight; pages 6 to 9 are never asked for.
	if n := calls.Load(); n > 1+1+4 {
		t.Errorf("%d calls", n)
	}
}
