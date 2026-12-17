package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// A Store keeps the signed-in user's credentials. Implementations are safe for concurrent use.
type Store interface {
	// Load returns the stored credentials, or ErrNotSignedIn.
	Load() (Tokens, error)
	Save(Tokens) error
	Clear() error
}

// FileStore keeps credentials as plaintext JSON, in a file only its owner can read.
type FileStore struct {
	path string
	mu   sync.Mutex
}

// NewFileStore returns a store that keeps credentials at path.
func NewFileStore(path string) *FileStore { return &FileStore{path: path} }

// Path returns the file the store keeps credentials in.
func (s *FileStore) Path() string { return s.path }

// Load implements Store. A corrupt file reads as signed out: the user can sign in again.
func (s *FileStore) Load() (Tokens, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return Tokens{}, ErrNotSignedIn
	}
	if err != nil {
		return Tokens{}, fmt.Errorf("auth: %w", err)
	}
	var t Tokens
	if json.Unmarshal(data, &t) != nil || t.AccessToken == "" {
		return Tokens{}, ErrNotSignedIn
	}
	return t, nil
}

// Save implements Store, atomically.
func (s *FileStore) Save(t Tokens) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.Marshal(t) // storing the tokens is this function's job
	if err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	return nil
}

// Clear implements Store. Clearing what is not there is not an error.
func (s *FileStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("auth: %w", err)
	}
	return nil
}

// MemoryStore keeps credentials in memory, for tests and short-lived tools.
type MemoryStore struct {
	mu     sync.Mutex
	tokens *Tokens
}

// NewMemoryStore returns a store holding initial, or nothing if initial is nil.
func NewMemoryStore(initial *Tokens) *MemoryStore { return &MemoryStore{tokens: initial} }

// Load implements Store.
func (s *MemoryStore) Load() (Tokens, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tokens == nil {
		return Tokens{}, ErrNotSignedIn
	}
	return *s.tokens, nil
}

// Save implements Store.
func (s *MemoryStore) Save(t Tokens) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens = &t
	return nil
}

// Clear implements Store.
func (s *MemoryStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens = nil
	return nil
}
