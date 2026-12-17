package session

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/gogtest"
)

func newSession(t *testing.T, tr *gogtest.Transport) *Session {
	t.Helper()
	s, err := New(Options{
		Dir:    t.TempDir(),
		Tokens: auth.NewMemoryStore(&auth.Tokens{AccessToken: "ours", RefreshToken: "r"}),
		Wrap:   func(http.RoundTripper) http.RoundTripper { return tr },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOnlyGOGsOwnAccountHostsGetOurToken(t *testing.T) {
	tr := gogtest.Answer(http.StatusOK, `{}`)
	s := newSession(t, tr)
	// Fresh tokens: the transport signs without refreshing first.
	_ = s.Tokens.Save(
		auth.Tokens{AccessToken: "ours", RefreshToken: "r", ExpiresAt: time.Now().Add(time.Hour)},
	)
	ctx := t.Context()
	_, _ = s.Account.UserData(ctx)
	_, _ = s.Catalog.Product(ctx, 1, "en-US")
	_, _ = s.RemoteConfig.CloudSaves(ctx, "1", "osx")
	for i, r := range tr.Requests() {
		signed := r.Header.Get("Authorization") != ""
		if want := r.URL.Host == "embed.gog.com"; signed != want {
			t.Errorf("request %d to %s signed: %v", i, r.URL.Host, signed)
		}
		if ua := r.Header.Get("User-Agent"); ua != gog.UserAgent {
			t.Errorf("request %d named itself %q", i, ua)
		}
	}
	if len(tr.Requests()) != 3 {
		t.Errorf("%d requests", len(tr.Requests()))
	}
}

func TestWhereRecordsLiveInTheDataDirectory(t *testing.T) {
	s := newSession(t, gogtest.Answer(http.StatusOK, `{}`))
	for got, want := range map[string]string{
		s.LibraryCache.Path: "library.json",
		s.Queue.Path:        "downloads.json",
		s.Setup.SupportRoot: "support",
		s.Saves.Root:        "saves",
		s.Galaxy.LedgerRoot: "gameplay",
		s.Galaxy.LogPath:    filepath.Join("logs", "galaxy.log"),
		s.WinePrefix:        "WinePrefix",
		s.LogPath("x.log"):  filepath.Join("logs", "x.log"),
	} {
		if got != filepath.Join(s.Dir, want) {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
