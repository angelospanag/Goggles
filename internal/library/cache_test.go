package library

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func synced() Synced {
	return Synced{
		Changed:     true,
		Checksum:    "abc123",
		AccountName: "angelos",
		Games: []Game{
			{
				ID:              1136126792,
				Title:           "Absolute Drift",
				ImageBase:       "https://images.gog-statics.com/abc",
				ReleasedAt:      time.Date(2016, 7, 21, 0, 0, 0, 0, time.UTC),
				Platforms:       Windows | Mac,
				TagIDs:          []string{"12"},
				CommunityRating: 4,
			},
			{ID: 2075976504, Title: "A.D. 2044"},
		},
	}
}

func TestASavedLibraryLoadsBackForTheSameAccountOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := Cache{Path: filepath.Join(t.TempDir(), "library.json")}
		if err := cache.Save("42", synced()); err != nil {
			t.Fatal(err)
		}
		got, ok := cache.Load("42")
		if !ok || got.Checksum != "abc123" || got.AccountName != "angelos" ||
			!got.SavedAt.Equal(time.Now()) ||
			!reflect.DeepEqual(got.Games, synced().Games) {
			t.Errorf("loaded %+v, %v", got, ok)
		}
		if _, ok := cache.Load("43"); ok {
			t.Error("another account's library came back")
		}
	})
}

func TestAMissingCorruptOrForeignFileReadsAsNothing(t *testing.T) {
	for _, contents := range []string{"", "not json at all", `{"version":999,"userId":"42","games":[]}`, `{"userId":"42","games":[]}`} {
		cache := Cache{Path: filepath.Join(t.TempDir(), "library.json")}
		if contents != "" {
			if err := os.WriteFile(cache.Path, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, ok := cache.Load("42"); ok {
			t.Errorf("%q loaded", contents)
		}
	}
}

func TestAnUnchangedSyncLeavesTheFileAlone(t *testing.T) {
	cache := Cache{Path: filepath.Join(t.TempDir(), "library.json")}
	if err := cache.Save("42", Synced{Checksum: "abc123"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache.Path); !os.IsNotExist(err) {
		t.Errorf("wrote a file: %v", err)
	}
}

func TestTheChecksumIsTrustedOnlyWhileTheCacheIsYoung(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := Cache{Path: filepath.Join(t.TempDir(), "library.json")}
		if err := cache.Save("42", synced()); err != nil {
			t.Fatal(err)
		}
		got, _ := cache.Load("42")
		time.Sleep(MaxAge - time.Minute)
		if got.TrustedChecksum() != "abc123" {
			t.Error("young cache not trusted")
		}
		time.Sleep(time.Minute)
		if got.TrustedChecksum() != "" {
			t.Error("old cache trusted")
		}
	})
}

func TestClearingRemovesTheFileAndToleratesThereBeingNone(t *testing.T) {
	cache := Cache{Path: filepath.Join(t.TempDir(), "library.json")}
	if err := cache.Save("42", synced()); err != nil {
		t.Fatal(err)
	}
	if err := cache.Clear(); err != nil {
		t.Fatal(err)
	}
	if err := cache.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Load("42"); ok {
		t.Error("still loads")
	}
}
