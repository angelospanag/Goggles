package galaxy

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/angelospanag/goggles/internal/atomicfile"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
)

// ledgerFormat is bumped when the stored shape changes: an old file is ignored, not misread.
const ledgerFormat = 1

// ledger is one game's achievements and stats for one user: what GOG last reported, plus what the
// game has changed since and GOG has not been told. It is kept on disk, so an offline unlock is
// sent later.
//
// A clear is sent as an unlock with no date. Not safe for concurrent use; Service serialises
// access.
type ledger struct {
	// path is "" for a game whose client id cannot name a file.
	path string
	// mode is GOG's achievements_mode, passed through to the game.
	mode string
	// Whether GOG has ever answered for them: an empty list then means none, not unknown.
	hasAchievements, hasStats bool
	achievements              []gameplay.GalaxyAchievement
	stats                     []gameplay.Stat
	pendingAchievements       map[uint64]bool
	pendingStats              map[uint64]bool
}

// loadLedger reads a ledger, or starts an empty one. The client id comes from the game, so one that
// is not all digits never becomes a path: its ledger stays in memory.
func loadLedger(root string, userID uint64, clientID string) *ledger {
	l := &ledger{pendingAchievements: map[uint64]bool{}, pendingStats: map[uint64]bool{}}
	if !digits(clientID) {
		return l
	}
	l.path = filepath.Join(root, strconv.FormatUint(userID, 10), clientID+".json")
	data, err := os.ReadFile(l.path)
	if err != nil {
		return l
	}
	var s storedLedger
	if json.Unmarshal(data, &s) != nil || s.Version != ledgerFormat {
		return l
	}
	l.mode, l.hasAchievements, l.hasStats = s.AchievementsMode, s.HasAchievements, s.HasStats
	for _, a := range s.Achievements {
		l.achievements = append(l.achievements, a.achievement())
	}
	for _, st := range s.Stats {
		l.stats = append(l.stats, st.stat())
	}
	for _, id := range s.PendingAchievements {
		l.pendingAchievements[id] = true
	}
	for _, id := range s.PendingStats {
		l.pendingStats[id] = true
	}
	return l
}

func digits(s string) bool {
	return s != "" &&
		!slices.ContainsFunc([]byte(s), func(c byte) bool { return c < '0' || c > '9' })
}

// save writes the ledger, replacing the old file only once the new one is complete.
func (l *ledger) save() error {
	if l.path == "" {
		return nil
	}
	s := storedLedger{
		Version:             ledgerFormat,
		AchievementsMode:    l.mode,
		HasAchievements:     l.hasAchievements,
		HasStats:            l.hasStats,
		Achievements:        make([]storedAchievement, 0, len(l.achievements)),
		Stats:               make([]storedStat, 0, len(l.stats)),
		PendingAchievements: sortedKeys(l.pendingAchievements),
		PendingStats:        sortedKeys(l.pendingStats),
	}
	for _, a := range l.achievements {
		s.Achievements = append(s.Achievements, storeAchievement(a))
	}
	for _, st := range l.stats {
		s.Stats = append(s.Stats, storeStat(st))
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("galaxy: %w", err)
	}
	return atomicfile.Write(l.path, data)
}

