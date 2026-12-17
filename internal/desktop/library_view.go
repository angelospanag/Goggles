package desktop

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

// coverSide is the most pixels kept of a cover: box art is 342×482, shown about 180 DIP wide.
const coverSide = 512

var (
	toolbar = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(12),
		s.Padding(14, 20, 6, 20),
	)
	filterBar = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
		s.Padding(6, 20, 8, 20),
	)
	gameGrid = s.Of(s.Grow(1), s.Padding(8, 14, 14, 14), s.Gap(12))
	tileCell = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.Gap(7),
		s.Hover(s.Opacity(0.8)),
		s.Cursor(s.CursorPointer),
	)
	coverBox = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.MinHeight(0),
		s.Radius(12),
		s.Overflow(s.Clip),
		s.Background(raised),
	)
	coverImage = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	tileTitle  = s.Of(s.FontWeight(s.Semibold), s.SingleLine(true))
	corner     = func(attrs ...s.Attr) s.Attr { return s.Of(s.Position(s.Absolute), s.Of(attrs...)) }
	tileBar    = s.Of(corner(s.Left(0), s.Right(0), s.Bottom(0)), s.Height(4))
	listHeader = s.Of(s.Direction(s.Horizontal), s.Gap(12), s.Padding(8, 24))
	listRow    = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(12),
		s.Padding(6),
		s.Radius(6),
		s.Hover(s.Background(subtle)),
		s.Cursor(s.CursorPointer),
	)
	thumb = s.Of(s.Width(36), s.Height(36), s.Radius(4), s.Overflow(s.Clip), s.Background(raised),
		s.NoShrink(true))
)

// Columns of the list layout.
var (
	titleColumn = s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
	)
	trophyColumn   = s.Of(s.Width(70), s.NoShrink(true))
	timeColumn     = s.Of(s.Width(80), s.NoShrink(true))
	ratingColumn   = s.Of(s.Width(110), s.NoShrink(true))
	platformColumn = s.Of(s.Width(110), s.NoShrink(true), s.FontSize(11), muted)
)

func (l *libraryModel) view() {
	ui.Watch(l.layout.Get, func(v, prev layout) {
		if v == list && prev != list {
			l.loadStats()
		}
	})
	ui.Box().Style(fill).Children(func() {
		ui.Column().
			Style(fill).
			Hidden(func() bool { return l.page.Get() != nil }).
			Children(l.listing)
		ui.DynamicOn(l.page.Get, func(p *gamePage) {
			if p != nil {
				p.view()
			}
		})
	})
}

// listing is the library itself: search, filters and the games.
func (l *libraryModel) listing() {
	games := ui.NewMemoFunc(l.visible, slices.Equal)
	ui.Row().Style(toolbar).Children(func() {
		ui.SearchField(l.search).Placeholder("Search your library").Style(s.Grow(1)).Label("Search")
		ui.Text(l.status).Style(muted)
		ui.Button("Refresh").Style(pillButton).Disabled(l.loading).OnClick(l.refresh)
	})
	ui.Row().Style(filterBar).Children(func() {
		ui.MenuButton("Filter", l.filterMenu).Style(pillButton)
		ui.SelectNamed(l.genre, func() []string { return append([]string{""}, l.genres()...) },
			func(g string) string {
				if g == "" {
					return "All genres"
				}
				return g
			}).Style(s.MinWidth(160)).Label("Genre")
		ui.MenuButton("View & sort", l.viewMenu).Style(pillButton)
	})
	ui.Show(l.loading.Get, func() { ui.ProgressBar(-1.0).Style(s.Height(3)) })
	ui.Show(func() bool { return l.err.Get() != "" }, func() {
		ui.Text(l.err).Style(errorText, s.Margin(12, 20))
	})
	ui.Show(func() bool { return !l.loading.Get() && len(games.Get()) == 0 }, func() {
		ui.Text("Nothing to show yet.").Style(muted, s.Margin(16, 20))
	})
	ui.DynamicOn(l.layout.Get, func(v layout) {
		if v == grid {
			ui.GridView(games, func(t *tile) int64 { return t.ID }, l.cell).
				CellSize(176, 312).
				OnActivate(l.open).ItemLabel(func(t *tile) string { return t.Title }).
				Label("Games").Style(gameGrid)
			return
		}
		ui.Row().Style(listHeader).Children(func() {
			ui.Box().Style(s.Width(36), s.NoShrink(true))
			ui.Text("TITLE").Style(overline, s.Grow(1))
			ui.Text("TROPHY").Style(overline, trophyColumn)
			ui.Text("TIME").Style(overline, timeColumn)
			ui.Text("RATING").Style(overline, ratingColumn)
			ui.Text("PLATFORM").Style(overline, platformColumn)
		})
		ui.List(games, func(t *tile) int64 { return t.ID }, l.row).RowHeight(50).
			OnActivate(l.open).RowLabel(func(t *tile) string { return t.Title }).
			Label("Games").Style(s.Grow(1), s.Padding(0, 12, 12, 12))
	})
}

