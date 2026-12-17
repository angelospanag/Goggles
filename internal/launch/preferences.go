package launch

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sync"

	"github.com/angelospanag/goggles/internal/atomicfile"
)

// Preferences remembers which runner each Windows game uses, and the default for the rest.
type Preferences struct {
	path string
	mu   sync.Mutex
}

type storedPreferences struct {
	Default string           `json:"default,omitempty"`
	Games   map[int64]string `json:"games"`
}

// NewPreferences returns the preferences kept at path.
func NewPreferences(path string) *Preferences { return &Preferences{path: path} }

// Choose returns the runner to preselect: the game's own, else the default, else the first
// available.
func (p *Preferences) Choose(productID int64, available []Runner) Runner {
	stored := p.read()
	if r := match(stored.Games[productID], available); r != nil {
		return r
	}
	if r := match(stored.Default, available); r != nil {
		return r
	}
	if len(available) > 0 {
		return available[0]
	}
	return nil
}

// Remember records r for productID, and as the default for new games.
func (p *Preferences) Remember(productID int64, r Runner) error {
	return p.update(func(s *storedPreferences) {
		s.Games[productID] = r.ID()
		s.Default = r.ID()
	})
}

// Default returns the default runner among available, nil if none was set or it is gone.
func (p *Preferences) Default(
	available []Runner,
) Runner {
	return match(p.read().Default, available)
}

// SetDefault sets the default, leaving each game's own choice alone.
func (p *Preferences) SetDefault(r Runner) error {
	return p.update(func(s *storedPreferences) { s.Default = r.ID() })
}

func match(id string, available []Runner) Runner {
	if id == "" {
		return nil
	}
	if i := slices.IndexFunc(available, func(r Runner) bool { return r.ID() == id }); i >= 0 {
		return available[i]
	}
	return nil
}

func (p *Preferences) update(change func(*storedPreferences)) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.read()
	change(&s)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	return atomicfile.Write(p.path, data)
}

// read returns what is stored, or nothing if it cannot be read.
func (p *Preferences) read() storedPreferences {
	var s storedPreferences
	data, err := os.ReadFile(p.path)
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil {
		s = storedPreferences{}
	}
	if s.Games == nil {
		s.Games = map[int64]string{}
	}
	return s
}
