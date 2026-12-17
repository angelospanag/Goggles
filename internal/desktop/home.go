package desktop

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/manifest"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The three places of the top bar.
const (
	libraryPlace = iota
	downloadsPlace
	settingsPlace
)

// home is one signed-in session: the three places, and the work that outlives a screen.
type home struct {
	app  *App
	ctx  context.Context
	stop context.CancelFunc
	post func(func())

	jobs     *jobs
	saves    *cloudSaves
	sessions *sessions
	library  *libraryModel
	settings *settingsModel

	place      *ui.Signal[int]
	signingOut *ui.Signal[bool]
}

func newHome(a *App) *home {
	ctx, stop := context.WithCancel(context.Background())
	s := a.s
	h := &home{
		app: a, ctx: ctx, stop: stop, post: a.post,
		place:      ui.NewSignal(libraryPlace),
		signingOut: ui.NewSignal(false),
	}
	h.jobs = newJobs()
	h.jobs.post = a.post
	h.jobs.engine = s.Downloads
	h.jobs.installers = s.Installers
	h.jobs.unfinished = s.Unfinished
	h.jobs.store = *s.Queue
	h.jobs.supportDir = s.Setup.SupportDir
	h.jobs.resolve = h.resolveQueued
	h.jobs.failed = func(title string, err error) { a.problems.reportError(title, err, "") }
	h.jobs.ended = h.jobEnded
	h.jobs.units = a.units.Peek

	h.saves = newCloudSaves(
		ctx,
		a.post,
		s.Saves,
		func() int { return s.Settings.Load().SnapshotsToKeep },
	)
	h.sessions = &sessions{
		ctx: ctx, post: a.post, playtime: s.Playtime, saves: h.saves, now: time.Now,
		ended: h.played, running: map[int64]bool{},
	}
	h.library = newLibrary(h)
	h.settings = newSettings(h)
	return h
}

// start puts back the downloads of the last run and syncs the library.
func (h *home) start() {
	h.jobs.restore()
	h.library.refresh()
	// Sessions played offline, or that GOG did not take last time, go out now.
	go func() { _, _ = h.app.s.Playtime.Flush(h.ctx) }()
}

// close ends the session, for signing out: downloads stop and the queue is forgotten.
func (h *home) close() {
	h.jobs.cancelAll()
	h.library.closePage()
	h.stop()
}

// resolveQueued resolves a download restored after a restart: the exact build it was started with.
func (h *home) resolveQueued(ctx context.Context, q install.Queued) (manifest.Build, error) {
	ids, err := h.app.s.Account.OwnedProductIDs(ctx)
	if err != nil {
		return manifest.Build{}, err
	}
	owned := make(map[int64]bool, len(ids))
	for _, id := range ids {
		owned[id] = true
	}
	// For Linux this is the current installer, as GOG keeps no older ones.
	return resolveBuild(
		ctx,
		h.app.s,
		q.ProductID,
		manifest.Options{OS: q.OS, BuildID: q.BuildID, Owned: owned},
	)
}

// jobEnded follows a download that left the queue: the library and the game's page look at the
// disk.
func (h *home) jobEnded(j *job) {
	h.library.scan()
	if p := h.library.page.Peek(); p != nil && p.t.ID == j.ProductID {
		p.jobEnded(j)
	}
}

// played refreshes a game's achievements and play time after it exits, once its last unlocks have
// reached GOG.
func (h *home) played(productID int64) {
	s := h.app.s
	go func() {
		ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
		_ = s.Galaxy.WaitForSyncs(ctx)
		cancel()
		s.Stats.Invalidate(productID)
		h.post(func() {
			if p := h.library.page.Peek(); p != nil && p.t.ID == productID {
				p.refreshActivity()
			}
			h.library.statsChanged(productID)
		})
	}()
}

// userIDString returns the signed-in account's id, as GOG writes it.
func (h *home) userIDString() (string, bool) {
	t, err := h.app.s.Tokens.Load()
	return t.UserID, err == nil && t.UserID != ""
}

func (h *home) userID() (int64, bool) {
	id, ok := h.userIDString()
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(id, 10, 64)
	return n, err == nil
}

// openGame shows a game's page, from the Downloads screen.
func (h *home) openGame(productID int64) {
	h.place.Set(libraryPlace)
	h.library.openByID(productID)
}

// goTo shows a place. Library while on Library closes the game page, as a home button does.
func (h *home) goTo(p int) {
	if p == libraryPlace && h.place.Peek() == libraryPlace {
		h.library.closePage()
	}
	h.place.Set(p)
}

