package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/angelospanag/goggles/internal/launch"
	"github.com/angelospanag/goggles/internal/settings"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// settingsModel is the Settings screen. Every change is saved and applied at once.
type settingsModel struct {
	h      *home
	search *ui.Signal[string]
	root   *ui.Signal[string]
	// units is the segment chosen: 0 binary, 1 decimal.
	units   *ui.Signal[int]
	keep    *ui.Signal[float64]
	runners *ui.Signal[[]launch.Runner]
	runner  *ui.Signal[string]
}

func newSettings(h *home) *settingsModel {
	prefs := h.app.s.Settings.Load()
	units := 0
	if prefs.SizeUnits == settings.Decimal {
		units = 1
	}
	return &settingsModel{
		h:       h,
		search:  ui.NewSignal(""),
		root:    ui.NewSignal(prefs.Library()),
		units:   ui.NewSignal(units),
		keep:    ui.NewSignal(float64(prefs.SnapshotsToKeep)),
		runners: ui.NewSignalFunc[[]launch.Runner](nil, nil),
		runner:  ui.NewSignal(""),
	}
}

// change saves one change to the settings.
func (m *settingsModel) change(fn func(*settings.Settings)) settings.Settings {
	store := m.h.app.s.Settings
	prefs := store.Load()
	fn(&prefs)
	// Applied for this run even if the file cannot be written.
	saved, _ := store.Save(prefs)
	return saved
}

// keywords are the words each section answers to in the search box, beyond its title.
var keywords = map[string]string{
	"Library folder": "library folder install location path directory games disk drive",
	"Downloads":      "downloads units size speed mib mb gib gb bytes",
	"Appearance":     "appearance theme dark light system colour color mode",
	"Cloud saves":    "cloud saves snapshots backup restore keep",
	"Windows games":  "windows runner crossover wine bottle prefix default",
	"Folders":        "folders logs data files troubleshooting errors",
	"About":          "about version goggles",
}

func (m *settingsModel) matches(section string) bool {
	q := strings.ToLower(strings.TrimSpace(m.search.Get()))
	return q == "" || strings.Contains(strings.ToLower(section), q) ||
		strings.Contains(keywords[section], q)
}

// loadRunners finds the runners when the screen shows, since one may have been installed since.
func (m *settingsModel) loadRunners() {
	if isWindows {
		return
	}
	s, post := m.h.app.s, m.h.post
	go func() {
		runners := launch.FindRunners(s.WinePrefix)
		post(func() {
			m.runners.Set(runners)
			id := ""
			if r := s.Runners.Default(runners); r != nil {
				id = r.ID()
			}
			m.runner.Set(id)
		})
	}()
}

var (
	settingsPage = s.Of(s.Width(s.Fill), s.MaxWidth(760), s.Padding(28, 32, 40, 32), s.Gap(18))
	section      = s.Of(card, s.Gap(10))
	sectionTitle = s.Of(s.FontSize(17), s.FontWeight(s.Bold))
	optionRow    = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.Wrap(true))
)

func (m *settingsModel) view() {
	a, st := m.h.app, m.h.app.s
	ui.Watch(func() bool { return m.h.place.Get() == settingsPlace }, func(shown, _ bool) {
		if shown {
			m.loadRunners()
		}
	})
	ui.Watch(m.units.Get, func(i, _ int) {
		units := settings.Binary
		if i == 1 {
			units = settings.Decimal
		}
		if units != a.units.Peek() {
			a.units.Set(m.change(func(p *settings.Settings) { p.SizeUnits = units }).SizeUnits)
		}
	})
	ui.Watch(a.theme.Get, func(t, _ settings.Theme) {
		if st.Settings.Load().Theme != t {
			m.change(func(p *settings.Settings) { p.Theme = t })
		}
	})
	ui.Watch(m.keep.Get, func(n, _ float64) {
		if int(n) != st.Settings.Load().SnapshotsToKeep {
			m.change(func(p *settings.Settings) { p.SnapshotsToKeep = int(n) })
		}
	})
	ui.Watch(m.runner.Get, func(id, _ string) {
		for _, r := range m.runners.Peek() {
			if r.ID() == id {
				_ = st.Runners.SetDefault(r)
			}
		}
	})

	ui.ScrollView().Style(s.Grow(1)).Children(func() {
		ui.Column().Style(settingsPage).Children(func() {
			ui.Text("Settings").Style(title)
			ui.SearchField(m.search).Placeholder("Search settings").Style(s.MaxWidth(360))
			ui.Show(func() bool {
				for name := range keywords {
					if (name != "Windows games" || !isWindows) && m.matches(name) {
						return false
					}
				}
				return true
			}, func() { ui.Text("No setting mentions that.").Style(muted) })

			m.section("Library folder", m.libraryFolder)
			m.section("Downloads", func() {
				ui.Text("Sizes and speeds").Style(s.FontWeight(s.Semibold))
				ui.Segmented(m.units, "MiB, GiB (1024)", "MB, GB (1000)")
				ui.Text(func() string { return "4 GiB reads as " + a.units.Get().Size(4<<30) }).
					Style(small)
			})
			m.section("Appearance", func() {
				ui.Text("Theme").Style(s.FontWeight(s.Semibold))
				ui.RadioGroup(func() {
					ui.Radio(a.theme, settings.System, "Match the system")
					ui.Radio(a.theme, settings.Dark, "Dark")
					ui.Radio(a.theme, settings.Light, "Light")
				})
				ui.Text("Game pages stay dark, like the art behind them.").Style(small)
			})
			m.section("Cloud saves", func() {
				ui.Text(
					"Before and after every sync that changes anything, Goggles keeps a snapshot of the game's " +
						"saves on this computer. Unchanged files are stored once, so snapshots cost little. Bring one " +
						"back from a game's ⋮ menu with Restore saves.",
				)
				ui.Row().Style(optionRow).Children(func() {
					ui.Text("Snapshots to keep for each game")
					ui.NumberInput(m.keep, 1, 100, 1).Style(s.Width(90)).Label("Snapshots to keep")
					ui.Text("The oldest go first.").Style(small)
				})
				ui.Button("Show snapshots folder").
					OnClick(func() { m.openFolder(st.Saves.Snapshots().Root) })
			})
			if !isWindows {
				m.section("Windows games", m.windowsGames)
			}
			m.section("Folders", func() {
				ui.Text(
					"Logs hold what games printed with Play with logs, each Windows game's setup, the Galaxy " +
						"service, and every problem Goggles showed you. Attach them when reporting a bug.",
				)
				ui.Row().Style(optionRow).Children(func() {
					ui.Button("Show logs").
						OnClick(func() { m.openFolder(filepath.Join(st.Dir, "logs")) })
					ui.Button("Show app data").OnClick(func() { m.openFolder(st.Dir) })
				})
			})
			m.section("About", func() {
				ui.Text("Goggles " + a.version).Style(s.FontWeight(s.Semibold))
				ui.Text("A GOG client of its own: it talks to GOG directly and needs neither Galaxy nor anything " +
					"else installed. Not made or endorsed by GOG.").
					Style(muted)
			})
		})
	})
}

