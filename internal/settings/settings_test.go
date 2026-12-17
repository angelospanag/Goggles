package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func path(t *testing.T) string { return filepath.Join(t.TempDir(), "nested", "settings.json") }

func write(t *testing.T, p, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAMissingOrBrokenFileReadsAsTheDefaults(t *testing.T) {
	p := path(t)
	if got := NewStore(p).Load(); got != Defaults() || got.Library() != DefaultLibraryRoot() {
		t.Errorf("missing: %+v", got)
	}
	write(t, p, "{ not json")
	if got := NewStore(p).Load(); got != Defaults() {
		t.Errorf("broken: %+v", got)
	}
}

func TestChoicesSurviveARestart(t *testing.T) {
	p := path(t)
	if _, err := NewStore(
		p,
	).Save(Settings{LibraryRoot: "/Volumes/Games", SizeUnits: Decimal, Theme: Dark, SnapshotsToKeep: 4}); err != nil {
		t.Fatal(err)
	}
	got := NewStore(p).Load()
	if got.Library() != "/Volumes/Games" || got.SizeUnits != Decimal || got.Theme != Dark ||
		got.SnapshotsToKeep != 4 {
		t.Errorf("reloaded %+v", got)
	}
}

func TestSettingsAFileLeavesOutKeepTheirDefaults(t *testing.T) {
	p := path(t)
	write(t, p, `{"theme": "light"}`)
	got := NewStore(p).Load()
	if got.Theme != Light || got.SnapshotsToKeep != 10 || got.SizeUnits != Binary {
		t.Errorf("got %+v", got)
	}
}

func TestTheSnapshotCountStaysInBounds(t *testing.T) {
	s := NewStore(path(t))
	for in, want := range map[int]int{0: 1, 5000: 100, 7: 7} {
		got, err := s.Save(Settings{SnapshotsToKeep: in})
		if err != nil || got.SnapshotsToKeep != want || s.Load().SnapshotsToKeep != want {
			t.Errorf("%d became %d, %v", in, got.SnapshotsToKeep, err)
		}
	}
}

func TestABlankLibraryRootMeansTheDefault(t *testing.T) {
	if got := (Settings{LibraryRoot: "  "}).Library(); got != DefaultLibraryRoot() {
		t.Errorf("got %q", got)
	}
}
