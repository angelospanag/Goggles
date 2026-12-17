package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/angelospanag/goggles/internal/atomicfile"
)

// MaxAge is how long a cached library is trusted on its checksum alone, which tracks what is owned
// and not every field.
const MaxAge = 24 * time.Hour

// cacheFormat is bumped when the stored shape changes: an old file is ignored, not misread.
const cacheFormat = 2

// Cache is the last library sync, so the library shows as soon as the app opens. An unreadable or
// other account's file reads as nothing cached. Deleted on sign-out.
type Cache struct {
	Path string
}

// Cached is what a Cache keeps.
type Cached struct {
	Version     int       `json:"version"`
	UserID      string    `json:"userId"`
	Checksum    string    `json:"checksum,omitempty"`
	AccountName string    `json:"accountName,omitempty"`
	SavedAt     time.Time `json:"savedAt"`
	Games       []Game    `json:"games"`
}

// TrustedChecksum returns the checksum to give Sync, or "" once the cache is too old to trust.
func (c Cached) TrustedChecksum() string {
	if time.Since(c.SavedAt) < MaxAge {
		return c.Checksum
	}
	return ""
}

// Load returns userID's cached library, and false if there is none to trust.
func (c Cache) Load(userID string) (Cached, bool) {
	data, err := os.ReadFile(c.Path)
	if err != nil {
		return Cached{}, false
	}
	var cached Cached
	if err := json.Unmarshal(data, &cached); err != nil || cached.Version != cacheFormat ||
		cached.UserID != userID {
		return Cached{}, false
	}
	return cached, true
}

// Save stores a sync for userID, unless it found nothing changed.
func (c Cache) Save(userID string, s Synced) error {
	if !s.Changed {
		return nil
	}
	data, err := json.MarshalIndent(Cached{
		Version:     cacheFormat,
		UserID:      userID,
		Checksum:    s.Checksum,
		AccountName: s.AccountName,
		SavedAt:     time.Now(),
		Games:       s.Games,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("library: %w", err)
	}
	return atomicfile.Write(c.Path, data)
}

// Clear deletes the cache; there being none is not an error.
func (c Cache) Clear() error {
	if err := os.Remove(c.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
