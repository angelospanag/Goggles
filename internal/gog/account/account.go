// Package account is a client of embed.gog.com, GOG's legacy account API: the owned library, the
// user's data, and each game's details and goodies.
//
// Every endpoint needs a signed-in user, so the http.Client given to New must sign its requests
// (auth.Transport). The host has its own JSON dialect, and its types are not shared with
// api.gog.com's.
package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
)

// gameMediaType asks for games, as opposed to movies (2).
const gameMediaType = "1"

// ErrNotOwned reports a product the account does not own: gameDetails answers a literal null.
var ErrNotOwned = errors.New("account: the account does not own the product")

// Client is a client of embed.gog.com.
type Client struct {
	http *http.Client
}

// New returns a client that sends its requests through c.
func New(c *http.Client) *Client { return &Client{http: c} }

// UserData returns the signed-in user, with the checksums that tell when the library changed.
func (c *Client) UserData(ctx context.Context) (UserData, error) {
	data, err := gog.GetJSON(ctx, c.http, gog.EmbedHost+"/userData.json")
	if err != nil {
		return UserData{}, err
	}
	var u UserData
	// A signed-out session gets an HTML login page with a 200, here and below.
	if err := json.Unmarshal(data, &u); err != nil {
		return UserData{}, fmt.Errorf("account: the user data could not be read: %w", err)
	}
	return u, nil
}

// OwnedProductIDs returns the ids of the products the account owns, with no metadata.
func (c *Client) OwnedProductIDs(ctx context.Context) ([]int64, error) {
	data, err := gog.GetJSON(ctx, c.http, gog.EmbedHost+"/user/data/games")
	if err != nil {
		return nil, err
	}
	var owned struct {
		Owned []int64 `json:"owned"`
	}
	if err := json.Unmarshal(data, &owned); err != nil {
		return nil, fmt.Errorf("account: the owned games could not be read: %w", err)
	}
	return owned.Owned, nil
}

// FilteredProducts returns a page, from 1, of the owned library, or of its hidden products.
func (c *Client) FilteredProducts(
	ctx context.Context,
	page int,
	hidden bool,
) (ProductsPage, error) {
	if page < 1 {
		return ProductsPage{}, fmt.Errorf("account: page %d: pages count from 1", page)
	}
	hiddenFlag := "0"
	if hidden {
		hiddenFlag = "1"
	}
	query := url.Values{
		"mediaType":  {gameMediaType},
		"page":       {strconv.Itoa(page)},
		"hiddenFlag": {hiddenFlag},
	}
	data, err := gog.GetJSON(
		ctx,
		c.http,
		gog.EmbedHost+"/account/getFilteredProducts?"+query.Encode(),
	)
	if err != nil {
		return ProductsPage{}, err
	}
	var p ProductsPage
	if err := json.Unmarshal(data, &p); err != nil {
		return ProductsPage{}, fmt.Errorf(
			"account: page %d of the library could not be read: %w",
			page,
			err,
		)
	}
	return p, nil
}

// GameDetails returns the details of an owned product, or ErrNotOwned.
func (c *Client) GameDetails(ctx context.Context, productID int64) (GameDetails, error) {
	data, err := gog.GetJSON(
		ctx,
		c.http,
		fmt.Sprintf("%s/account/gameDetails/%d.json", gog.EmbedHost, productID),
	)
	if err != nil {
		return GameDetails{}, err
	}
	var d *GameDetails
	if err := json.Unmarshal(data, &d); err != nil {
		return GameDetails{}, fmt.Errorf(
			"account: the details of %d could not be read: %w",
			productID,
			err,
		)
	}
	if d == nil {
		return GameDetails{}, ErrNotOwned
	}
	return *d, nil
}