func sortedKeys(m map[uint64]bool) []uint64 {
	keys := make([]uint64, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (l *ledger) pending() bool { return len(l.pendingAchievements) > 0 || len(l.pendingStats) > 0 }

// replaceAchievements takes GOG's list as the truth, except for changes it has not been sent.
func (l *ledger) replaceAchievements(online gameplay.GalaxyAchievements) {
	local := map[uint64]gameplay.GalaxyAchievement{}
	for _, a := range l.achievements {
		local[a.ID] = a
	}
	l.achievements = l.achievements[:0]
	listed := map[uint64]bool{}
	for _, a := range online.Items {
		if mine, ok := local[a.ID]; ok && l.pendingAchievements[a.ID] {
			a.UnlockedAt = mine.UnlockedAt
		}
		l.achievements = append(l.achievements, a)
		listed[a.ID] = true
	}
	// A pending change to an achievement GOG no longer lists can never be sent.
	for id := range l.pendingAchievements {
		if !listed[id] {
			delete(l.pendingAchievements, id)
		}
	}
	l.mode, l.hasAchievements = online.Mode, true
}

// replaceStats is replaceAchievements for stats: pending values survive.
func (l *ledger) replaceStats(online []gameplay.Stat) {
	local := map[uint64]gameplay.Stat{}
	for _, st := range l.stats {
		local[st.ID] = st
	}
	l.stats = l.stats[:0]
	listed := map[uint64]bool{}
	for _, st := range online {
		if mine, ok := local[st.ID]; ok && l.pendingStats[st.ID] {
			st.Value = mine.Value
		}
		l.stats = append(l.stats, st)
		listed[st.ID] = true
	}
	for id := range l.pendingStats {
		if !listed[id] {
			delete(l.pendingStats, id)
		}
	}
	l.hasStats = true
}

// unlock records an unlock, and reports false if it already was, keeping the original date. An id
// not seen yet is recorded too: a game can unlock before asking for the list.
func (l *ledger) unlock(id uint64, at time.Time) bool {
	i := slices.IndexFunc(
		l.achievements,
		func(a gameplay.GalaxyAchievement) bool { return a.ID == id },
	)
	switch {
	case i < 0:
		l.achievements = append(l.achievements, gameplay.GalaxyAchievement{ID: id, UnlockedAt: at})
	case !l.achievements[i].UnlockedAt.IsZero():
		return false
	default:
		l.achievements[i].UnlockedAt = at
	}
	l.pendingAchievements[id] = true
	return true
}

// clear takes an unlock back, and reports false if there was nothing to clear.
func (l *ledger) clear(id uint64) bool {
	i := slices.IndexFunc(
		l.achievements,
		func(a gameplay.GalaxyAchievement) bool { return a.ID == id },
	)
	if i < 0 || l.achievements[i].UnlockedAt.IsZero() {
		return false
	}
	l.achievements[i].UnlockedAt = time.Time{}
	l.pendingAchievements[id] = true
	return true
}

// updateStat sets a stat, and reports false if nothing changed. NaN and infinities are refused.
func (l *ledger) updateStat(id uint64, t gameplay.StatType, value float64) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return false
	}
	i := slices.IndexFunc(l.stats, func(st gameplay.Stat) bool { return st.ID == id })
	switch {
	case i < 0:
		l.stats = append(l.stats, gameplay.Stat{ID: id, Type: t, Value: value})
	case l.stats[i].Value == value:
		return false
	default:
		l.stats[i].Value = value
	}
	l.pendingStats[id] = true
	return true
}

// changes returns the achievements and stats GOG has not been told about yet.
func (l *ledger) changes() ([]gameplay.GalaxyAchievement, []gameplay.Stat) {
	var achievements []gameplay.GalaxyAchievement
	for _, a := range l.achievements {
		if l.pendingAchievements[a.ID] {
			achievements = append(achievements, a)
		}
	}
	var stats []gameplay.Stat
	for _, st := range l.stats {
		if l.pendingStats[st.ID] {
			stats = append(stats, st)
		}
	}
	return achievements, stats
}

// markSent clears what was sent from pending, unless the game has changed it again meanwhile.
func (l *ledger) markSent(achievements []gameplay.GalaxyAchievement, stats []gameplay.Stat) {
	for _, sent := range achievements {
		i := slices.IndexFunc(
			l.achievements,
			func(a gameplay.GalaxyAchievement) bool { return a.ID == sent.ID },
		)
		if i >= 0 && l.achievements[i].UnlockedAt.Equal(sent.UnlockedAt) {
			delete(l.pendingAchievements, sent.ID)
		}
	}
	for _, sent := range stats {
		i := slices.IndexFunc(l.stats, func(st gameplay.Stat) bool { return st.ID == sent.ID })
		if i >= 0 && l.stats[i].Value == sent.Value {
			delete(l.pendingStats, sent.ID)
		}
	}
}