var (
	topBar = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(28), s.Padding(10, 18),
		s.Background(barColour), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	wordmark = s.Of(
		s.FontSize(18),
		s.FontWeight(s.Bold),
		s.TextColor(accentText),
		s.LetterSpacing(-0.3),
	)
	navTrack = s.Of(
		s.Direction(s.Horizontal),
		s.Gap(2),
		s.Padding(3),
		s.Radius(999),
		s.Background(subtle),
	)
	navItem = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(7),
		s.Padding(6, 16),
		s.Radius(999),
		s.Hover(s.Background(subtle)),
	)
	navOn = s.Of(
		navItem,
		s.Background(s.Palette.Surface),
		s.FontWeight(s.Semibold),
		s.TextColor(accentText),
	)
	countDot = s.Of(
		s.Padding(1, 7),
		s.Radius(999),
		s.Background(amber),
		s.FontSize(11),
		s.FontWeight(s.Bold),
		s.TextColor(s.Hex("#1A1724")),
	)
	initial = s.Of(s.Width(26), s.Height(26), s.Radius(999), s.Background(pill), s.Align(s.Center),
		s.Justify(s.Center))
	placeBox = s.Of(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch))

	// The account panel. Its width is fixed so the note wraps.
	accountPanel  = s.Of(s.Padding(0), s.Gap(0), s.Width(300), s.Radius(12))
	accountHeader = s.Of(s.Padding(16), s.Gap(12), s.Align(s.Center))
	dangerButton  = s.Of(s.Background(danger), s.BorderWidth(0), s.TextColor(s.Hex("#FFFFFF")),
		s.FontWeight(s.Semibold), s.Hover(s.Background(danger.Alpha(0.85))))
)

func (h *home) view() {
	ui.Shortcut(ui.Cmd, ui.Key1, func() { h.goTo(libraryPlace) })
	ui.Shortcut(ui.Cmd, ui.Key2, func() { h.goTo(downloadsPlace) })
	ui.Shortcut(ui.Cmd, ui.Key3, func() { h.goTo(settingsPlace) })
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { h.goTo(settingsPlace) })

	ui.Column().Style(fill).Children(func() {
		ui.Row().Style(topBar).Children(func() {
			ui.Text("Goggles").
				Style(wordmark).
				Role(ui.RoleButton).
				OnClick(func() { h.goTo(libraryPlace) })
			ui.Row().Style(navTrack).Children(func() {
				h.navButton(libraryPlace, "Library", "Your GOG games (⌘1)")
				h.navButton(downloadsPlace, "Downloads", "Installs and updates in progress (⌘2)")
				h.navButton(settingsPlace, "Settings", "Settings (⌘,)")
			})
			ui.Spacer()
			h.account()
		})
		// Each place stays alive while hidden, so the library keeps its scroll, search and page.
		ui.Column().Style(placeBox).Hidden(func() bool { return h.place.Get() != libraryPlace }).
			Children(h.library.view)
		ui.Column().Style(placeBox).Hidden(func() bool { return h.place.Get() != downloadsPlace }).
			Children(h.downloadsView)
		ui.Column().Style(placeBox).Hidden(func() bool { return h.place.Get() != settingsPlace }).
			Children(h.settings.view)
	})
}

func (h *home) navButton(p int, label, tip string) {
	ui.Row().Focusable().Role(ui.RoleButton).Label(label).Tooltip(tip).
		Style(s.Dynamic(func() s.Attr {
			if h.place.Get() == p {
				return navOn
			}
			return navItem
		})).
		OnClick(func() { h.goTo(p) }).
		Children(func() {
			ui.Text(label)
			if p == downloadsPlace {
				ui.Show(func() bool { return len(h.jobs.queue.Get()) > 0 }, func() {
					ui.Text(func() string { return strconv.Itoa(len(h.jobs.queue.Get())) }).
						Style(countDot)
				})
			}
		})
}

// account shows who is signed in, and signs out behind a confirmation.
func (h *home) account() {
	name := h.library.account
	ui.Show(func() bool { return name.Get() != "" }, func() {
		anchor := ui.Row().Focusable().Role(ui.RoleButton).Label("Account").Style(navItem).
			Children(func() {
				ui.Box().Style(initial).Children(func() {
					ui.Text(func() string { return initialOf(name.Get()) }).
						Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(accentText))
				})
				ui.Text(name)
			})
		open := ui.NewSignal(false)
		anchor.OnClick(func() {
			h.signingOut.Set(false)
			open.Set(true)
		})
		ui.Popover(anchor, open, func(panel ui.Element) {
			panel.Style(accountPanel)
			ui.Row().Style(accountHeader).Children(func() {
				ui.Box().Style(initial, s.Width(40), s.Height(40)).Children(func() {
					ui.Text(func() string { return initialOf(name.Get()) }).
						Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(accentText))
				})
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(name).
						Style(s.FontWeight(s.Semibold), s.FontSize(15), s.SingleLine(true))
					ui.Text("Signed in to GOG").Style(small)
				})
			})
			ui.Divider()
			ui.Column().Style(s.Padding(14, 16, 16, 16), s.Gap(12)).Children(func() {
				ui.Text("Signing out keeps your installed games and saves on this computer.").
					Style(small, s.LineHeight(1.4))
				ui.Show(h.signingOut.Get, func() {
					ui.Text("Sign out of GOG?").Style(s.FontWeight(s.Semibold))
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Button("Stay").
							Style(s.Grow(1)).
							OnClick(func() { h.signingOut.Set(false) })
						ui.Button("Sign out").Style(dangerButton, s.Grow(1)).OnClick(func() {
							open.Set(false)
							h.app.signOut("")
						})
					})
				}, func() {
					ui.Button("Sign out").Style(s.Width(s.Fill), s.TextColor(danger)).
						OnClick(func() { h.signingOut.Set(true) })
				})
			})
		}, ui.Placement{Align: s.End, Offset: 8})
	})
}

// initialOf is the first letter of an account's name, for its badge.
func initialOf(name string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}