func (m *settingsModel) section(name string, body func()) {
	ui.Show(func() bool { return m.matches(name) }, func() {
		ui.Column().Style(section).Children(func() {
			ui.Text(name).Style(sectionTitle)
			body()
		})
	})
}

func (m *settingsModel) libraryFolder() {
	ui.Text(
		"Where games are installed, and where Goggles looks for them. Games already installed elsewhere stay " +
			"where they are — move the folder yourself to keep them. The command-line harness uses the same folder.",
	)
	ui.Text(m.root).Style(s.Font("Menlo, Consolas, monospace"), s.FontSize(13))
	ui.Row().Style(optionRow).Children(func() {
		ui.Button("Choose…").OnClick(func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent: m.h.app.window, Title: "Library folder", DefaultPath: m.root.Peek(),
				Directory: true, CreateDirectories: true, ButtonLabel: "Use this folder",
			})
			if err == nil && len(paths) == 1 {
				m.setRoot(paths[0])
			}
		})
		ui.Button("Show").OnClick(func() { m.openFolder(m.root.Peek()) })
		ui.Show(func() bool { return m.root.Get() != settings.DefaultLibraryRoot() }, func() {
			ui.Button("Use default").OnClick(func() { m.setRoot(settings.DefaultLibraryRoot()) })
		})
	})
}

// setRoot points the library at another folder. The default is stored as "", so it can move.
func (m *settingsModel) setRoot(root string) {
	if root == "" || root == m.root.Peek() {
		return
	}
	m.root.Set(root)
	chosen := root
	if root == settings.DefaultLibraryRoot() {
		chosen = ""
	}
	m.change(func(p *settings.Settings) { p.LibraryRoot = chosen })
	m.h.library.checks = map[int64]updateCheck{}
	m.h.library.scan()
}

func (m *settingsModel) windowsGames() {
	ui.Text(
		"Windows builds run through a CrossOver bottle or a Wine prefix you already have. Each game remembers " +
			"its own; this is the one a game starts with before you choose.",
	)
	ui.Show(func() bool { return len(m.runners.Get()) > 0 }, func() {
		ui.Row().Style(optionRow).Children(func() {
			ui.Text("Default runner")
			ui.SelectNamed(m.runner, func() []string {
				return append([]string{""}, runnerIDs(m.runners.Get())...)
			}, m.runnerName).Style(s.MinWidth(260)).Label("Default runner")
		})
	}, func() {
		ui.Text("No " + runnerNames + " found. Install it to play Windows games on this computer.").
			Style(muted)
	})
}

func (m *settingsModel) runnerName(id string) string {
	if id == "" {
		return "The last one picked"
	}
	for _, r := range m.runners.Peek() {
		if r.ID() == id {
			return r.Name()
		}
	}
	return id
}

func (m *settingsModel) openFolder(dir string) {
	if err := os.MkdirAll(dir, 0o700); err == nil {
		_ = m.h.app.open(dir)
	}
}

// isWindows says Windows builds run natively, with no runner to choose.
const isWindows = runtime.GOOS == "windows"

// runnerNames are the runners to suggest: launch.FindRunners knows CrossOver only on a Mac.
var runnerNames = func() string {
	if runtime.GOOS == "linux" {
		return "Wine"
	}
	return "CrossOver or Wine"
}()

// runnerIDs returns the ids of rs, which is what a select of runners lists.
func runnerIDs(rs []launch.Runner) []string {
	ids := make([]string, len(rs))
	for i, r := range rs {
		ids[i] = r.ID()
	}
	return ids
}
