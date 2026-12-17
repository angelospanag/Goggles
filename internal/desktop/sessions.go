package desktop

import (
	"context"
	"time"

	"github.com/angelospanag/goggles/internal/cloudsave"
	"github.com/angelospanag/goggles/internal/launch"
	"github.com/angelospanag/goggles/internal/playtime"
)

// sessions watches each game until it exits, then reports its play time and syncs its saves.
//
// One session per game: Play on a running game only brings it to the front, and would count the
// same minutes twice.
type sessions struct {
	ctx      context.Context
	post     func(func())
	playtime *playtime.Reporter
	saves    *cloudSaves
	now      func() time.Time
	// ended is told on the main thread once a game has exited and its session is handled.
	ended func(productID int64)

	running map[int64]bool
}

// watch handles p's session once it exits. saves, if not nil, is the sync to run then.
func (ss *sessions) watch(productID int64, p *launch.Process, saves *cloudsave.Request) {
	if ss.running[productID] {
		// Not a new session, but its log still needs closing.
		go func() { _ = p.Wait() }()
		return
	}
	ss.running[productID] = true
	if saves != nil {
		ss.saves.of(productID).status.Set("Saves sync when the game quits")
	}
	started := ss.now()
	go func() {
		// How the game ended is in its log, when it has one; the session counts either way.
		_ = p.Wait()
		// Queued on disk before it is sent, so a failure only delays the report.
		_, _ = ss.playtime.Record(ss.ctx, productID, started, ss.now())
		ss.post(func() {
			finish := func(bool) {
				delete(ss.running, productID)
				if ss.ended != nil {
					ss.ended(productID)
				}
			}
			if saves == nil {
				finish(true)
				return
			}
			ss.saves.sync(productID, *saves, finish)
		})
	}()
}
