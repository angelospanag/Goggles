package library

import (
	"path/filepath"
	"testing"

	"github.com/angelospanag/goggles/internal/gog/catalog"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

func TestACoverIsLookedUpOnceAndRememberedAcrossLaunches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boxart.json")
	tr := gogtest.Answer(
		200,
		`{"_links":{"boxArtImage":{"href":"https://images.gog-statics.com/cover.jpg"}}}`,
	)
	index := NewBoxArt(catalog.New(tr.Client()), path)
	for range 2 {
		if got := index.Get(t.Context(), 7); got != "https://images.gog-statics.com/cover.jpg" {
			t.Fatalf("cover %q", got)
		}
	}
	reopened := NewBoxArt(catalog.New(tr.Client()), path)
	if got, ok := reopened.Known(7); !ok || got != "https://images.gog-statics.com/cover.jpg" {
		t.Errorf("known %q, %v", got, ok)
	}
	if tr.Calls() != 1 {
		t.Errorf("%d lookups", tr.Calls())
	}
}

func TestAGameWithoutBoxArtIsRememberedAsHavingNone(t *testing.T) {
	for _, tr := range []*gogtest.Transport{gogtest.Answer(200, `{"_links":{}}`), gogtest.Answer(404, `{}`)} {
		index := NewBoxArt(catalog.New(tr.Client()), filepath.Join(t.TempDir(), "boxart.json"))
		if got := index.Get(t.Context(), 7); got != "" {
			t.Errorf("cover %q", got)
		}
		if got, ok := index.Known(7); !ok || got != "" {
			t.Errorf("known %q, %v", got, ok)
		}
	}
}

func TestAFailedLookupIsNotRemembered(t *testing.T) {
	index := NewBoxArt(
		catalog.New(gogtest.Answer(500, "oops").Client()),
		filepath.Join(t.TempDir(), "boxart.json"),
	)
	if got := index.Get(t.Context(), 7); got != "" {
		t.Errorf("cover %q", got)
	}
	if _, ok := index.Known(7); ok {
		t.Error("a failure was remembered")
	}
}
