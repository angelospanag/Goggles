package cloudstorage_test

import (
	"slices"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog/cloudstorage"
	"github.com/angelospanag/goggles/internal/gog/cloudstorage/cloudstoragetest"
)

const (
	userID   = "48485266454929432"
	clientID = "52472569771423029"
)

var modified = time.Date(2026, 12, 5, 9, 35, 18, 7_000_000, time.UTC)

func TestAnUploadIsStoredGzippedWithItsHashAndModificationTime(t *testing.T) {
	var cloud cloudstoragetest.Storage
	tr := cloud.Transport()
	hash, err := cloudstorage.New(tr.Client()).
		Upload(t.Context(), userID, clientID, "saves/SaveGame.dat", []byte("lap times"), modified, "game-token")
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := cloud.Objects()["saves/SaveGame.dat"]
	if !ok || stored.Hash != hash ||
		string(cloudstoragetest.Inflate(stored.Stored)) != "lap times" ||
		stored.LocalLastModified != "2026-12-05T09:35:18.007000+00:00" {
		t.Errorf("stored %+v", stored)
	}
	if tr.URLs()[0] != "https://cloudstorage.gog.com/v1/"+userID+"/"+clientID+"/saves/SaveGame.dat" ||
		tr.Authorizations()[0] != "Bearer game-token" {
		t.Errorf("request %q %q", tr.URLs(), tr.Authorizations())
	}
}

func TestADownloadIsInflatedWithTheUploadersModificationTime(t *testing.T) {
	var cloud cloudstoragetest.Storage
	hash := cloud.Seed("saves/SaveGame.dat", []byte("lap times"), modified)
	got, err := cloudstorage.New(cloud.Transport().Client()).
		Download(t.Context(), userID, clientID, "saves/SaveGame.dat", "game-token")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Data) != "lap times" || !got.LocalLastModified.Equal(modified) ||
		got.Hash != hash {
		t.Errorf("content %+v", got)
	}
}

func TestTheListingReadsTheCapturedShape(t *testing.T) {
	var cloud cloudstoragetest.Storage
	hash := cloud.Seed("saves/SaveGame.dat", []byte{1, 2, 3}, modified)
	files, err := cloudstorage.New(cloud.Transport().Client()).
		List(t.Context(), userID, clientID, "game-token")
	if err != nil || len(files) != 1 {
		t.Fatalf("files %+v, %v", files, err)
	}
	if files[0].Name != "saves/SaveGame.dat" || files[0].Hash != hash ||
		!files[0].Uploaded.Equal(time.Date(2026, 12, 5, 10, 34, 47, 305640000, time.UTC)) {
		t.Errorf("file %+v", files[0])
	}
}

func TestNamesWithSpacesAreEscapedSegmentBySegment(t *testing.T) {
	var cloud cloudstoragetest.Storage
	tr := cloud.Transport()
	if _, err := cloudstorage.New(tr.Client()).
		Upload(t.Context(), userID, clientID, "saves/Slot 1/save.dat", []byte{1}, modified, "t"); err != nil {
		t.Fatal(err)
	}
	if got := tr.Requests()[0].URL.EscapedPath(); got != "/v1/"+userID+"/"+clientID+"/saves/Slot%201/save.dat" {
		t.Errorf("path %s", got)
	}
}

func TestANameThatLeavesTheContainerIsRefused(t *testing.T) {
	for _, name := range []string{"saves/../../other/save.dat", "saves//save.dat"} {
		var cloud cloudstoragetest.Storage
		tr := cloud.Transport()
		if _, err := cloudstorage.New(tr.Client()).
			Download(t.Context(), userID, clientID, name, "t"); err == nil ||
			tr.Calls() != 0 {
			t.Errorf("%s: %v after %d calls", name, err, tr.Calls())
		}
	}
}

func TestAnIDThatIsNotANumberNeverReachesTheURL(t *testing.T) {
	var cloud cloudstoragetest.Storage
	tr := cloud.Transport()
	if _, err := cloudstorage.New(tr.Client()).
		List(t.Context(), "../admin", clientID, "t"); err == nil ||
		len(cloud.Calls()) != 0 {
		t.Errorf("err %v, calls %v", err, slices.Collect(slices.Values(cloud.Calls())))
	}
}
