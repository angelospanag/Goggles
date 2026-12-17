package desktop

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/library"
	"github.com/angelospanag/goggles/internal/linux"
	"github.com/angelospanag/goggles/internal/session"
	"github.com/egoist/mygo/ui"
)

// filter says which games the library lists.
type filter int

const (
	showAll filter = iota
	showInstalled
	showNotInstalled
	showPlayable
	showFavourites
	// showHidden is the only place hidden games appear.
	showHidden
)

// order says how the library is sorted.
type order int

const (
	byRecentlyPlayed order = iota
	byTitle
	byRecentlyAdded
	byRelease
)

// layout is the library as a grid of covers or a list of rows.
type layout int

const (
	grid layout = iota
	list
)

// tile is one game in the library: a grid tile and a list row.
type tile struct {
	library.Game
	// added is the game's place in GOG's own order, newest purchase first.
	added int

	hidden *ui.Signal[bool]
	cover  *ui.Signal[string]
	// stats are loaded for the list layout only: one request per game to an undocumented host.
	stats *ui.Signal[*library.Stats]
}

func (t *tile) trophies() string {
	st := t.stats.Get()
	switch {
	case st == nil:
		return "…"
	case !st.HasAchievements || st.AchievementsTotal == 0:
		return "—"
	default:
		return strconv.Itoa(
			int(math.Round(float64(st.AchievementsUnlocked)*100/float64(st.AchievementsTotal))),
		) + "%"
	}
}

func (t *tile) timePlayed() string {
	st := t.stats.Get()
	switch {
	case st == nil:
		return "…"
	case !st.HasPlaytime:
		return "—"
	default:
		return shortPlaytime(st.PlaytimeMinutes)
	}
}

// details is the line under a tile's title: its platforms, and its DLC.
func (t *tile) details() string {
	dlc := ""
	if t.DLCCount > 0 {
		dlc = strconv.Itoa(t.DLCCount) + " DLC"
	}
	return joinNonEmpty(cmp.Or(platformList(t.Platforms), "—"), dlc)
}

// tileArt is GOG's wide 196×110 art, which stands in until the box art is known.
func tileArt(g library.Game) string {
	if g.ImageBase == "" {
		return ""
	}
	return g.ImageBase + "_196.jpg"
}

// updateCheck is the answer about one installed build, kept so the library asks GOG once per build.
type updateCheck struct {
	build     string
	available bool
}

// libraryModel is the owned library: synced from GOG, cached on disk, and filtered on screen.
type libraryModel struct {
	h *home

	all     *ui.Signal[[]*tile]
	account *ui.Signal[string]
	filter  *ui.Signal[filter]
	order   *ui.Signal[order]
	layout  *ui.Signal[layout]
	genre   *ui.Signal[string]
	search  *ui.Signal[string]
	loading *ui.Signal[bool]
	status  *ui.Signal[string]
	err     *ui.Signal[string]
	// installed holds each game installed and complete.
	installed *ui.Signal[map[int64]install.Installed]
	updates   *ui.Signal[map[int64]bool]
	// local is bumped when favourites, hidden games or last-played times change.
	local *ui.Signal[int]
	// page is the game page showing over the library, nil for the library itself.
	page *ui.Signal[*gamePage]

	refreshed bool
	checks    map[int64]updateCheck
}

func newLibrary(h *home) *libraryModel {
	return &libraryModel{
		h:         h,
		all:       ui.NewSignalFunc[[]*tile](nil, nil),
		account:   ui.NewSignal(""),
		filter:    ui.NewSignal(showAll),
		order:     ui.NewSignal(byRecentlyPlayed),
		layout:    ui.NewSignal(grid),
		genre:     ui.NewSignal(""),
		search:    ui.NewSignal(""),
		loading:   ui.NewSignal(false),
		status:    ui.NewSignal(""),
		err:       ui.NewSignal(""),
		installed: ui.NewSignalFunc[map[int64]install.Installed](nil, nil),
		updates:   ui.NewSignalFunc[map[int64]bool](nil, nil),
		local:     ui.NewSignal(0),
		page:      ui.NewSignal[*gamePage](nil),
		checks:    map[int64]updateCheck{},
	}
}

