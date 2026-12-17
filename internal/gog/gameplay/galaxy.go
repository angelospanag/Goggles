package gameplay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
)

// GalaxyClient is gameplay.gog.com as a game uses it: by its client id, and signed with its own
// token, which is what GOG accepts writes from. Shapes follow Comet.
//
// Its http.Client must not sign requests with auth.Transport, which would use Galaxy's token.
type GalaxyClient struct {
	http *http.Client
}

// NewGalaxy returns a client that sends its requests through c.
func NewGalaxy(c *http.Client) *GalaxyClient { return &GalaxyClient{http: c} }

// GalaxyAchievement is an achievement as a game sees it, by the numeric id it unlocks with.
type GalaxyAchievement struct {
	ID                     uint64
	Key                    string
	Name                   string
	Description            string
	ImageURLLocked         string
	ImageURLUnlocked       string
	VisibleWhileLocked     bool
	UnlockedAt             time.Time
	Rarity                 float32
	RarityLevelDescription string
	RarityLevelSlug        string
}

// GalaxyAchievements are all a game's achievements, and the achievements_mode passed on to its SDK.
type GalaxyAchievements struct {
	Mode  string
	Items []GalaxyAchievement
}

// StatType is how a stat is kept. Average-rate stats are floats on the wire.
type StatType int

// Stat types.
const (
	StatInt StatType = iota
	StatFloat
	StatAverageRate
)

// UnmarshalText implements encoding.TextUnmarshaler. A type Goggles does not know is an int.
func (t *StatType) UnmarshalText(text []byte) error {
	switch strings.ToLower(string(text)) {
	case "float":
		*t = StatFloat
	case "avgrate":
		*t = StatAverageRate
	default:
		*t = StatInt
	}
	return nil
}

// Stat is a counter a game keeps on GOG. Values are float64 whatever the type, which holds an int
// stat exactly.
type Stat struct {
	ID            uint64
	Key           string
	Type          StatType
	Value         float64
	DefaultValue  *float64
	MinValue      *float64
	MaxValue      *float64
	MaxChange     *float64
	Window        *float64
	IncrementOnly bool
}

// Achievements returns a game's achievements and the user's unlock state.
func (c *GalaxyClient) Achievements(
	ctx context.Context,
	clientID string,
	userID uint64,
	token string,
) (GalaxyAchievements, error) {
	var out GalaxyAchievements
	pageToken := ""
	for range maxPages {
		u := galaxyURL(clientID, userID, "achievements")
		if pageToken != "" {
			u += "?page_token=" + url.QueryEscape(pageToken)
		}
		var page struct {
			TotalCount       int    `json:"total_count"`
			PageToken        string `json:"page_token"`
			AchievementsMode string `json:"achievements_mode"`
			Items            []struct {
				AchievementID          string  `json:"achievement_id"`
				AchievementKey         string  `json:"achievement_key"`
				Name                   string  `json:"name"`
				Description            string  `json:"description"`
				ImageURLLocked         string  `json:"image_url_locked"`
				ImageURLUnlocked       string  `json:"image_url_unlocked"`
				Visible                bool    `json:"visible"`
				DateUnlocked           string  `json:"date_unlocked"`
				Rarity                 float32 `json:"rarity"`
				RarityLevelDescription string  `json:"rarity_level_description"`
				RarityLevelSlug        string  `json:"rarity_level_slug"`
			} `json:"items"`
		}
		data, err := c.get(ctx, u, token)
		if err != nil {
			return GalaxyAchievements{}, err
		}
		if err := json.Unmarshal(data, &page); err != nil {
			return GalaxyAchievements{}, fmt.Errorf("gameplay: reading the achievements: %w", err)
		}
		if page.AchievementsMode != "" {
			out.Mode = page.AchievementsMode
		}
		for _, item := range page.Items {
			id, err := parseID(item.AchievementID, "achievement_id")
			if err != nil {
				return GalaxyAchievements{}, err
			}
			unlocked, _ := gog.ParseTime(item.DateUnlocked)
			out.Items = append(out.Items, GalaxyAchievement{
				ID:                     id,
				Key:                    item.AchievementKey,
				Name:                   item.Name,
				Description:            item.Description,
				ImageURLLocked:         item.ImageURLLocked,
				ImageURLUnlocked:       item.ImageURLUnlocked,
				VisibleWhileLocked:     item.Visible,
				UnlockedAt:             unlocked,
				Rarity:                 item.Rarity,
				RarityLevelDescription: item.RarityLevelDescription,
				RarityLevelSlug:        item.RarityLevelSlug,
			})
		}
		// As with Client: page_token can be a sentinel on the last page.
		if page.PageToken == "" || len(out.Items) >= page.TotalCount {
			break
		}
		pageToken = page.PageToken
	}
	return out, nil
}

