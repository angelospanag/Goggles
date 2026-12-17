package library

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func statePath(t *testing.T) string { return filepath.Join(t.TempDir(), "nested", "games.json") }

func TestFavouritesSurviveARestart(t *testing.T) {
	path := statePath(t)
	s := NewLocalState(path)
	for _, step := range []struct {
		id  int64
		fav bool
	}{{1, true}, {2, true}, {1, false}} {
		if err := s.SetFavorite(step.id, step.fav); err != nil {
			t.Fatal(err)
		}
	}
	reopened := NewLocalState(path)
	if reopened.Favorite(1) || !reopened.Favorite(2) ||
		!slices.Equal(reopened.Favorites(), []int64{2}) {
		t.Errorf("favourites %v", reopened.Favorites())
	}
}

func TestLastPlayedIsRecordedAndReadBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := statePath(t)
		s := NewLocalState(path)
		if err := s.RecordPlayed(7); err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		time.Sleep(time.Hour)
		if err := s.RecordPlayed(9); err != nil {
			t.Fatal(err)
		}

		reopened := NewLocalState(path)
		if at, ok := reopened.LastPlayed(7); !ok || !at.Equal(started) {
			t.Errorf("7 played at %v, %v", at, ok)
		}
		if _, ok := reopened.LastPlayed(8); ok {
			t.Error("8 was never played")
		}
		all := reopened.AllLastPlayed()
		if len(all) != 2 || !all[9].After(all[7]) {
			t.Errorf("all %v", all)
		}
	})
}

func TestACorruptStateFileIsAFreshStart(t *testing.T) {
	path := statePath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewLocalState(path)
	if s.Favorite(1) {
		t.Error("favourite from nowhere")
	}
	if err := s.SetFavorite(1, true); err != nil {
		t.Fatal(err)
	}
	if !NewLocalState(path).Favorite(1) {
		t.Error("not saved over the corrupt file")
	}
}

func TestGamesFollowGOGUntilHiddenOrShownHere(t *testing.T) {
	path := statePath(t)
	s := NewLocalState(path)
	if s.Hidden(1, false) || !s.Hidden(2, true) {
		t.Error("not following GOG")
	}
	if err := s.SetHidden(1, true, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHidden(2, false, true); err != nil {
		t.Fatal(err)
	}
	reopened := NewLocalState(path)
	if !reopened.Hidden(1, false) || reopened.Hidden(2, true) {
		t.Error("choices lost")
	}
}

func TestAgreeingWithGOGForgetsTheChoice(t *testing.T) {
	s := NewLocalState(statePath(t))
	if err := s.SetHidden(1, true, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHidden(1, false, false); err != nil {
		t.Fatal(err)
	}
	if len(s.HiddenOverrides()) != 0 {
		t.Errorf("overrides %v", s.HiddenOverrides())
	}
	// So a game later hidden on GOG's website is hidden here too.
	if !s.Hidden(1, true) {
		t.Error("GOG's flag ignored")
	}
}

func TestThePlatformChosen(t *testing.T) {
	path := statePath(t)
	s := NewLocalState(path)
	if got := s.Platform(1); got != "" {
		t.Errorf("chose %q by itself", got)
	}
	if err := s.SetPlatform(1, "windows"); err != nil {
		t.Fatal(err)
	}
	if got := NewLocalState(path).Platform(1); got != "windows" {
		t.Errorf("remembered %q", got)
	}
	if err := s.SetPlatform(1, ""); err != nil {
		t.Fatal(err)
	}
	if got := NewLocalState(path).Platform(1); got != "" {
		t.Errorf("still %q", got)
	}
}