// changedLocally tells the library that a favourite, a hidden game or a last-played time changed.
func (l *libraryModel) changedLocally() { l.local.Set(l.local.Peek() + 1) }

// find returns the game with productID, nil if the library has none.
func (l *libraryModel) find(productID int64) *tile {
	for _, t := range l.all.Peek() {
		if t.ID == productID {
			return t
		}
	}
	return nil
}

// owned returns every product the account owns, hidden ones included: what depot filtering needs.
func (l *libraryModel) owned() map[int64]bool {
	all := l.all.Peek()
	owned := make(map[int64]bool, len(all))
	for _, t := range all {
		owned[t.ID] = true
	}
	return owned
}

// isInstalled reports whether a game is on disk and complete, not still downloading. Read in a
// binding, it follows both.
func (l *libraryModel) isInstalled(productID int64) bool {
	_, ok := l.installed.Get()[productID]
	return ok && l.h.jobs.find(productID) == nil
}

func (l *libraryModel) hasUpdate(productID int64) bool {
	return l.isInstalled(productID) && l.updates.Get()[productID]
}

// refresh syncs the library. The first time, the cached copy shows at once and GOG is only asked
// whether it changed; after that it always fetches in full.
func (l *libraryModel) refresh() {
	s, ctx, post := l.h.app.s, l.h.ctx, l.h.post
	first := !l.refreshed
	l.refreshed = true
	l.loading.Set(true)
	l.err.Set("")
	go func() {
		tokens, _ := s.Tokens.Load()
		known := ""
		if first && tokens.UserID != "" {
			if cached, ok := s.LibraryCache.Load(tokens.UserID); ok {
				known = cached.TrustedChecksum()
				post(func() {
					l.showGames(cached.Games, cached.AccountName)
					l.status.Set(plural(len(cached.Games), "game") + " · checking for changes…")
				})
			}
		}
		if known == "" {
			post(func() { l.status.Set("Syncing library…") })
		}
		synced, err := library.Sync(ctx, s.Account, known, true)
		if err == nil && synced.Changed && tokens.UserID != "" {
			// The cache only makes the next launch faster; failing to write it costs nothing today.
			_ = s.LibraryCache.Save(tokens.UserID, synced)
		}
		post(func() {
			l.loading.Set(false)
			if err != nil {
				// If the session was refused, the app is about to go back to sign-in; a cached
				// library stays.
				l.err.Set(err.Error())
			} else if synced.Changed {
				l.showGames(synced.Games, synced.AccountName)
			}
			if synced.AccountName != "" {
				l.account.Set(synced.AccountName)
			}
			if n := len(l.all.Peek()); n > 0 || err == nil {
				l.status.Set(plural(n, "game"))
			} else {
				l.status.Set("")
			}
		})
	}()
}

// showGames replaces the library on screen.
func (l *libraryModel) showGames(games []library.Game, account string) {
	if account != "" {
		l.account.Set(account)
	}
	state, boxArt := l.h.app.s.GameState, l.h.app.s.BoxArt
	tiles := make([]*tile, len(games))
	var unknown []*tile
	for i, g := range games {
		art, known := boxArt.Known(g.ID)
		tiles[i] = &tile{
			Game:   g,
			added:  i,
			hidden: ui.NewSignal(state.Hidden(g.ID, g.Hidden)),
			cover:  ui.NewSignal(cmp.Or(art, tileArt(g))),
			stats:  ui.NewSignal[*library.Stats](nil),
		}
		if !known {
			unknown = append(unknown, tiles[i])
		}
	}
	l.all.Set(tiles)
	l.lookUpBoxArt(unknown)
	l.scan()
	if l.layout.Peek() == list {
		l.loadStats()
	}
}

// lookUpBoxArt finds the covers not looked up before; the index throttles and remembers.
func (l *libraryModel) lookUpBoxArt(tiles []*tile) {
	ctx, post, boxArt := l.h.ctx, l.h.post, l.h.app.s.BoxArt
	for _, t := range tiles {
		go func() {
			if u := boxArt.Get(ctx, t.ID); u != "" {
				post(func() { t.cover.Set(u) })
			}
		}()
	}
}