func (l *libraryModel) filterMenu(m *ui.Menu) {
	c, f := ui.Untrack(l.counts), l.filter.Peek()
	item := func(label string, v filter, n int, tip string) {
		it := m.Item(label).Radio(f == v).OnClick(func() { l.filter.Set(v) })
		if v != showAll {
			it.Trailing(strconv.Itoa(n))
		}
		if tip != "" {
			it.Tooltip(tip)
		}
	}
	item("All", showAll, 0, "")
	item("Installed", showInstalled, c.installed, "")
	item("Not installed", showNotInstalled, c.notInstalled, "")
	item("Runs here", showPlayable, c.playable, "Games with a build this machine can run")
	item("Favourites", showFavourites, c.favourites, "")
	item(
		"Hidden",
		showHidden,
		c.hidden,
		"Hidden on GOG's website or from a game's page here; no other filter shows them",
	)
}

func (l *libraryModel) viewMenu(m *ui.Menu) {
	v, o := l.layout.Peek(), l.order.Peek()
	m.Item("Grid").Radio(v == grid).OnClick(func() { l.layout.Set(grid) })
	m.Item("List").Radio(v == list).OnClick(func() { l.layout.Set(list) })
	m.Separator()
	m.Item("Title").Radio(o == byTitle).OnClick(func() { l.order.Set(byTitle) })
	m.Item("Recently added").
		Radio(o == byRecentlyAdded).
		OnClick(func() { l.order.Set(byRecentlyAdded) })
	m.Item("Release date").Radio(o == byRelease).OnClick(func() { l.order.Set(byRelease) })
	m.Item("Recently played").Radio(o == byRecentlyPlayed).
		Tooltip("Games you started from Goggles, most recent first").
		OnClick(func() { l.order.Set(byRecentlyPlayed) })
}

// cover shows a game's cover, or its tile art until the box art is known.
func cover(t *tile) {
	ui.DynamicOn(t.cover.Get, func(u string) {
		if u != "" {
			netimage.Image(u, netimage.Options{MaxSide: coverSide, Placeholder: raised}).
				Style(coverImage)
		}
	})
}

// cell is a game in the grid: its cover with what is going on with it, its title and platforms.
func (l *libraryModel) cell(t *tile, _ ui.ListRow) {
	ui.Column().Style(tileCell).Tooltip(t.Title).OnClick(func() { l.open(t) }).Children(func() {
		ui.Box().Style(coverBox).Children(func() {
			cover(t)
			ui.Show(func() bool { return l.isInstalled(t.ID) }, func() {
				badge("Installed", installed).Style(corner(s.Top(8), s.Left(8)))
			})
			ui.Show(func() bool { return l.hasUpdate(t.ID) }, func() {
				badge(
					"Update",
					amber,
				).Style(corner(s.Top(8), s.Right(8))).
					Tooltip("A new version is out")
			})
			ui.Show(t.hidden.Get, func() {
				badge("Hidden", s.Hex("#6B6780")).Style(corner(s.Bottom(8), s.Left(8)))
			})
			// An install carries on after its page closes; this is where it shows.
			ui.Show(func() bool { return l.h.jobs.find(t.ID) != nil }, func() {
				ui.ProgressBar(func() float64 { return jobProgress(l.h.jobs.find(t.ID)) }).
					Style(tileBar)
			})
		})
		ui.Text(t.Title).Style(tileTitle)
		ui.Text(t.details()).Style(small, s.SingleLine(true))
	})
}

// row is a game in the list: trophies, time played, rating and platforms beside its title.
func (l *libraryModel) row(t *tile, _ ui.ListRow) {
	ui.Row().Style(listRow).Tooltip(t.Title).OnClick(func() { l.open(t) }).Children(func() {
		ui.Box().Style(thumb).Children(func() { cover(t) })
		ui.Row().Style(titleColumn).Children(func() {
			ui.Text(t.Title).Style(s.SingleLine(true), s.MinWidth(0))
			ui.Show(func() bool { return l.isInstalled(t.ID) }, func() {
				ui.Text("Installed").Style(small, s.FontSize(10))
			})
			ui.Show(func() bool { return l.hasUpdate(t.ID) }, func() {
				ui.Text("Update").
					Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(amber))
			})
			ui.Show(func() bool { return l.h.jobs.find(t.ID) != nil }, func() {
				ui.ProgressBar(func() float64 { return jobProgress(l.h.jobs.find(t.ID)) }).
					Style(s.Width(80), s.Height(4))
			})
		})
		ui.Text(t.trophies).Style(trophyColumn)
		ui.Text(t.timePlayed).Style(timeColumn)
		ui.Text(stars(t.CommunityRating)).Style(ratingColumn).Tooltip(starsTip(t.CommunityRating))
		ui.Text(platformList(t.Platforms)).Style(platformColumn)
	})
}

// jobProgress is how far a download is, 0 for none.
func jobProgress(j *job) float64 {
	if j == nil {
		return 0
	}
	return j.progress.Get()
}
