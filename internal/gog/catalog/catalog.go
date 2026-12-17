// Package catalog is a client of GOG's public store catalogue, api.gog.com/v2/games/{id}: a game's
// description, developers, genres, artwork, screenshots and system requirements.
//
// It needs no sign-in. The endpoint is undocumented; its HAL-style JSON was captured from live
// answers (2026-12-05).
package catalog

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
)

// ErrNotListed reports a 404: accounts can own products withdrawn from sale.
var ErrNotListed = errors.New("catalog: the store does not list the product")

// Client is a client of the store catalogue.
type Client struct {
	http *http.Client
}

// New returns a client that sends its requests through c.
func New(c *http.Client) *Client { return &Client{http: c} }

// Product returns the store's view of a product in locale, as "en-US", or ErrNotListed.
func (c *Client) Product(ctx context.Context, productID int64, locale string) (Product, error) {
	data, err := gog.GetJSON(
		ctx,
		c.http,
		fmt.Sprintf("%s/v2/games/%d?locale=%s", gog.APIHost, productID, url.QueryEscape(locale)),
	)
	if gog.IsStatus(err, http.StatusNotFound) {
		return Product{}, ErrNotListed
	}
	if err != nil {
		return Product{}, err
	}
	var raw rawGame
	if err := json.Unmarshal(data, &raw); err != nil {
		return Product{}, fmt.Errorf("catalog: reading product %d: %w", productID, err)
	}
	return raw.product(productID), nil
}

// Product is what the store says about a product. Nothing in it depends on the account.
type Product struct {
	ID    int64
	Title string
	// Description is the store's description as plain text; GOG publishes HTML.
	Description string
	Developers  []string
	Publisher   string
	// Genres are genre and theme tags, broadest first ("Strategy", "Turn-based", …).
	Genres []string
	// Features are store features, as "Single-player" or "Cloud saves".
	Features []string
	// ReleasedAt is the original release, not the day the game came to GOG; zero if unknown.
	ReleasedAt  time.Time
	Screenshots []Screenshot
	// BackgroundImage is the art Galaxy shows behind a game's page, sharper than gameDetails'; or
	// "".
	BackgroundImage string
	// BoxArtImage is the 342×482 portrait cover Galaxy and Heroic show in library grids.
	BoxArtImage string
	// Requirements has an entry per operating system the store lists.
	Requirements []SystemRequirements
}

// RequirementsFor returns the requirements for os ("windows", "osx", "linux"), if listed.
func (p Product) RequirementsFor(os string) (SystemRequirements, bool) {
	i := slices.IndexFunc(
		p.Requirements,
		func(r SystemRequirements) bool { return strings.EqualFold(r.OS, os) },
	)
	if i < 0 {
		return SystemRequirements{}, false
	}
	return p.Requirements[i], true
}

// Screenshot is an address template: GOG serves several sizes, by a {formatter} placeholder.
type Screenshot struct {
	Template string
}

// Renditions of a screenshot.
const (
	// Card is the 748 px wide rendition of the store's product cards, right for thumbnails.
	Card = "product_card_screenshot_748"
	// Large is the largest rendition, 1600 px wide.
	Large = "1600"
)

// At returns the address of the screenshot's rendition formatter.
func (s Screenshot) At(formatter string) string {
	return strings.ReplaceAll(s.Template, "{formatter}", formatter)
}

// SystemRequirements are the requirements for one operating system.
type SystemRequirements struct {
	// OS is "windows", "osx" or "linux", the names the content system uses.
	OS string
	// Sets lists minimum first, then recommended, when both are listed.
	Sets []RequirementSet
}

// RequirementSet is the minimum or the recommended requirements.
type RequirementSet struct {
	// Type is "minimum" or "recommended".
	Type  string
	Items []Requirement
}

// Requirement is one line of a requirement set.
type Requirement struct {
	// ID is a stable key, as "processor" or "memory".
	ID string
	// Name is the label, without GOG's trailing colon.
	Name string
	// Value is what is required, as "2 GB RAM".
	Value string
}