// loadStats fetches achievements and play time for the list layout.
func (l *libraryModel) loadStats() {
	ctx, post, s := l.h.ctx, l.h.post, l.h.app.s
	tiles := l.all.Peek()
	go func() {
		userID, ok := l.h.userID()
		if !ok {
			return
		}
		for _, t := range tiles {
			go func() {
				st := s.Stats.Get(ctx, t.ID, userID)
				post(func() { t.stats.Set(&st) })
			}()
		}
	}()
}

// statsChanged reloads a game's stats after it was played, for the list layout and its page.
func (l *libraryModel) statsChanged(productID int64) {
	t := l.find(productID)
	if t == nil || l.layout.Peek() != list {
		return
	}
	ctx, post, s := l.h.ctx, l.h.post, l.h.app.s
	go func() {
		if userID, ok := l.h.userID(); ok {
			st := s.Stats.Get(ctx, productID, userID)
			post(func() { t.stats.Set(&st) })
		}
	}()
}

// scan lists the games on disk, by the marker GOG ships in each, then checks them for updates.
func (l *libraryModel) scan() {
	root, unfinished, post := l.h.app.libraryRoot(), l.h.app.s.Unfinished, l.h.post
	go func() {
		installed := map[int64]install.Installed{}
		for _, in := range (install.Library{Root: root}).Scan() {
			// An install that never completed has GOG's marker but not necessarily the game.
			if !unfinished.Has(in.ProductID, in.Path) {
				installed[in.ProductID] = in
			}
		}
		post(func() {
			l.installed.Set(installed)
			l.checkUpdates()
		})
	}()
}

// checkUpdates asks GOG about each installed build not checked yet, one at a time.
func (l *libraryModel) checkUpdates() {
	ctx, post, s := l.h.ctx, l.h.post, l.h.app.s
	type game struct {
		id    int64
		os    string
		build string
	}
	var todo []game
	updates := map[int64]bool{}
	for id, in := range l.installed.Peek() {
		t, build := l.find(id), in.BuildID
		if t == nil || build == "" {
			continue
		}
		if c, ok := l.checks[id]; ok && c.build == build {
			updates[id] = c.available
			continue
		}
		todo = append(todo, game{id, l.platform(t), build})
	}
	l.updates.Set(updates)
	go func() {
		for _, g := range todo {
			st, err := checkUpdate(ctx, s, g.id, g.os, g.build)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				// An update check that fails says nothing; the game still plays.
				continue
			}
			post(func() {
				l.checks[g.id] = updateCheck{g.build, st.Available}
				updates := maps.Clone(l.updates.Peek())
				updates[g.id] = st.Available
				l.updates.Set(updates)
			})
		}
	}()
}

// forgetUpdate forgets the update check of a game, for after it was updated.
func (l *libraryModel) forgetUpdate(productID int64) { delete(l.checks, productID) }

// genres returns the genres in the library, rather than a list GOG might change.
func (l *libraryModel) genres() []string {
	var genres []string
	for _, t := range l.all.Get() {
		if t.Category != "" && !slices.Contains(genres, t.Category) {
			genres = append(genres, t.Category)
		}
	}
	slices.SortFunc(
		genres,
		func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) },
	)
	return genres
}

// counts are how many games each filter lists, for the filter menu.
type counts struct {
	installed, notInstalled, playable, favourites, hidden int
}

func (l *libraryModel) counts() counts {
	l.local.Get()
	state := l.h.app.s.GameState
	var c counts
	for _, t := range l.all.Get() {
		if t.hidden.Get() {
			c.hidden++
			continue
		}
		if l.isInstalled(t.ID) {
			c.installed++
		} else {
			c.notInstalled++
		}
		if t.RunsHere() {
			c.playable++
		}
		if state.Favorite(t.ID) {
			c.favourites++
		}
	}
	return c
}

