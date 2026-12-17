// Package desktop is the desktop app's UI, in mygo: sign-in, then a top bar over the library, the
// download queue and the settings.
//
// App is the window. home is a signed-in session, and owns the work that outlives a screen:
// downloads (jobs), save syncs and play sessions. Each screen is a model and its view.
//
// It is the only package that may import mygo. Signals belong to the main thread; goroutines hand
// results back with post.
package desktop

import (
	"path/filepath"
	"runtime"

	"github.com/angelospanag/goggles/internal/session"
	"github.com/angelospanag/goggles/internal/settings"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// expiredText is what sign-in says when GOG stopped accepting the stored credentials.
const expiredText = "Your GOG session has expired. Sign in again to continue."

// App is the app's one window: sign-in until there are credentials, then the home.
type App struct {
	s *session.Session
	// window makes the sign-in web view; without one, as in tests, sign-in is by pasting.
	window  *mygo.Window
	version string
	// goos is the system games are installed for: this one, except in tests.
	goos string
	// open opens a folder or file; reveal shows one in the file manager.
	open   func(path string) error
	reveal func(path string)
	post   func(func())

	problems *problems
	units    *ui.Signal[settings.Units]
	theme    *ui.Signal[settings.Theme]
	// home and login are made by View, which decides the first screen; one of them is nil.
	home  *ui.Signal[*home]
	login *ui.Signal[*login]
}

// New returns the app for s. window, which may be nil, makes the sign-in page's web view.
func New(s *session.Session, window *mygo.Window, version string) *App {
	prefs := s.Settings.Load()
	return &App{
		s:        s,
		window:   window,
		version:  version,
		goos:     runtime.GOOS,
		open:     mygo.Shell.OpenPath,
		reveal:   mygo.Shell.ShowItemInFolder,
		problems: newProblems(filepath.Join(s.Dir, "logs"), version, mygo.Shell.OpenPath),
		units:    ui.NewSignal(prefs.SizeUnits),
		theme:    ui.NewSignal(prefs.Theme),
	}
}

// SetWindow gives the app the window it shows in, for the sign-in page's web view.
func (a *App) SetWindow(w *mygo.Window) { a.window = w }

// libraryRoot is where games are installed. Running downloads keep the folder they started in.
func (a *App) libraryRoot() string { return a.s.Settings.Load().Library() }

// View is the window's content.
func (a *App) View() {
	c := ui.Current()
	a.post = c.Post
	ui.Watch(a.theme.Get, func(t, _ settings.Theme) { applyTheme(c, t) })

	// The one path for session expiry. It may fire several times for one expiry, from any
	// goroutine.
	a.s.Auth.OnSignInRequired(func() { a.post(func() { a.signOut(expiredText) }) })
	// Starting the home writes signals, which a view's body must not, so it waits for the next
	// turn.
	if _, err := a.s.Auth.Stored(); err == nil {
		h := newHome(a)
		a.home, a.login = ui.NewSignal(h), ui.NewSignal[*login](nil)
		c.Post(h.start)
	} else {
		a.home, a.login = ui.NewSignal[*home](nil), ui.NewSignal(newLogin(a, ""))
	}

	ui.Box().Style(fill, s.Background(s.Palette.Background)).Children(func() {
		ui.DynamicOn(a.home.Get, func(h *home) {
			if h != nil {
				h.view()
			}
		})
		ui.DynamicOn(a.login.Get, func(l *login) {
			if l != nil {
				l.view()
			}
		})
		a.problems.view()
	})
}

// enter shows the home for the account signed in.
func (a *App) enter() {
	a.login.Set(nil)
	h := newHome(a)
	a.home.Set(h)
	h.start()
}

// signOut goes back to sign-in, saying why. The library cache and download queue belong to the
// account and go; installed games and saves stay.
func (a *App) signOut(message string) {
	h := a.home.Peek()
	if h == nil {
		return
	}
	a.home.Set(nil)
	h.close()
	// The Galaxy service remembers who is signed in; the next account must not inherit it.
	go a.s.Galaxy.Stop()
	_ = a.s.Auth.SignOut()
	_ = a.s.LibraryCache.Clear()
	a.login.Set(newLogin(a, message))
}

// Close stops the signed-in session's work, for quitting.
func (a *App) Close() {
	if a.home == nil {
		return // the window never showed
	}
	if h := a.home.Peek(); h != nil {
		h.stop()
	}
}
