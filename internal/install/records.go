package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/angelospanag/goggles/internal/atomicfile"
)

// Unfinished records installs and updates that have not completed.
//
// Files are sized up front and the marker arrives early, so an interrupted download looks
// installed. Mark before the first byte, and Clear once everything is done, removals included.
type Unfinished struct {
	path string
	mu   sync.Mutex
}

// NewUnfinished returns the record kept at path.
func NewUnfinished(path string) *Unfinished { return &Unfinished{path: path} }

// Mark records that the install of productID at dir has started.
func (u *Unfinished) Mark(productID int64, dir string) error {
	return u.update(func(m map[int64]string) { m[productID] = clean(dir) })
}

// Clear records that productID's install has completed.
func (u *Unfinished) Clear(productID int64) error {
	return u.update(func(m map[int64]string) { delete(m, productID) })
}

// Has reports whether the install of productID at dir started and never completed.
func (u *Unfinished) Has(productID int64, dir string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	p, ok := u.load()[productID]
	return ok && p == clean(dir)
}

func (u *Unfinished) update(change func(map[int64]string)) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	m := u.load()
	change(m)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("install: %w", err)
	}
	return atomicfile.Write(u.path, data)
}

func (u *Unfinished) load() map[int64]string {
	data, err := os.ReadFile(u.path)
	if err != nil {
		return map[int64]string{}
	}
	var m map[int64]string
	if err := json.Unmarshal(data, &m); err != nil || m == nil {
		return map[int64]string{}
	}
	return m
}

func clean(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return filepath.Clean(dir)
}

// Queued is a download waiting, paused or running, as it is kept across restarts.
type Queued struct {
	ProductID int64  `json:"productId"`
	Title     string `json:"title"`
	// OS is the platform of the build: windows, osx or linux.
	OS string `json:"os"`
	// BuildID is the exact build, so a restart resumes what was started.
	BuildID string `json:"buildId"`
	Path    string `json:"installPath"`
	// RemoveAfter are the files an update drops, deleted once it completes.
	RemoveAfter []string `json:"removeAfter,omitempty"`
	// Paused is set when the user paused it, rather than it waiting its turn.
	Paused bool `json:"isPaused,omitempty"`
}

// Queue is the download queue, in order, kept in a file.
type Queue struct {
	Path string
}

// Load returns the queue, first to download first; empty if it cannot be read.
func (q Queue) Load() []Queued {
	data, err := os.ReadFile(q.Path)
	if err != nil {
		return nil
	}
	var queue []Queued
	if err := json.Unmarshal(data, &queue); err != nil {
		return nil
	}
	return queue
}

// Save replaces the stored queue.
func (q Queue) Save(queue []Queued) error {
	data, err := json.MarshalIndent(queue, "", "  ")
	if err != nil {
		return fmt.Errorf("install: %w", err)
	}
	return atomicfile.Write(q.Path, data)
}
