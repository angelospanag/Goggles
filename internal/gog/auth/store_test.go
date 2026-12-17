package auth

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

var someTokens = Tokens{
	AccessToken:  "access-1",
	RefreshToken: "refresh-1",
	ExpiresAt:    time.Date(2026, 8, 12, 11, 0, 0, 0, time.UTC),
	UserID:       "48485266454929432",
	SessionID:    "session-1",
}

func TestFileStoreRoundTrips(t *testing.T) {
	s := NewFileStore(filepath.Join(t.TempDir(), "tokens.json"))
	if err := s.Save(someTokens); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil || got != someTokens {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestFileStoreWithNothingSaved(t *testing.T) {
	s := NewFileStore(filepath.Join(t.TempDir(), "tokens.json"))
	if _, err := s.Load(); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("err %v", err)
	}
}

func TestFileStoreMakesMissingDirectories(t *testing.T) {
	s := NewFileStore(filepath.Join(t.TempDir(), "nested", "deeper", "tokens.json"))
	if err := s.Save(someTokens); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path()); err != nil {
		t.Error(err)
	}
}

func TestFileStoreOverwritesAndLeavesNoTemporaryFile(t *testing.T) {
	s := NewFileStore(filepath.Join(t.TempDir(), "tokens.json"))
	_ = s.Save(someTokens)
	replacement := someTokens
	replacement.AccessToken = "access-2"
	if err := s.Save(replacement); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load(); got != replacement {
		t.Errorf("got %+v", got)
	}
	if _, err := os.Stat(s.Path() + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary file: %v", err)
	}
}

func TestFileStoreReadsACorruptFileAsSignedOut(t *testing.T) {
	s := NewFileStore(filepath.Join(t.TempDir(), "tokens.json"))
	if err := os.WriteFile(s.Path(), []byte("{ this is not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("err %v", err)
	}
}

func TestFileStoreClearsSafelyWhenEmpty(t *testing.T) {
	s := NewFileStore(filepath.Join(t.TempDir(), "tokens.json"))
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	_ = s.Save(someTokens)
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("err %v", err)
	}
}

func TestFileStoreWritesForItsOwnerAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	s := NewFileStore(filepath.Join(t.TempDir(), "tokens.json"))
	_ = s.Save(someTokens)
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode().Perm(), err)
	}
}