type rawGame struct {
	Description string `json:"description"`
	Embedded    struct {
		Product struct {
			Title string `json:"title"`
			// GlobalReleaseDate is ISO 8601 with a colon in the offset.
			GlobalReleaseDate string `json:"globalReleaseDate"`
		} `json:"product"`
		Developers  []rawNamed `json:"developers"`
		Publisher   rawNamed   `json:"publisher"`
		Tags        []rawNamed `json:"tags"`
		Features    []rawNamed `json:"features"`
		Screenshots []struct {
			Links struct {
				Self rawHref `json:"self"`
			} `json:"_links"`
		} `json:"screenshots"`
		SupportedOperatingSystems []struct {
			OperatingSystem    rawNamed `json:"operatingSystem"`
			SystemRequirements []struct {
				Type         string `json:"type"`
				Requirements []struct {
					ID          string `json:"id"`
					Name        string `json:"name"`
					Description string `json:"description"`
				} `json:"requirements"`
			} `json:"systemRequirements"`
		} `json:"supportedOperatingSystems"`
	} `json:"_embedded"`
	Links struct {
		GalaxyBackgroundImage rawHref `json:"galaxyBackgroundImage"`
		BackgroundImage       rawHref `json:"backgroundImage"`
		BoxArtImage           rawHref `json:"boxArtImage"`
	} `json:"_links"`
}

type rawNamed struct {
	Name string `json:"name"`
}

type rawHref struct {
	Href string `json:"href"`
}

func (raw *rawGame) product(id int64) Product {
	e := &raw.Embedded
	p := Product{
		ID:          id,
		Title:       e.Product.Title,
		Description: PlainText(raw.Description),
		Developers:  names(e.Developers),
		Publisher:   e.Publisher.Name,
		Genres:      names(e.Tags),
		Features:    names(e.Features),
		BackgroundImage: cmp.Or(
			httpsURL(raw.Links.GalaxyBackgroundImage.Href),
			httpsURL(raw.Links.BackgroundImage.Href),
		),
		BoxArtImage: httpsURL(raw.Links.BoxArtImage.Href),
	}
	if t, err := time.Parse(time.RFC3339, e.Product.GlobalReleaseDate); err == nil {
		p.ReleasedAt = t
	}
	for _, s := range e.Screenshots {
		// The app fetches screenshots, so only https templates on GOG's terms are kept.
		if href := s.Links.Self.Href; strings.Contains(href, "{formatter}") &&
			httpsURL(href) != "" {
			p.Screenshots = append(p.Screenshots, Screenshot{Template: href})
		}
	}
	for _, os := range e.SupportedOperatingSystems {
		if os.OperatingSystem.Name == "" {
			continue
		}
		reqs := SystemRequirements{OS: os.OperatingSystem.Name}
		for _, set := range os.SystemRequirements {
			if set.Type == "" {
				continue
			}
			rs := RequirementSet{Type: set.Type}
			for _, item := range set.Requirements {
				if item.Description == "" {
					continue
				}
				name := strings.TrimSuffix(strings.TrimSpace(cmp.Or(item.Name, item.ID)), ":")
				rs.Items = append(
					rs.Items,
					Requirement{ID: item.ID, Name: name, Value: PlainText(item.Description)},
				)
			}
			if len(rs.Items) > 0 {
				reqs.Sets = append(reqs.Sets, rs)
			}
		}
		slices.SortStableFunc(reqs.Sets, func(a, b RequirementSet) int {
			return cmp.Compare(rank(a.Type), rank(b.Type))
		})
		p.Requirements = append(p.Requirements, reqs)
	}
	return p
}

func rank(setType string) int {
	if setType == "minimum" {
		return 0
	}
	return 1
}

func names(named []rawNamed) []string {
	var out []string
	for _, n := range named {
		if name := strings.TrimSpace(n.Name); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// httpsURL returns href if it is an absolute https address, and "" otherwise.
func httpsURL(href string) string {
	u, err := url.Parse(strings.ReplaceAll(href, "{formatter}", "x"))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return href
}
