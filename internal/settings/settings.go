// Package settings holds the user's choices from the Settings screen, such as the library folder,
// theme and units. Store keeps them in a file the desktop app and the CLI share, and Units formats
// sizes and speeds.
package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/angelospanag/goggles/internal/atomicfile"
)

// Units say how sizes and speeds are written.
type Units string

const (
	// Binary counts in powers of 1024 (MiB, GiB), as disks and the download engine do.
	Binary Units = "binary"
	// Decimal counts in powers of 1000 (MB, GB), as GOG's store and macOS's Finder do.
	Decimal Units = "decimal"
)

// Theme is light, dark, or whatever the system uses.
type Theme string

// The themes.
const (
	System Theme = "system"
	Dark   Theme = "dark"
	Light  Theme = "light"
)

// Settings are the user's choices. A file that leaves one out reads as its default.
type Settings struct {
	// LibraryRoot is where games are installed; "" means DefaultLibraryRoot.
	LibraryRoot string `json:"libraryRoot,omitempty"`
	SizeUnits   Units  `json:"sizeUnits"`
	Theme       Theme  `json:"theme"`
	// SnapshotsToKeep is how many save snapshots each game keeps, the oldest going first.
	SnapshotsToKeep int `json:"saveSnapshotsToKeep"`
}

// Defaults returns the settings of someone who never changed any.
func Defaults() Settings {
	return Settings{SizeUnits: Binary, Theme: System, SnapshotsToKeep: 10}
}

// Library returns the library root in effect: the chosen one, or the default.
func (s Settings) Library() string {
	if strings.TrimSpace(s.LibraryRoot) == "" {
		return DefaultLibraryRoot()
	}
	return s.LibraryRoot
}

// DefaultLibraryRoot is ~/Games/Goggles.
func DefaultLibraryRoot() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Games", "Goggles")
}

// Store keeps Settings in a file.
type Store struct {
	path string

	mu     sync.Mutex
	cached *Settings
}

// NewStore returns the store kept at path.
func NewStore(path string) *Store { return &Store{path: path} }

// Load returns the stored settings, or the defaults if they cannot be read.
func (s *Store) Load() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached == nil {
		settings := Defaults()
		data, err := os.ReadFile(s.path)
		if err == nil {
			err = json.Unmarshal(data, &settings)
		}
		if err != nil {
			settings = Defaults()
		}
		s.cached = &settings
	}
	return *s.cached
}

// Save stores settings, with the snapshot count kept between 1 and 100. They apply for this run
// even if the file cannot be written.
func (s *Store) Save(settings Settings) (Settings, error) {
	settings.SnapshotsToKeep = min(max(settings.SnapshotsToKeep, 1), 100)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cached = &settings
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return settings, fmt.Errorf("settings: %w", err)
	}
	return settings, atomicfile.Write(s.path, data)
}