// DownloadExtra downloads a goodie into dir and returns the file's path. progress, if not nil, is
// told the bytes written.
//
// The address redirects to a signed CDN one, which names the file. It streams to a .part file,
// renamed once complete.
func (c *Client) DownloadExtra(
	ctx context.Context,
	manualURL, dir string,
	progress func(int64),
) (string, error) {
	// GOG's input, requested with the bearer token: "//elsewhere" would send that to another host.
	target, err := url.Parse(gog.EmbedHost + manualURL)
	if !strings.HasPrefix(manualURL, "/downloads/") || err != nil ||
		target.Host != "embed.gog.com" {
		return "", fmt.Errorf("account: refusing to download an extra from %q", manualURL)
	}

	resp, err := gog.Get(ctx, c.http, target.String(), nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if mediaType, _, _ := mime.ParseMediaType(
		resp.Header.Get("Content-Type"),
	); mediaType == "text/html" {
		return "", fmt.Errorf(
			"account: GOG answered %s with a web page instead of the file",
			target,
		)
	}

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("account: %w", err)
	}
	dest := filepath.Join(dir, ExtraFileName(resp, manualURL))
	partial := dest + ".part"
	f, err := os.Create(partial)
	if err != nil {
		return "", fmt.Errorf("account: %w", err)
	}
	_, err = io.Copy(f, &progressReader{r: resp.Body, report: progress})
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", fmt.Errorf("account: downloading %s: %w", manualURL, err)
	}
	if err := os.Rename(partial, dest); err != nil {
		return "", fmt.Errorf("account: %w", err)
	}
	return dest, nil
}

// ExtraFileName returns a goodie's bare file name: Content-Disposition's, else the final address's
// last segment, else its id.
func ExtraFileName(resp *http.Response, manualURL string) string {
	var name string
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil {
		name = params["filename"]
	}
	if strings.TrimSpace(name) == "" && resp.Request != nil {
		name = path.Base(resp.Request.URL.Path)
	}
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if strings.TrimSpace(name) == "" || name == "." || name == ".." || name == "/" {
		name = "extra-" + path.Base(strings.TrimRight(manualURL, "/"))
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
}

type progressReader struct {
	r       io.Reader
	written int64
	report  func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.written += int64(n)
	if n > 0 && p.report != nil {
		p.report(p.written)
	}
	return n, err // an io.Reader passes its source's errors on, io.EOF included
}

// UserData is the body of userData.json.
type UserData struct {
	UserID         string         `json:"userId"`
	GalaxyUserID   string         `json:"galaxyUserId"`
	Username       string         `json:"username"`
	Email          string         `json:"email"`
	Avatar         string         `json:"avatar"`
	Country        string         `json:"country"`
	IsLoggedIn     bool           `json:"isLoggedIn"`
	Checksum       Checksum       `json:"checksum"`
	PurchasedItems PurchasedItems `json:"purchasedItems"`
}

// Checksum holds a revision marker per collection, which changes when the collection does.
//
// Two of these keys are snake_case, unlike the rest of embed's JSON.
type Checksum struct {
	Games        string `json:"games"`
	Wishlist     string `json:"wishlist"`
	Cart         string `json:"cart"`
	ReviewsVotes string `json:"reviews_votes"`
	GamesRating  string `json:"games_rating"`
}

// PurchasedItems counts what the account bought.
type PurchasedItems struct {
	Games  int `json:"games"`
	Movies int `json:"movies"`
}

// ProductsPage is one page of account/getFilteredProducts.
type ProductsPage struct {
	Page            int    `json:"page"`
	TotalPages      int    `json:"totalPages"`
	TotalProducts   int    `json:"totalProducts"`
	ProductsPerPage int    `json:"productsPerPage"`
	MoviesCount     int    `json:"moviesCount"`
	SortBy          string `json:"sortBy"`
	// HasHiddenProducts tells whether fetching the hidden products is worthwhile.
	HasHiddenProducts          bool      `json:"hasHiddenProducts"`
	UpdatedProductsCount       int       `json:"updatedProductsCount"`
	HiddenUpdatedProductsCount int       `json:"hiddenUpdatedProductsCount"`
	Products                   []Product `json:"products"`
	// Tags are the user's tag definitions, which products refer to by id.
	Tags []Tag `json:"tags"`
}

// Product is one owned product of a ProductsPage.
type Product struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Slug  string `json:"slug"`
	URL   string `json:"url"`
	// Image is protocol-relative and without an extension, as //images.gog.com/abc.
	Image    string `json:"image"`
	Category string `json:"category"`
	// Rating is GOG's community average, 0 to 5 whole stars, 0 without one. The user's own is
	// elsewhere.
	Rating             int          `json:"rating"`
	DLCCount           int          `json:"dlcCount"`
	Updates            int          `json:"updates"`
	IsNew              bool         `json:"isNew"`
	IsHidden           bool         `json:"isHidden"`
	IsGame             bool         `json:"isGame"`
	IsMovie            bool         `json:"isMovie"`
	IsGalaxyCompatible bool         `json:"isGalaxyCompatible"`
	IsInDevelopment    bool         `json:"isInDevelopment"`
	IsComingSoon       bool         `json:"isComingSoon"`
	WorksOn            WorksOn      `json:"worksOn"`
	ReleaseDate        *PHPTime     `json:"releaseDate"`
	Availability       Availability `json:"availability"`
	Tags               TagIDs       `json:"tags"`
}

