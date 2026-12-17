package desktop

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/library"
	"github.com/angelospanag/goggles/internal/manifest"
	"github.com/angelospanag/goggles/internal/session"
	"github.com/angelospanag/goggles/internal/settings"
	"github.com/egoist/mygo/ui"
)

// offline answers every request as a computer without a network would.
type offline struct{}

func (offline) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("network is unreachable")
}

// appTest is the app in a window of its own, over a data folder of its own, offline.
type appTest struct {
	*ui.Tester
	t        *testing.T
	a        *App
	s        *session.Session
	opened   []string
	revealed []string
}

// newAppTest shows the app, signed out if tokens is nil, with cached as the last run's library.
func newAppTest(t *testing.T, tokens *auth.Tokens, cached ...library.Game) *appTest {
	t.Helper()
	dir := t.TempDir()
	s, err := session.New(session.Options{
		Dir:    dir,
		Tokens: auth.NewMemoryStore(tokens),
		Wrap:   func(http.RoundTripper) http.RoundTripper { return offline{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	// Never the games on the computer running the test.
	prefs := settings.Defaults()
	prefs.LibraryRoot = filepath.Join(dir, "Games")
	if _, err := s.Settings.Save(prefs); err != nil {
		t.Fatal(err)
	}
	if tokens != nil && len(cached) > 0 {
		if err := s.LibraryCache.Save(tokens.UserID, library.Synced{
			Changed: true, Checksum: "c", AccountName: "tester", Games: cached,
		}); err != nil {
			t.Fatal(err)
		}
	}
	at := &appTest{t: t, s: s}
	at.a = New(s, nil, "test")
	at.a.goos = "darwin" // whatever runs the test
	at.a.open = func(path string) error { at.opened = append(at.opened, path); return nil }
	at.a.reveal = func(path string) { at.revealed = append(at.revealed, path) }
	at.Tester = ui.NewTester(at.a.View, 1280, 820)
	t.Cleanup(func() {
		at.a.Close()
		_ = s.Close()
		at.Close()
	})
	return at
}

// eventually runs frames, which run what goroutines posted, until cond holds.
func (at *appTest) eventually(what string, cond func() bool) {
	at.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			at.t.Fatalf("never %s; showing %q", what, at.Texts())
		}
		at.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	at.Frame()
}

func (at *appTest) click(label string) {
	at.t.Helper()
	if err := at.Click(label); err != nil {
		at.t.Fatalf("click %q: %v; showing %q", label, err, at.Texts())
	}
}

func (at *appTest) checkTracked() {
	at.t.Helper()
	if u := at.Untracked(); len(u) > 0 {
		at.t.Errorf("signals read once, outside bindings, at %v", u)
	}
}

func signedIn() *auth.Tokens {
	return &auth.Tokens{
		AccessToken: "access", RefreshToken: "refresh", UserID: "42",
		ExpiresAt: time.Now().Add(time.Hour),
	}
}

func TestSignInByPasting(t *testing.T) {
	at := newAppTest(t, nil)
	if !at.HasText("Sign in to GOG") {
		t.Fatalf("not the sign-in page: %q", at.Texts())
	}

	at.click("Open GOG sign-in")
	if opened := at.OpenedURLs(); len(opened) != 1 ||
		!strings.HasPrefix(opened[0], "https://auth.gog.com/") {
		t.Errorf("opened %v", opened)
	}

	at.click("Paste and sign in") // with nothing on the clipboard
	if !at.HasText("Paste the address you were redirected to after signing in.") {
		t.Errorf("empty paste: %q", at.Texts())
	}

	at.SetClipboard("https://embed.gog.com/on_login_success?origin=client&code=abc")
	at.click("Paste and sign in")
	at.eventually("said GOG is unreachable", func() bool {
		return slicesContainsPrefix(at.Texts(), "Could not reach GOG")
	})
	at.checkTracked()
}

func slicesContainsPrefix(texts []string, prefix string) bool {
	for _, s := range texts {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func TestOfflineTheLibraryShowsWhatWasCached(t *testing.T) {
	at := newAppTest(
		t,
		signedIn(),
		library.Game{
			ID:        1,
			Title:     "Alpha Centauri",
			Platforms: library.Windows,
			Category:  "Strategy",
		},
		library.Game{
			ID: 2, Title: "Beneath a Steel Sky", Platforms: library.Windows | library.Mac,
			Category: "Adventure",
		},
	)
	at.eventually(
		"showed the cached library",
		func() bool { return at.HasText("Beneath a Steel Sky") },
	)
	at.eventually(
		"said the sync failed",
		func() bool { return at.HasText("network is unreachable") },
	)
	if !at.HasText("2 games") {
		t.Errorf("status: %q", at.Texts())
	}

	// Search narrows the grid.
	if err := at.Focus("Search"); err != nil {
		t.Fatal(err)
	}
	at.Type("steel")
	at.Frame()
	if at.HasText("Alpha Centauri") || !at.HasText("Beneath a Steel Sky") {
		t.Errorf("searching for steel shows %q", at.Texts())
	}

	// A game's page opens over the library, and Back returns to it.
	at.click("Beneath a Steel Sky")
	at.eventually("opened the game page", func() bool { return at.HasText("Install") })
	if !at.HasText("Back to library") && !at.HasText("←") {
		t.Errorf("no way back: %q", at.Texts())
	}
	at.click("Info")
	if !at.HasText("Not from Goggles yet") {
		t.Errorf("info tab: %q", at.Texts())
	}
	at.click("Back to library")
	if at.HasText("Not from Goggles yet") || !at.HasText("Beneath a Steel Sky") {
		t.Errorf("after back: %q", at.Texts())
	}
	at.checkTracked()
}

func TestSigningOutReturnsToSignIn(t *testing.T) {
	at := newAppTest(t, signedIn())
	at.eventually("started", func() bool { return at.a.home.Peek() != nil })
	at.a.signOut(expiredText)
	at.Frame()
	if !at.HasText(expiredText) || !at.HasText("Sign in to GOG") {
		t.Errorf("after sign-out: %q", at.Texts())
	}
	if _, err := at.s.Tokens.Load(); !errors.Is(err, auth.ErrNotSignedIn) {
		t.Errorf("credentials kept: %v", err)
	}
}

func TestTheErrorScreen(t *testing.T) {
	at := newAppTest(t, nil)
	at.a.problems.report(
		"Tyranny could not be installed",
		"The disk is full.",
		"write /x: no space left",
		"",
	)
	at.Frame()
	if !at.HasText("Tyranny could not be installed") || !at.HasText("The disk is full.") {
		t.Fatalf("problem not shown: %q", at.Texts())
	}
	at.click("Copy details")
	if got := at.Clipboard(); !strings.Contains(got, "no space left") ||
		!strings.Contains(got, "test") {
		t.Errorf("copied %q", got)
	}
	at.click("Dismiss")
	if at.HasText("Tyranny could not be installed") {
		t.Error("still shown after Dismiss")
	}
	if log, err := readTail(filepath.Join(at.s.Dir, "logs", "errors.log"), 1<<20); err != nil ||
		!strings.Contains(log, "The disk is full.") {
		t.Errorf("errors.log: %q, %v", log, err)
	}
	at.checkTracked()
}

func TestTheDownloadsScreen(t *testing.T) {
	at := newAppTest(t, signedIn())
	at.eventually("started", func() bool { return at.a.home.Peek() != nil })
	h := at.a.home.Peek()
	engine := fakeEngine{make(chan fetch)}
	h.jobs.engine = engine

	at.click("Downloads")
	if !at.HasText("Nothing to download") {
		t.Errorf("empty queue: %q", at.Texts())
	}

	h.jobs.start(1, "Tyranny", manifest.Build{ID: "b1", Platform: "windows"},
		filepath.Join(at.s.Dir, "Games", "Tyranny"), nil)
	var f fetch
	at.eventually("started the download", func() bool {
		select {
		case f = <-engine.calls:
			return true
		default:
			return false
		}
	})
	if !at.HasText("Tyranny") {
		t.Errorf("queue: %q", at.Texts())
	}
	f.answer <- fetchResult{}
	at.eventually("finished", func() bool { return at.HasText("Already up to date") })
	if !at.HasText("FINISHED") || at.HasText("Nothing to download") {
		t.Errorf("after the download: %q", at.Texts())
	}
	at.checkTracked()
}

// hasExactly reports whether a text on screen is want: "Install" also starts "Installation".
func (at *appTest) hasExactly(want string) bool { return slices.Contains(at.Texts(), want) }

// openPage opens a game's page with b as the build GOG offers, which offline it cannot resolve.
func (at *appTest) openPage(title string, b manifest.Build) (*gamePage, fakeEngine) {
	at.t.Helper()
	at.eventually("showed the library", func() bool { return at.HasText(title) })
	h := at.a.home.Peek()
	engine := fakeEngine{make(chan fetch)}
	h.jobs.engine, h.jobs.installers = engine, engine
	at.click(title)
	p := h.library.page.Peek()
	at.eventually("gave up resolving", func() bool { return !p.resolving.Peek() })
	b.Platform = p.os
	p.build.Set(&b)
	p.path.Set(filepath.Join(at.s.Dir, "Games", b.InstallDirectory))
	p.err.Set("")
	at.Frame()
	return p, engine
}

func (at *appTest) nextFetch(engine fakeEngine) fetch {
	at.t.Helper()
	var f fetch
	at.eventually("started the download", func() bool {
		select {
		case f = <-engine.calls:
			return true
		default:
			return false
		}
	})
	return f
}

// writeInstall puts a game with one play task at dir, as a finished download would.
func writeInstall(t *testing.T, dir string, productID int64) {
	t.Helper()
	info := fmt.Sprintf(`{"gameId": "%d", "buildId": "b1", "name": "Steel Sky", "playTasks": [
		{"category": "game", "isPrimary": true, "name": "Steel Sky", "path": "game", "type": "FileTask"}
	]}`, productID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"game": "the game", fmt.Sprintf("goggame-%d.info", productID): info,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func everywhere(id int64, title string) library.Game {
	return library.Game{
		ID:        id,
		Title:     title,
		Platforms: library.Windows | library.Mac | library.Linux,
	}
}

// The page is open before there is an install to read, so it has to look again once there is.
func TestAnOpenPageOffersPlayOnceTheDownloadEnds(t *testing.T) {
	at := newAppTest(t, signedIn(), everywhere(2, "Steel Sky"))
	p, engine := at.openPage("Steel Sky", manifest.Build{ID: "b1", InstallDirectory: "Steel Sky"})

	at.click("Install")
	f := at.nextFetch(engine)
	writeInstall(t, p.path.Peek(), 2)
	at.Frame()
	if at.hasExactly("▶  Play") {
		t.Error("offered Play during the download")
	}
	f.answer <- fetchResult{report: download.Report{Downloaded: 1, BytesWritten: 1 << 20}}

	at.eventually("offered Play", func() bool { return at.hasExactly("▶  Play") })
	if at.hasExactly("Install") {
		t.Errorf("still offers Install: %q", at.Texts())
	}
	if !slicesContainsPrefix(at.Texts(), "Installed 1.0 MiB in ") {
		t.Errorf("does not say how it went: %q", at.Texts())
	}
	if size := p.size.Peek(); size == "" {
		t.Error("the size was not measured")
	}
	at.checkTracked()
}

// A download that stops early can leave GOG's marker and play task behind, without the game.
func TestAnOpenPageAfterADownloadThatDidNotFinish(t *testing.T) {
	for _, tt := range []struct {
		name string
		end  func(at *appTest, f fetch)
		want string
	}{
		{"cancelled", func(at *appTest, _ fetch) { at.click("Cancel") }, cancelledText},
		{"failed", func(_ *appTest, f fetch) {
			f.answer <- fetchResult{err: errors.New("the disk is full")}
		}, "the disk is full"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := newAppTest(t, signedIn(), everywhere(2, "Steel Sky"))
			p, engine := at.openPage(
				"Steel Sky",
				manifest.Build{ID: "b1", InstallDirectory: "Steel Sky"},
			)
			at.click("Install")
			f := at.nextFetch(engine)
			writeInstall(t, p.path.Peek(), 2)
			tt.end(at, f)
			at.eventually("ended", func() bool { return p.h.jobs.find(2) == nil })
			at.a.problems.dismiss()
			at.eventually("offered Install again", func() bool { return at.hasExactly("Install") })
			if at.hasExactly("▶  Play") || p.target.Peek() != nil {
				t.Errorf("offers Play on half a game: %q", at.Texts())
			}
			if !at.hasExactly(tt.want) {
				t.Errorf("does not say %q: %q", tt.want, at.Texts())
			}
		})
	}
}

func TestThePlatformInstalled(t *testing.T) {
	const win, mac, linux = library.Windows, library.Mac, library.Linux
	for _, tt := range []struct {
		goos      string
		platforms library.Platforms
		want      string
		choosable bool
	}{
		{"linux", win | mac | linux, "linux", true},
		{"linux", win | mac, "windows", false},
		{"linux", mac | linux, "linux", false},
		{"darwin", win | mac | linux, "osx", false},
		{"darwin", win | linux, "windows", false},
		{"darwin", linux, "linux", false},
		{"windows", win | mac | linux, "windows", false},
		{"windows", mac | linux, "osx", false},
		{"windows", 0, "windows", false},
	} {
		if got := buildOS(tt.goos, tt.platforms); got != tt.want {
			t.Errorf("on %s, %v installs %q, want %q", tt.goos, tt.platforms, got, tt.want)
		}
		if got := choosable(tt.goos, tt.platforms); got != tt.choosable {
			t.Errorf("on %s, %v gives a choice: %v", tt.goos, tt.platforms, got)
		}
	}
}

func TestALinuxOnlyGameElsewhere(t *testing.T) {
	at := newAppTest(t, signedIn(), library.Game{ID: 3, Title: "Tux", Platforms: library.Linux})
	p, _ := at.openPage("Tux", manifest.Build{})
	if !slicesContainsPrefix(at.Texts(), "This game has only a Linux version") {
		t.Errorf("no explanation: %q", at.Texts())
	}
	if err := p.err.Peek(); err != "" {
		t.Errorf("shows an error: %q", err)
	}
	at.checkTracked()
}

func TestInstallingALinuxVersion(t *testing.T) {
	at := newAppTest(t, signedIn(), everywhere(2, "Steel Sky"))
	at.a.goos = "linux"
	p, engine := at.openPage(
		"Steel Sky",
		manifest.Build{ID: "1.0 5", InstallDirectory: "Steel Sky - Linux"},
	)
	if p.os != "linux" {
		t.Fatalf("the page is about %q", p.os)
	}

	at.click("Install")
	f := at.nextFetch(engine)
	go f.progress(download.Progress{
		Unpacking: true, Bytes: 1, TotalBytes: 4, Chunks: 1, TotalChunks: 4,
	})
	at.eventually("said it is unpacking", func() bool { return at.HasText("Unpacking · 25%") })
	if at.s.Unfinished.Has(2, p.path.Peek()) {
		t.Error("recorded as an unfinished build, which would hide one of the Windows version")
	}
	writeInstall(t, p.path.Peek(), 2)
	f.answer <- fetchResult{report: download.Report{Downloaded: 1, BytesWritten: 1 << 20}}
	at.eventually("offered Play", func() bool { return at.hasExactly("▶  Play") })
	at.checkTracked()
}

func TestChoosingTheWindowsVersionOnLinux(t *testing.T) {
	at := newAppTest(t, signedIn(), everywhere(2, "Steel Sky"))
	at.a.goos = "linux"
	p, _ := at.openPage("Steel Sky", manifest.Build{})
	l, steel := p.h.library, p.t

	l.choosePlatform(steel, "windows")
	at.Frame()
	if got := l.page.Peek().os; got != "windows" {
		t.Errorf("the page is about %q", got)
	}
	if got := at.s.GameState.Platform(2); got != "windows" {
		t.Errorf("remembered %q", got)
	}

	// What is installed decides, whatever was chosen.
	l.installed.Set(map[int64]install.Installed{2: {ProductID: 2, Platform: "linux"}})
	if got := l.platform(steel); got != "linux" {
		t.Errorf("a Linux install is %q", got)
	}
	l.choosePlatform(steel, "linux")
	if got := at.s.GameState.Platform(2); got != "" {
		t.Errorf("remembered %q, want the default followed", got)
	}
	l.installed.Set(map[int64]install.Installed{2: {ProductID: 2}})
	if got := l.platform(steel); got != "windows" {
		t.Errorf("a GOG build's install is %q", got)
	}
	at.Frame()
	at.checkTracked()
}

func TestAProblemsTechnicalDetails(t *testing.T) {
	_, open := os.Open(filepath.Join(t.TempDir(), "missing"))
	err := fmt.Errorf("recording the install: %w", errors.Join(errors.New("first"), open))
	got := causes(err)
	if lines := strings.Split(got, "\n"); len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "*fs.PathError: open ") ||
		!strings.HasPrefix(lines[1], "syscall.Errno: ") {
		t.Errorf("causes of %v:\n%s", err, got)
	}
	if got := causes(fmt.Errorf("outer: %w", errors.New("inner"))); got != "" {
		t.Errorf("a plain error has causes %q", got)
	}

	at := newAppTest(t, nil)
	at.a.problems.reportError("Tyranny could not be installed", err, "")
	at.Frame()
	at.click("Technical details")
	at.Frame()
	if !at.HasText("*fs.PathError") {
		t.Errorf("details not shown: %q", at.Texts())
	}
}
