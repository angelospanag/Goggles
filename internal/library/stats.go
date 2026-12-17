package library

import (
	"context"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/gog/gameplay"
)

const (
	maxStatsFetches = 6
	statsTTL        = 10 * time.Minute
)

// Stats are a game's achievements and play time for one user. Either half can be missing.
type Stats struct {
	HasAchievements      bool
	AchievementsUnlocked int
	AchievementsTotal    int
	// Unlocked is the latest first: an activity feed.
	Unlocked []gameplay.Achievement
	// All is unlocked first, the latest first, then locked by name.
	All []gameplay.Achievement

	HasPlaytime     bool
	PlaytimeMinutes int
}

// StatsCache fetches Stats a few at a time and keeps them in memory for ten minutes.
type StatsCache struct {
	client  *gameplay.Client
	fetches chan struct{}

	mu sync.Mutex
	// By user too: the cache outlives sign-out.
	entries map[statsKey]statsEntry
}

type statsKey struct{ product, user int64 }

type statsEntry struct {
	stats     Stats
	fetchedAt time.Time
}

// NewStatsCache returns a cache that fetches through c.
func NewStatsCache(c *gameplay.Client) *StatsCache {
	return &StatsCache{
		client:  c,
		fetches: make(chan struct{}, maxStatsFetches),
		entries: map[statsKey]statsEntry{},
	}
}

// Get returns a game's stats for a user. It never fails: what could not be fetched is missing.
func (c *StatsCache) Get(ctx context.Context, productID, userID int64) Stats {
	key := statsKey{productID, userID}
	if s, ok := c.fresh(key); ok {
		return s
	}
	select {
	case c.fetches <- struct{}{}:
	case <-ctx.Done():
		return Stats{}
	}
	defer func() { <-c.fetches }()
	// Another caller may have fetched it while this one waited.
	if s, ok := c.fresh(key); ok {
		return s
	}

	var (
		stats           Stats
		achievements    gameplay.Achievements
		achErr, playErr error
		minutes         int
		hasPlaytime     bool
		wg              sync.WaitGroup
	)
	wg.Go(func() { achievements, achErr = c.client.Achievements(ctx, productID, userID) })
	wg.Go(func() { minutes, hasPlaytime, playErr = c.client.Playtime(ctx, productID, userID) })
	wg.Wait()

	if achErr == nil {
		unlocked := achievements.Unlocked()
		stats.HasAchievements = achievements.Total > 0
		stats.AchievementsTotal = achievements.Total
		stats.AchievementsUnlocked = len(unlocked)
		stats.Unlocked = unlocked
		stats.All = achievements.Sorted()
	}
	if playErr == nil && hasPlaytime {
		stats.HasPlaytime, stats.PlaytimeMinutes = true, minutes
	}
	// When both failed, remember nothing, so the next ask tries again.
	if achErr == nil || playErr == nil {
		c.mu.Lock()
		c.entries[key] = statsEntry{stats, time.Now()}
		c.mu.Unlock()
	}
	return stats
}

// Invalidate forgets a game's stats. Call it when the game exits.
func (c *StatsCache) Invalidate(productID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		if key.product == productID {
			delete(c.entries, key)
		}
	}
}

func (c *StatsCache) fresh(key statsKey) (Stats, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.fetchedAt) > statsTTL {
		return Stats{}, false
	}
	return e.stats, true
}
