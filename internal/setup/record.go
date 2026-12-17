package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/angelospanag/goggles/internal/atomicfile"
)

// Records remembers which builds' scripts have been applied, per game and environment, in
// {dir}/{productId}.json. Without it, setup only runs again.
type Records struct {
	dir string
	mu  sync.Mutex
}

// NewRecords returns the records kept in dir.
func NewRecords(dir string) *Records { return &Records{dir: dir} }

// State is one environment's last setup of a game.
type State struct {
	// BuildID is the build whose script was applied in full; "" after a failure, to retry.
	BuildID  string `json:"buildId,omitempty"`
	Language string `json:"language"`
	// DoneOnce holds {productId}:{entry name} of every OnlyOnce entry done.
	DoneOnce []string `json:"doneOnce"`
}

// Get returns the last setup of productID in env, false if there has been none.
func (r *Records) Get(productID int64, env string) (State, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.load(productID)[env]
	return s, ok
}

// Put records the setup of productID in env.
func (r *Records) Put(productID int64, env string, s State) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	states := r.load(productID)
	states[env] = s
	data, err := json.MarshalIndent(states, "", "  ")
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	return atomicfile.Write(r.path(productID), data)
}

// Forget forgets productID in every environment, for uninstall.
func (r *Records) Forget(productID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := os.Remove(r.path(productID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (r *Records) load(productID int64) map[string]State {
	data, err := os.ReadFile(r.path(productID))
	if err != nil {
		return map[string]State{}
	}
	var states map[string]State
	if json.Unmarshal(data, &states) != nil || states == nil {
		return map[string]State{}
	}
	return states
}

func (r *Records) path(productID int64) string {
	return filepath.Join(r.dir, strconv.FormatInt(productID, 10)+".json")
}