// WorksOn lists the platforms a product has builds for. GOG's keys are PascalCase.
type WorksOn struct {
	Windows bool `json:"windows"`
	Mac     bool `json:"mac"`
	Linux   bool `json:"linux"`
}

// Availability tells whether a product can be downloaded.
type Availability struct {
	IsAvailable          bool `json:"isAvailable"`
	IsAvailableInAccount bool `json:"isAvailableInAccount"`
}

// Tag is one of the user's tags.
type Tag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ProductCount is how many products carry the tag.
	ProductCount int `json:"productCount"`
}

// TagIDs are a product's tag ids. GOG has sent ["12"], [12] and [{"id":"12"}]; all are read.
type TagIDs []string

// UnmarshalJSON implements json.Unmarshaler.
func (t *TagIDs) UnmarshalJSON(data []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("account: tags: %w", err)
	}
	ids := make(TagIDs, 0, len(raw))
	for _, item := range raw {
		var obj struct {
			ID json.RawMessage `json:"id"`
		}
		if json.Unmarshal(item, &obj) == nil && obj.ID != nil {
			item = obj.ID
		}
		if id, ok := scalarID(item); ok {
			ids = append(ids, id)
		}
	}
	*t = ids
	return nil
}

func scalarID(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String(), true
	}
	return "", false
}

// GameDetails is the body of account/gameDetails/{id}.json, without the offline installers.
type GameDetails struct {
	Title                string   `json:"title"`
	BackgroundImage      string   `json:"backgroundImage"`
	CDKey                string   `json:"cdKey"`
	TextInformation      string   `json:"textInformation"`
	Changelog            string   `json:"changelog"`
	ForumLink            string   `json:"forumLink"`
	IsPreOrder           bool     `json:"isPreOrder"`
	IsBaseProductMissing bool     `json:"isBaseProductMissing"`
	ReleaseTimestamp     int64    `json:"releaseTimestamp"`
	Features             []string `json:"features"`
	Tags                 []string `json:"tags"`
	// Extras are the goodies: manuals, soundtracks, wallpapers, add-ons.
	Extras []Extra `json:"extras"`
	// DLCs are only those the account owns, each shaped like its parent.
	DLCs []GameDetails `json:"dlcs"`
}

// Extra is one goodie. Type is GOG's label and not always right; Size is display text, as "5 MB".
type Extra struct {
	ManualURL string `json:"manualUrl"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	// Info is how many files the goodie bundles, when GOG says.
	Info int    `json:"info"`
	Size string `json:"size"`
}

// PHPTime is a date as PHP's DateTime serializes it: {"date": "1996-09-09 00:00:00.000000",
// "timezone_type": 1, "timezone": "+02:00"}.
type PHPTime struct {
	Date         string `json:"date"`
	TimezoneType int    `json:"timezone_type"`
	Timezone     string `json:"timezone"`
}

// Time returns the instant, and false if it cannot be read. Timezone is an offset or a zone's name;
// anything else reads as UTC.
func (p PHPTime) Time() (time.Time, bool) {
	loc := p.location()
	for _, layout := range []string{"2006-01-02 15:04:05.000000", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, p.Date, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (p PHPTime) location() *time.Location {
	tz := strings.TrimSpace(p.Timezone)
	if tz == "" {
		return time.UTC
	}
	if offset, err := time.Parse("-07:00", tz); err == nil {
		_, secs := offset.Zone()
		return time.FixedZone(tz, secs)
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.UTC
}
