// Package gameplay is a client of gameplay.gog.com: achievements, stats and play sessions.
//
// Client is the signed-in user's view, signed with Galaxy's token: it reads progress and reports
// play time. GalaxyClient is a game's view, signed with the game's own token: it unlocks
// achievements and updates stats.
//
// The host is undocumented; shapes come from community clients and live answers.
package gameplay

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
)

// maxPages bounds the walk by page_token, should the tokens never end.
const maxPages = 20

// Client is the user's view of gameplay.gog.com.
type Client struct {
	http *http.Client
}

// New returns a client that sends its requests through c, which signs them.
func New(c *http.Client) *Client { return &Client{http: c} }

// Achievement is one achievement of a game, with the user's unlock state.
type Achievement struct {
	Key              string
	Name             string
	Description      string
	ImageURLUnlocked string
	ImageURLLocked   string
	// Visible is false for a secret achievement still locked: check it before showing a name.
	Visible bool
	// UnlockedAt is zero until unlocked, or if its date cannot be read.
	UnlockedAt time.Time
	// Rarity is the share of GOG's players who have it, in percent (0.4 is 0.4%).
	Rarity float64
	// RarityLevel is GOG's band for Rarity: Common, Uncommon, Rare, Epic or Legendary.
	RarityLevel string
}

// Unlocked reports whether the user has the achievement.
func (a Achievement) Unlocked() bool { return !a.UnlockedAt.IsZero() }

// Achievements are every achievement of a game, with the user's unlock state.
type Achievements struct {
	// Total is the count GOG reports, whatever the pages walked held.
	Total int
	Items []Achievement
}

// Unlocked returns the achievements the user has, the latest first.
func (a Achievements) Unlocked() []Achievement {
	var out []Achievement
	for _, item := range a.Items {
		if item.Unlocked() {
			out = append(out, item)
		}
	}
	slices.SortStableFunc(
		out,
		func(x, y Achievement) int { return y.UnlockedAt.Compare(x.UnlockedAt) },
	)
	return out
}

// Sorted returns the unlocked achievements, latest first, then the locked ones by name.
func (a Achievements) Sorted() []Achievement {
	out := slices.Clone(a.Items)
	slices.SortStableFunc(out, func(x, y Achievement) int {
		if x.Unlocked() != y.Unlocked() {
			if x.Unlocked() {
				return -1
			}
			return 1
		}
		return cmp.Or(y.UnlockedAt.Compare(x.UnlockedAt), strings.Compare(x.Name, y.Name))
	})
	return out
}

// Achievements returns a product's achievements and the user's unlocks, at most maxPages pages.
func (c *Client) Achievements(ctx context.Context, productID, userID int64) (Achievements, error) {
	var out Achievements
	token := ""
	for range maxPages {
		u := fmt.Sprintf("%s/clients/%d/users/%d/achievements", gog.GameplayHost, productID, userID)
		if token != "" {
			u += "?page_token=" + url.QueryEscape(token)
		}
		var page struct {
			TotalCount int    `json:"total_count"`
			PageToken  string `json:"page_token"`
			Items      []struct {
				AchievementKey         string  `json:"achievement_key"`
				Name                   string  `json:"name"`
				Description            string  `json:"description"`
				ImageURLUnlocked       string  `json:"image_url_unlocked"`
				ImageURLLocked         string  `json:"image_url_locked"`
				Visible                bool    `json:"visible"`
				DateUnlocked           string  `json:"date_unlocked"`
				Rarity                 float64 `json:"rarity"`
				RarityLevelDescription string  `json:"rarity_level_description"`
			} `json:"items"`
		}
		data, err := gog.GetJSON(ctx, c.http, u)
		if err != nil {
			return Achievements{}, err
		}
		if err := json.Unmarshal(data, &page); err != nil {
			return Achievements{}, fmt.Errorf("gameplay: reading the achievements: %w", err)
		}
		out.Total = page.TotalCount
		for _, item := range page.Items {
			unlocked, _ := gog.ParseTime(item.DateUnlocked)
			out.Items = append(out.Items, Achievement{
				Key:              item.AchievementKey,
				Name:             unescape(item.Name),
				Description:      unescape(item.Description),
				ImageURLUnlocked: item.ImageURLUnlocked,
				ImageURLLocked:   item.ImageURLLocked,
				Visible:          item.Visible,
				UnlockedAt:       unlocked,
				Rarity:           item.Rarity,
				RarityLevel:      item.RarityLevelDescription,
			})
		}
		// The last page can still have a token ("0"), so reaching the total ends the walk too.
		if page.PageToken == "" || len(out.Items) >= out.Total {
			break
		}
		token = page.PageToken
	}
	return out, nil
}

// unescape removes the backslashes some games leave before quotes, as in "Learned a job\'s skill."
func unescape(s string) string {
	return strings.NewReplacer(`\'`, `'`, `\"`, `"`).Replace(s)
}

// Playtime returns the user's play time of a product in minutes, and false when the answer has no
// total in a known shape.
//
// It is under games/: clients/{id} takes a Galaxy client id, not a product's.
func (c *Client) Playtime(ctx context.Context, productID, userID int64) (int, bool, error) {
	var raw struct {
		TimeSum  *int `json:"time_sum"`
		Sessions []struct {
			Time int `json:"time"`
		} `json:"sessions"`
	}
	data, err := gog.GetJSON(ctx, c.http, sessionsURL(productID, userID))
	if err != nil {
		return 0, false, err
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return 0, false, fmt.Errorf("gameplay: reading the play time: %w", err)
	}
	if raw.TimeSum != nil {
		return *raw.TimeSum, true, nil
	}
	if len(raw.Sessions) > 0 {
		total := 0
		for _, s := range raw.Sessions {
			total += s.Time
		}
		return total, true, nil
	}
	return 0, false, nil
}

// PostSession adds a play session to the user's time played. GOG counts whole minutes.
func (c *Client) PostSession(
	ctx context.Context,
	productID, userID int64,
	startedAt time.Time,
	minutes int,
) error {
	body, err := json.Marshal(
		map[string]int64{"session_date": startedAt.Unix(), "time": int64(minutes)},
	)
	if err != nil {
		return fmt.Errorf("gameplay: %w", err)
	}
	return post(ctx, c.http, sessionsURL(productID, userID), "", body)
}

func sessionsURL(productID, userID int64) string {
	return fmt.Sprintf("%s/games/%d/users/%d/sessions", gog.GameplayHost, productID, userID)
}
