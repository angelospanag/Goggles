package desktop

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/angelospanag/goggles/internal/cloudsave"
	"github.com/egoist/mygo/ui"
)

// gameSaves is the state of one game's cloud saves, shared by every page of the game.
type gameSaves struct {
	syncing  *ui.Signal[bool]
	status   *ui.Signal[string]
	conflict *ui.Signal[bool]

	// mu serialises the game's syncs and restores. Never held by the main thread.
	mu sync.Mutex
}

// cloudSaves syncs games' saves, whether or not their page is still open.
type cloudSaves struct {
	ctx    context.Context
	post   func(func())
	syncer *cloudsave.Syncer
	// keep is how many snapshots of each game to keep, from the settings.
	keep func() int

	games map[int64]*gameSaves
}

func newCloudSaves(
	ctx context.Context,
	post func(func()),
	syncer *cloudsave.Syncer,
	keep func() int,
) *cloudSaves {
	return &cloudSaves{
		ctx:    ctx,
		post:   post,
		syncer: syncer,
		keep:   keep,
		games:  map[int64]*gameSaves{},
	}
}

// of returns the state of one game's saves.
func (cs *cloudSaves) of(productID int64) *gameSaves {
	g, ok := cs.games[productID]
	if !ok {
		g = &gameSaves{
			syncing:  ui.NewSignal(false),
			status:   ui.NewSignal(""),
			conflict: ui.NewSignal(false),
		}
		cs.games[productID] = g
	}
	return g
}

// sync syncs one game's saves, after any sync already running, then calls done on the main thread:
// with false when it failed or left a conflict. done may be nil.
func (cs *cloudSaves) sync(productID int64, r cloudsave.Request, done func(ok bool)) {
	g := cs.of(productID)
	r.Keep = cs.keep()
	go func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		cs.post(func() {
			g.syncing.Set(true)
			g.status.Set("Syncing saves…")
		})
		result, err := cs.syncer.Sync(cs.ctx, r)
		cs.post(func() {
			g.syncing.Set(false)
			if err != nil {
				g.status.Set("Saves could not sync: " + err.Error())
			} else {
				g.conflict.Set(len(result.Conflicts) > 0)
				g.status.Set(describeSync(result))
			}
			if done != nil {
				done(err == nil && result.Enabled && len(result.Conflicts) == 0)
			}
		})
	}()
}

// snapshots returns a game's snapshots, newest first; none if they cannot be read.
func (cs *cloudSaves) snapshots(r cloudsave.Request, userID string) []cloudsave.Snapshot {
	list, err := cs.syncer.Snapshots().List(userID, r.ClientID, r.Locations.Scope)
	if err != nil {
		return nil
	}
	return list
}

// restore puts a snapshot back, after any sync of the game, and says how that went in its status.
func (cs *cloudSaves) restore(
	productID int64,
	r cloudsave.Request,
	userID string,
	snap cloudsave.Snapshot,
) {
	g := cs.of(productID)
	r.Keep = cs.keep()
	go func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		cs.post(func() { g.syncing.Set(true) })
		n, err := cs.syncer.Restore(cs.ctx, r, userID, snap.ID)
		cs.post(func() {
			g.syncing.Set(false)
			if err != nil {
				g.status.Set("Saves could not be restored: " + err.Error())
				return
			}
			g.status.Set(
				fmt.Sprintf("Restored %s from %s. They go up to the cloud at the next sync.",
					plural(n, "file"), snap.TakenAt.Local().Format("2 Jan, 15:04")),
			)
		})
	}()
}

// describeSync says what a sync did, for the game's page.
func describeSync(r cloudsave.Result) string {
	if !r.Enabled {
		return "GOG keeps no cloud saves for this game on this platform"
	}
	if len(r.Conflicts) > 0 {
		return plural(len(r.Conflicts), "file") +
			" changed both here and in the cloud since the last sync. Choose which to keep."
	}
	var parts []string
	if len(r.Uploaded) > 0 {
		parts = append(parts, "uploaded "+plural(len(r.Uploaded), "file"))
	}
	if len(r.Downloaded) > 0 {
		parts = append(parts, "downloaded "+plural(len(r.Downloaded), "file"))
	}
	summary := "Saves are in sync"
	if len(parts) > 0 {
		summary = "Saves synced: " + strings.Join(parts, ", ")
	}
	switch n := len(r.Unresolved); {
	case n == 1:
		summary += " (1 save location has no folder on this computer)"
	case n > 1:
		summary += fmt.Sprintf(" (%d save locations have no folder on this computer)", n)
	}
	if r.Before != nil {
		summary += ". What it replaced can be brought back with Restore saves"
	}
	return summary
}