// Stats returns a game's stats.
func (c *GalaxyClient) Stats(
	ctx context.Context,
	clientID string,
	userID uint64,
	token string,
) ([]Stat, error) {
	var page struct {
		Items []struct {
			StatID        string   `json:"stat_id"`
			StatKey       string   `json:"stat_key"`
			Type          StatType `json:"type"`
			Value         float64  `json:"value"`
			DefaultValue  *float64 `json:"default_value"`
			MinValue      *float64 `json:"min_value"`
			MaxValue      *float64 `json:"max_value"`
			MaxChange     *float64 `json:"max_change"`
			Window        *float64 `json:"window"`
			IncrementOnly bool     `json:"increment_only"`
		} `json:"items"`
	}
	data, err := c.get(ctx, galaxyURL(clientID, userID, "stats"), token)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, fmt.Errorf("gameplay: reading the stats: %w", err)
	}
	stats := make([]Stat, 0, len(page.Items))
	for _, item := range page.Items {
		id, err := parseID(item.StatID, "stat_id")
		if err != nil {
			return nil, err
		}
		stats = append(stats, Stat{
			ID: id, Key: item.StatKey, Type: item.Type, Value: item.Value,
			DefaultValue: item.DefaultValue, MinValue: item.MinValue, MaxValue: item.MaxValue,
			MaxChange: item.MaxChange, Window: item.Window, IncrementOnly: item.IncrementOnly,
		})
	}
	return stats, nil
}

// SetAchievement records an unlock at unlockedAt, or clears one when it is zero.
func (c *GalaxyClient) SetAchievement(
	ctx context.Context,
	clientID string,
	userID, achievementID uint64,
	unlockedAt time.Time,
	token string,
) error {
	// The offset has a colon, as Comet sends it; GOG's own answers leave it out.
	unlock := map[string]*string{"date_unlocked": nil}
	if !unlockedAt.IsZero() {
		date := unlockedAt.UTC().Format("2006-01-02T15:04:05-07:00")
		unlock["date_unlocked"] = &date
	}
	body, err := json.Marshal(unlock)
	if err != nil {
		return fmt.Errorf("gameplay: %w", err)
	}
	return post(
		ctx,
		c.http,
		galaxyURL(clientID, userID, fmt.Sprintf("achievements/%d", achievementID)),
		token,
		body,
	)
}

// UpdateStat sends a stat's value.
func (c *GalaxyClient) UpdateStat(
	ctx context.Context,
	clientID string,
	userID uint64,
	stat Stat,
	token string,
) error {
	var (
		body []byte
		err  error
	)
	if stat.Type == StatInt {
		body, err = json.Marshal(map[string]int32{"value": int32(stat.Value)})
	} else {
		// The SDK's own width: as a float64, a game's 0.1 would be sent as 0.10000000149011612.
		body, err = json.Marshal(map[string]float32{"value": float32(stat.Value)})
	}
	if err != nil {
		return fmt.Errorf("gameplay: %w", err)
	}
	return post(
		ctx,
		c.http,
		galaxyURL(clientID, userID, fmt.Sprintf("stats/%d", stat.ID)),
		token,
		body,
	)
}

func galaxyURL(clientID string, userID uint64, rest string) string {
	return fmt.Sprintf(
		"%s/clients/%s/users/%d/%s",
		gog.GameplayHost,
		url.PathEscape(clientID),
		userID,
		rest,
	)
}

// get is gog.GetJSON signed with the game's token.
func (c *GalaxyClient) get(ctx context.Context, u, token string) ([]byte, error) {
	resp, err := gog.Get(
		ctx,
		c.http,
		u,
		http.Header{"Authorization": {"Bearer " + token}, "Accept": {"application/json"}},
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("gameplay: %w", err)
	}
	return data, nil
}

// post sends body, which is JSON. An empty token leaves signing to the client's transport.
func post(ctx context.Context, client *http.Client, u, token string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("gameplay: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("gameplay: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := gog.CheckResponse(resp); err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// parseID reads a 64-bit id, which this host sends as a string so it survives JavaScript.
func parseID(value, field string) (uint64, error) {
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf(
			"gameplay: gameplay.gog.com sent %s %q, which is not a number",
			field,
			value,
		)
	}
	return id, nil
}