// visible returns the games to list. Hidden games show only under the Hidden filter.
func (l *libraryModel) visible() []*tile {
	l.local.Get()
	state := l.h.app.s.GameState
	f, genre := l.filter.Get(), l.genre.Get()
	search := strings.ToLower(strings.TrimSpace(l.search.Get()))
	var games []*tile
	for _, t := range l.all.Get() {
		if t.hidden.Get() != (f == showHidden) {
			continue
		}
		keep := true
		switch f {
		case showInstalled:
			keep = l.isInstalled(t.ID)
		case showNotInstalled:
			keep = !l.isInstalled(t.ID)
		case showPlayable:
			keep = t.RunsHere()
		case showFavourites:
			keep = state.Favorite(t.ID)
		case showAll, showHidden:
		}
		if keep && (genre == "" || t.Category == genre) &&
			(search == "" || strings.Contains(strings.ToLower(t.Title), search)) {
			games = append(games, t)
		}
	}
	sortTiles(games, l.order.Get(), state.AllLastPlayed())
	return games
}

func sortTiles(games []*tile, o order, played map[int64]time.Time) {
	byAdded := func(a, b *tile) int { return cmp.Compare(a.added, b.added) }
	switch o {
	case byRecentlyAdded:
		slices.SortStableFunc(games, byAdded)
	case byRelease:
		slices.SortStableFunc(
			games,
			func(a, b *tile) int { return b.ReleasedAt.Compare(a.ReleasedAt) },
		)
	case byRecentlyPlayed:
		slices.SortStableFunc(games, func(a, b *tile) int {
			return cmp.Or(played[b.ID].Compare(played[a.ID]), byAdded(a, b))
		})
	case byTitle:
		slices.SortStableFunc(games, func(a, b *tile) int {
			return cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		})
	}
}

// checkUpdate compares an install with the newest version of the same kind.
func checkUpdate(
	ctx context.Context,
	s *session.Session,
	productID int64,
	os, installed string,
) (install.Status, error) {
	if os == linux.Platform {
		return s.Installers.CheckUpdate(ctx, productID, installed)
	}
	list, err := s.ContentSystem.Builds(ctx, productID, os)
	if err != nil {
		return install.Status{}, err
	}
	return install.CheckUpdate(list, installed), nil
}

// platform is the one whose version of t its page is about: what is installed or downloading, or
// else what Install would get, by the user's choice or by default.
func (l *libraryModel) platform(t *tile) string {
	goos := l.h.app.goos
	if in, ok := l.installed.Peek()[t.ID]; ok {
		if in.Platform == linux.Platform {
			return linux.Platform
		}
		return buildOS(goos, t.Platforms&^library.Linux)
	}
	if j := ui.Untrack(func() *job { return l.h.jobs.find(t.ID) }); j != nil && j.OS != "" {
		return j.OS
	}
	if chosen := l.h.app.s.GameState.Platform(t.ID); chosen != "" && choosable(goos, t.Platforms) {
		return chosen
	}
	return buildOS(goos, t.Platforms)
}

// choosePlatform remembers which platform's version of t to install, and shows its page for it.
func (l *libraryModel) choosePlatform(t *tile, platform string) {
	if platform == buildOS(l.h.app.goos, t.Platforms) {
		platform = ""
	}
	_ = l.h.app.s.GameState.SetPlatform(t.ID, platform)
	l.open(t)
}

// choosable reports whether a game has two versions that goos can play: on Linux, its own and the
// Windows one through Wine.
func choosable(goos string, p library.Platforms) bool {
	return goos == "linux" && p.Has(library.Linux|library.Windows)
}

// buildOS is the platform whose version a game's page installs on goos unless told otherwise: its
// own, else Windows.
func buildOS(goos string, p library.Platforms) string {
	switch {
	case goos == "darwin" && p.Has(library.Mac):
		return "osx"
	case goos == "linux" && p.Has(library.Linux):
		return "linux"
	case p.Has(library.Windows):
		return "windows"
	case p.Has(library.Mac):
		return "osx"
	case p.Has(library.Linux):
		return "linux"
	default:
		return "windows"
	}
}

// open shows a game's page over the library.
func (l *libraryModel) open(t *tile) {
	if old := l.page.Peek(); old != nil {
		old.close()
	}
	p := newGamePage(l.h, t)
	l.page.Set(p)
	p.load()
}

// openByID shows the page of the game with productID, from outside the library.
func (l *libraryModel) openByID(productID int64) {
	if t := l.find(productID); t != nil {
		l.open(t)
	}
}

// closePage goes back to the library from a game's page.
func (l *libraryModel) closePage() {
	if p := l.page.Peek(); p != nil {
		p.close()
		l.page.Set(nil)
	}
}
