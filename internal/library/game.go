// Package library is the games a user owns, as Goggles shows them.
//
// Sync fetches them from GOG, and Cache keeps the last sync on disk. LocalState holds what GOG does
// not: favourites, hidden games and last-played times. BoxArt finds covers, and StatsCache
// achievement and play-time summaries.
package library

import (
	"runtime"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/gog/account"
)

// Platforms is a set of platforms a product ships builds for.
type Platforms uint8

// The platforms.
const (
	Windows Platforms = 1 << iota
	Mac
	Linux
)

// String names the platforms, as "Windows/Mac"; "" when there are none.
func (p Platforms) String() string {
	var names []string
	for _, n := range []struct {
		p    Platforms
		name string
	}{{Windows, "Windows"}, {Mac, "Mac"}, {Linux, "Linux"}} {
		if p.Has(n.p) {
			names = append(names, n.name)
		}
	}
	return strings.Join(names, "/")
}

// Has reports whether p includes every platform in q.
func (p Platforms) Has(q Platforms) bool { return p&q == q && q != 0 }

// CurrentPlatform returns the platform Goggles is running on, 0 if GOG ships nothing for it.
func CurrentPlatform() Platforms {
	switch runtime.GOOS {
	case "windows":
		return Windows
	case "darwin":
		return Mac
	case "linux":
		return Linux
	}
	return 0
}

// Game is a game in the user's library, free of the account API's wire shape.
type Game struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Slug  string `json:"slug,omitempty"`
	// ImageBase lacks an extension: append a size, such as _product_tile_256.jpg. Empty if there is
	// none.
	ImageBase  string    `json:"imageBase,omitempty"`
	Category   string    `json:"category,omitempty"`
	ReleasedAt time.Time `json:"releasedAt,omitzero"`
	Platforms  Platforms `json:"platforms"`
	DLCCount   int       `json:"dlcCount,omitempty"`
	// Hidden is GOG's flag; LocalState can override it.
	Hidden        bool `json:"hidden,omitempty"`
	GalaxyReady   bool `json:"galaxyReady,omitempty"`
	InDevelopment bool `json:"inDevelopment,omitempty"`
	// TagIDs are the ids of the user's tags applied to the game.
	TagIDs []string `json:"tagIds,omitempty"`
	// CommunityRating is GOG's community average in whole stars, 0 to 5; 0 means none.
	CommunityRating int `json:"communityRating,omitempty"`
}

// RunsHere reports whether the game has a build for the platform Goggles is running on.
func (g Game) RunsHere() bool { return g.Platforms.Has(CurrentPlatform()) }

func gameFrom(p account.Product) Game {
	g := Game{
		ID:              p.ID,
		Title:           p.Title,
		Slug:            p.Slug,
		ImageBase:       absoluteImage(p.Image),
		Category:        p.Category,
		DLCCount:        p.DLCCount,
		Hidden:          p.IsHidden,
		GalaxyReady:     p.IsGalaxyCompatible,
		InDevelopment:   p.IsInDevelopment,
		TagIDs:          p.Tags,
		CommunityRating: p.Rating,
	}
	if p.ReleaseDate != nil {
		g.ReleasedAt, _ = p.ReleaseDate.Time()
	}
	if p.WorksOn.Windows {
		g.Platforms |= Windows
	}
	if p.WorksOn.Mac {
		g.Platforms |= Mac
	}
	if p.WorksOn.Linux {
		g.Platforms |= Linux
	}
	return g
}

// absoluteImage makes GOG's protocol-relative image URLs usable as they are.
func absoluteImage(image string) string {
	image = strings.TrimSpace(image)
	switch {
	case strings.HasPrefix(image, "//"):
		return "https:" + image
	case strings.HasPrefix(image, "https://"), strings.HasPrefix(image, "http://"):
		return image
	}
	return ""
}