// storedLedger is the file: a stat's type is a number, and no unlock is null.
type storedLedger struct {
	Version             int                 `json:"version"`
	AchievementsMode    string              `json:"achievementsMode"`
	HasAchievements     bool                `json:"hasAchievements"`
	HasStats            bool                `json:"hasStats"`
	Achievements        []storedAchievement `json:"achievements"`
	Stats               []storedStat        `json:"stats"`
	PendingAchievements []uint64            `json:"pendingAchievements"`
	PendingStats        []uint64            `json:"pendingStats"`
}

type storedAchievement struct {
	ID                     uint64     `json:"id"`
	Key                    string     `json:"key"`
	Name                   string     `json:"name"`
	Description            string     `json:"description"`
	ImageURLLocked         string     `json:"imageUrlLocked"`
	ImageURLUnlocked       string     `json:"imageUrlUnlocked"`
	VisibleWhileLocked     bool       `json:"visibleWhileLocked"`
	UnlockedAt             *time.Time `json:"unlockedAt"`
	Rarity                 float32    `json:"rarity"`
	RarityLevelDescription string     `json:"rarityLevelDescription"`
	RarityLevelSlug        string     `json:"rarityLevelSlug"`
}

func storeAchievement(a gameplay.GalaxyAchievement) storedAchievement {
	s := storedAchievement{
		ID: a.ID, Key: a.Key, Name: a.Name, Description: a.Description,
		ImageURLLocked: a.ImageURLLocked, ImageURLUnlocked: a.ImageURLUnlocked,
		VisibleWhileLocked: a.VisibleWhileLocked, Rarity: a.Rarity,
		RarityLevelDescription: a.RarityLevelDescription, RarityLevelSlug: a.RarityLevelSlug,
	}
	if !a.UnlockedAt.IsZero() {
		s.UnlockedAt = &a.UnlockedAt
	}
	return s
}

func (s storedAchievement) achievement() gameplay.GalaxyAchievement {
	a := gameplay.GalaxyAchievement{
		ID: s.ID, Key: s.Key, Name: s.Name, Description: s.Description,
		ImageURLLocked: s.ImageURLLocked, ImageURLUnlocked: s.ImageURLUnlocked,
		VisibleWhileLocked: s.VisibleWhileLocked, Rarity: s.Rarity,
		RarityLevelDescription: s.RarityLevelDescription, RarityLevelSlug: s.RarityLevelSlug,
	}
	if s.UnlockedAt != nil {
		a.UnlockedAt = *s.UnlockedAt
	}
	return a
}

type storedStat struct {
	ID            uint64   `json:"id"`
	Key           string   `json:"key"`
	Type          int      `json:"type"` // 0 int, 1 float, 2 average rate
	Value         float64  `json:"value"`
	DefaultValue  *float64 `json:"defaultValue"`
	MinValue      *float64 `json:"minValue"`
	MaxValue      *float64 `json:"maxValue"`
	MaxChange     *float64 `json:"maxChange"`
	Window        *float64 `json:"window"`
	IncrementOnly bool     `json:"incrementOnly"`
}

func storeStat(st gameplay.Stat) storedStat {
	return storedStat{
		ID: st.ID, Key: st.Key, Type: int(st.Type), Value: st.Value,
		DefaultValue: st.DefaultValue, MinValue: st.MinValue, MaxValue: st.MaxValue,
		MaxChange: st.MaxChange, Window: st.Window, IncrementOnly: st.IncrementOnly,
	}
}

func (s storedStat) stat() gameplay.Stat {
	return gameplay.Stat{
		ID: s.ID, Key: s.Key, Type: gameplay.StatType(s.Type), Value: s.Value,
		DefaultValue: s.DefaultValue, MinValue: s.MinValue, MaxValue: s.MaxValue,
		MaxChange: s.MaxChange, Window: s.Window, IncrementOnly: s.IncrementOnly,
	}
}
