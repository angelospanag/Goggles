// Command goggles is the desktop app: a native GOG.com client that installs, updates and plays the
// games an account owns, with cloud saves and achievements.
//
// It only makes the session and the window; the UI is in internal/desktop.
package main

import (
	"log"

	"github.com/angelospanag/goggles/internal/desktop"
	"github.com/angelospanag/goggles/internal/session"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	s, err := session.New(session.Options{})
	if err != nil {
		log.Fatal(err)
	}
	// What the menu bar, the Dock and Activity Monitor show; the executable's name is lower case.
	mygo.App.SetName("Goggles")
	a := desktop.New(s, nil, mygo.App.Version())
	mygo.App.WhenReady(func() {
		// The view first runs after NewWindow returns, so the window is set before sign-in needs
		// it.
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "Goggles",
			Width:     1280,
			Height:    820,
			MinWidth:  900,
			MinHeight: 600,
			StateKey:  "main",
			Content:   ui.View(a.View),
		})
		a.SetWindow(win)
	})
	mygo.App.OnQuit(func() {
		a.Close()
		if err := s.Close(); err != nil {
			log.Print(err)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
