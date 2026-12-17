package library

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/atomicfile"
)

// LocalState is what GOG does not keep: favourites, games hidden or shown here, which platform's
// version to install, and when each was last started from Goggles.
//
// Changes are written at once. One that cannot be still holds for this run.
type LocalState struct {
	path string

	mu     sync.Mutex
	stored *localState
}

type localState struct {
	Favorites  []int64             `json:"favorites"`
	LastPlayed map[int64]time.Time `json:"lastPlayed"`
	// Hidden holds only choices that differ from GOG's: true hides, false shows.
	Hidden map[int64]bool `json:"hidden"`
	// Platforms holds only choices that differ from the default: "windows" or "linux".
	Platforms map[int64]string `json:"platforms,omitempty"`
}

// NewLocalState returns the state kept at path, read when first needed.
func NewLocalState(path string) *LocalState { return &LocalState{path: path} }

// Favorite reports whether id is a favourite.
func (s *LocalState) Favorite(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.load().Favorites, id)
}

// Favorites returns every favourite, in no order.
func (s *LocalState) Favorites() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.load().Favorites)
}

// SetFavorite marks or unmarks id as a favourite.
func (s *LocalState) SetFavorite(id int64, favorite bool) error {
	return s.update(func(st *localState) {
		st.Favorites = slices.DeleteFunc(st.Favorites, func(f int64) bool { return f == id })
		if favorite {
			st.Favorites = append(st.Favorites, id)
		}
	})
}

// LastPlayed returns when id was last started from Goggles, and false if never.
func (s *LocalState) LastPlayed(id int64) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.load().LastPlayed[id]
	return t, ok
}

// AllLastPlayed returns every game started from Goggles and when, for sorting a library.
func (s *LocalState) AllLastPlayed() map[int64]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.load().LastPlayed)
}

// RecordPlayed records that id was started now.
func (s *LocalState) RecordPlayed(id int64) error {
	return s.update(func(st *localState) { st.LastPlayed[id] = time.Now().UTC() })
}

// Hidden reports whether id is hidden: the user's choice here, else GOG's. Choices stay local, as
// GOG's endpoint is undocumented.
func (s *LocalState) Hidden(id int64, hiddenOnGOG bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if hidden, ok := s.load().Hidden[id]; ok {
		return hidden
	}
	return hiddenOnGOG
}

// HiddenOverrides returns every choice made here, for filtering a library.
func (s *LocalState) HiddenOverrides() map[int64]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.load().Hidden)
}

// SetHidden hides or shows id. Agreeing with GOG forgets the choice, so GOG's is followed again.
func (s *LocalState) SetHidden(id int64, hidden, hiddenOnGOG bool) error {
	return s.update(func(st *localState) {
		if hidden == hiddenOnGOG {
			delete(st.Hidden, id)
		} else {
			st.Hidden[id] = hidden
		}
	})
}

// Platform returns the platform whose version of id the user chose to install, "" for the default.
func (s *LocalState) Platform(id int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load().Platforms[id]
}

// SetPlatform chooses which platform's version of id to install; "" goes back to the default.
func (s *LocalState) SetPlatform(id int64, platform string) error {
	return s.update(func(st *localState) {
		if platform == "" {
			delete(st.Platforms, id)
		} else {
			st.Platforms[id] = platform
		}
	})
}

func (s *LocalState) update(change func(*localState)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.load()
	change(st)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("library: %w", err)
	}
	return atomicfile.Write(s.path, data)
}

func (s *LocalState) load() *localState {
	if s.stored == nil {
		s.stored = &localState{}
		// A missing or corrupt file is a fresh start.
		if data, err := os.ReadFile(s.path); err == nil {
			_ = json.Unmarshal(data, s.stored)
		}
		if s.stored.LastPlayed == nil {
			s.stored.LastPlayed = map[int64]time.Time{}
		}
		if s.stored.Hidden == nil {
			s.stored.Hidden = map[int64]bool{}
		}
		if s.stored.Platforms == nil {
			s.stored.Platforms = map[int64]string{}
		}
	}
	return s.stored
}
