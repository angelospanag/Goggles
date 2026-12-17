package desktop

import (
	"cmp"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/angelospanag/goggles/internal/cloudsave"
	"github.com/angelospanag/goggles/internal/gog/catalog"
	"github.com/angelospanag/goggles/internal/launch"
	"github.com/angelospanag/goggles/internal/library"
	"github.com/angelospanag/goggles/internal/linux"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

const (
	// longDescription is how long a description gets before it starts folded, with "Show more".
	longDescription = 420
	// slideInterval is how long each screenshot stays up while the carousel plays.
	slideInterval = 6 * time.Second
)

var (
	backdrop  = s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
	shade     = s.Of(backdrop, s.Background(s.RGBA(20, 18, 28, 0.84)))
	pageBody  = s.Of(s.Width(s.Fill), s.Padding(24, 40, 40, 40), s.Gap(28))
	heroRow   = s.Of(s.Direction(s.Horizontal), s.Gap(40), s.Align(s.Start))
	heroText  = s.Of(s.Grow(3), s.Basis(0), s.MinWidth(0), s.Gap(16))
	heroShots = s.Of(s.Grow(2), s.Basis(0), s.MinWidth(0), s.Gap(10))
	gameTitle = s.Of(s.FontSize(40), s.FontWeight(s.Bold), s.LineHeight(1.1))
	chips     = s.Of(s.Direction(s.Horizontal), s.Wrap(true), s.Gap(8), s.Align(s.Center))
	chip      = s.Of(
		s.Background(s.RGBA(255, 255, 255, 0.2)),
		s.Radius(6),
		s.Padding(5, 12),
		s.FontSize(13),
	)
	actions = s.Of(
		s.Direction(s.Horizontal),
		s.Wrap(true),
		s.Gap(12),
		s.Align(s.Center),
		s.Margin(8, 0, 0, 0),
	)
	action = s.Of(
		s.Height(44),
		s.Padding(0, 22),
		s.FontSize(15),
		s.FontWeight(s.Semibold),
		s.Radius(8),
	)
	square  = s.Of(s.Width(44), s.Height(44), s.FontSize(18), s.Radius(8))
	tabCard = s.Of(
		s.Background(s.RGBA(30, 27, 41, 0.7)),
		s.Radius(12),
		s.Padding(16, 36, 32, 36),
		s.Gap(20),
	)
	twoCols  = s.Of(s.Direction(s.Horizontal), s.Gap(56), s.Align(s.Start))
	halfCol  = s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0))
	fieldRow = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(24), s.Padding(13, 0),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.RGBA(255, 255, 255, 0.15)))
	fieldLabel = s.Of(s.FontSize(15), muted, s.NoShrink(true))
	fieldValue = s.Of(s.FontSize(15), s.Grow(1), s.TextAlign(s.End), s.FontFeatures("-calt"))
	shotBox    = s.Of(s.Width(s.Fill), s.AspectRatio(16.0/9), s.Radius(10), s.Overflow(s.Clip),
		s.Background(s.RGBA(0, 0, 0, 0.25)), s.Cursor(s.CursorPointer))
	shotThumb = s.Of(s.Width(96), s.Height(54), s.Radius(4), s.Overflow(s.Clip), s.BorderWidth(2),
		s.Cursor(s.CursorPointer))
	achievementCard = s.Of(
		s.Direction(s.Horizontal),
		s.Gap(18),
		s.Align(s.Center),
		s.Padding(16, 18),
		s.Radius(
			10,
		),
		s.Background(s.RGBA(40, 36, 54, 0.9)),
		s.Grow(1),
		s.Basis(360),
		s.MaxWidth(560),
	)
	achievementIcon = s.Of(s.Width(72), s.Height(72), s.Radius(8), s.Overflow(s.Clip),
		s.Background(s.RGBA(0, 0, 0, 0.2)), s.NoShrink(true))
	viewerScreen = s.Of(
		backdrop,
		s.Background(s.RGBA(10, 8, 16, 0.95)),
		s.Align(s.Center),
		s.Justify(s.Center),
	)
	round = s.Of(s.Width(48), s.Height(48), s.Radius(999), s.FontSize(22))
)

// field is a label and its value, a row of the Info, Installation and requirements tabs.
func field[V ui.StringValue](label string, value V) {
	ui.Row().Style(fieldRow).Children(func() {
		ui.Text(label).Style(fieldLabel)
		ui.Text(value).Style(fieldValue)
	})
}

// fieldIf is a field shown only while its value says something.
func fieldIf(label string, value *ui.Signal[string]) {
	ui.Show(func() bool { return value.Get() != "" }, func() { field(label, value) })
}

func (p *gamePage) view() {
	c := ui.Current()
	// The carousel moves on while it plays; a choice made by hand gets the full interval.
	ui.Effect(func() {
		if !p.slideshow.Get() || p.viewer.Get() >= 0 || len(p.screenshots.Get()) < 2 {
			return
		}
		p.shot.Get()
		ui.OnCleanup(c.After(slideInterval, p.nextShot))
	})

	// The page is always dark, like the store art behind it, whatever the system theme.
	ui.Themed(darkTheme()).Style(fill, s.Background(pageBackdrop)).Children(func() {
		ui.DynamicOn(p.hero.Get, func(u string) {
			if u == "" {
				cover(p.t)
				return
			}
			netimage.Image(u, netimage.Options{Placeholder: pageBackdrop, MaxSide: 2560}).
				Style(backdrop)
		})
		ui.Box().Style(shade)
		ui.ScrollView().Style(fill).Children(func() {
			ui.Column().Style(pageBody).Children(func() {
				ui.Button("←").Tooltip("Back to library").Label("Back to library").Style(square).
					OnClick(p.h.library.closePage)
				ui.Row().Style(heroRow).Children(func() {
					ui.Column().Style(heroText).Children(p.heroText)
					ui.Show(func() bool { return len(p.screenshots.Get()) > 0 }, func() {
						ui.Column().Style(heroShots).Children(p.carousel)
					})
				})
				ui.Column().Style(tabCard).Children(func() {
					ui.Tabs(
						p.tab,
						"Info",
						"Installation",
						"Achievements",
						"System requirements",
						"Extras",
					)
					ui.TabPanels(
						p.tab,
						p.infoTab,
						p.installationTab,
						p.achievementsTab,
						p.requirementsTab,
						p.extrasTab,
					)
				})
			})
		})
		ui.Show(func() bool { return p.viewer.Get() >= 0 }, p.viewerView)
		ui.Dialog(p.restoring, p.restoreDialog)
	})
}

func (p *gamePage) heroText() {
	c := ui.Current()
	ui.Text(p.t.Title).Style(gameTitle)
	ui.Row().Style(chips).Children(func() {
		ui.Text(platformName(p.os)).
			Style(chip, s.Background(s.RGBA(20, 18, 28, 0.9)), s.FontWeight(s.Semibold))
		ui.For(
			p.genres,
			func(g string) string { return g },
			func(g string) { ui.Text(g).Style(chip) },
		)
		if r := p.t.CommunityRating; r > 0 {
			ui.Text(stars(r)).Tooltip(starsTip(r))
		}
	})
	ui.Show(func() bool { return p.description.Get() != "" }, func() {
		long := func() bool { return len(p.description.Get()) > longDescription }
		ui.Text(p.description).Style(s.FontSize(15), s.LineHeight(1.45), s.Dynamic(func() s.Attr {
			if long() && !p.expanded.Get() {
				return s.MaxLines(5)
			}
			return s.Attr{}
		}))
		ui.Show(long, func() {
			ui.Button(func() string {
				if p.expanded.Get() {
					return "Show less"
				}
				return "Show more"
			}).OnClick(func() { p.expanded.Set(!p.expanded.Peek()) })
		})
	})
	p.actions(c)
	p.status(c)
}

// actions are Play when it can; otherwise Install, or the download's controls.
func (p *gamePage) actions(c *ui.Context) {
	j := p.job
	ui.Row().Style(actions).Children(func() {
		ui.Show(p.canPlay, func() {
			ui.PrimaryButton("▶  Play").Style(action).OnClick(func() { p.play(false) })
		})
		ui.Show(func() bool { return p.update.Get() != nil && j() == nil }, func() {
			ui.PrimaryButton("⟳  Update").
				Style(action).
				Tooltip("Download only what changed in the new version").
				Disabled(p.resolving).
				OnClick(p.updateGame)
		})
		ui.Show(func() bool { return !p.installed() && j() == nil }, func() {
			ui.PrimaryButton("Install").Style(action).
				Disabled(func() bool { return p.build.Get() == nil }).OnClick(p.install)
			if choosable(p.h.app.goos, p.t.Platforms) {
				p.platformPicker()
			}
		})
		ui.Show(func() bool { return j() != nil }, func() {
			ui.Show(func() bool { return j() != nil && j().state.Get() == paused }, func() {
				ui.PrimaryButton("▶  Resume").Style(action).OnClick(func() { p.h.jobs.resume(j()) })
			}, func() {
				ui.Button("❚❚  Pause").Style(action).OnClick(func() { p.h.jobs.pause(j()) })
			})
			ui.Button("Cancel").Style(action).
				Tooltip("Stop and leave the queue; the files stay, and installing again picks up from them").
				OnClick(func() { p.h.jobs.cancelJob(j()) })
		})
		ui.Show(p.canPlay, func() {
			ui.Button("≣  Play with logs").Style(action).
				Tooltip("Start the game and keep everything it prints in a log file").
				OnClick(func() { p.play(true) })
		})
		ui.MenuButton("⋮", func(m *ui.Menu) { p.moreMenu(c, m) }).Style(square).Label("More")
		if p.needsRunner() {
			p.runnerButton()
		}
		ui.Button(func() string {
			if p.favourite.Get() {
				return "♥"
			}
			return "♡"
		}).Style(square).Label("Favourite").Tooltip(func() string {
			if p.favourite.Get() {
				return "Remove from favourites"
			}
			return "Add to favourites"
		}).OnClick(p.toggleFavourite)
	})
}

func (p *gamePage) moreMenu(c *ui.Context, m *ui.Menu) {
	installedNow, path := ui.Untrack(p.installed), p.path.Peek()
	busy := p.h.jobs.queue.Peek() != nil && ui.Untrack(p.job) != nil
	if installedNow {
		m.Item("Verify and repair").Disabled(busy).OnClick(p.install)
		m.Item("Show in file manager").OnClick(func() { p.h.app.reveal(path) })
	}
	switch folders := p.folders.Peek(); len(folders) {
	case 0:
	case 1:
		m.Item("Open save folder").
			Tooltip(folders[0].Dir).
			OnClick(func() { p.openSaves(folders[0].Dir) })
	default:
		m.Submenu("Save folders", func(sub *ui.Menu) {
			for _, f := range folders {
				sub.Item(f.Name).Tooltip(f.Dir).OnClick(func() { p.openSaves(f.Dir) })
			}
		})
	}
	if _, ok := p.saveRequest(cloudsave.Ask); ok {
		m.Item("Restore saves…").OnClick(p.openRestore)
	}
	if p.hasLog.Peek() {
		m.Item("Open last log").OnClick(func() { _ = p.h.app.open(p.logPath()) })
	}
	if installedNow {
		m.Item("Uninstall…").Danger().Disabled(busy).OnClick(func() { p.uninstall.Set(true) })
	}
	hide := "Hide from library"
	if p.t.hidden.Peek() {
		hide = "Show in library"
	}
	m.Item(hide).OnClick(p.toggleHidden)
	m.Separator()
	if p.t.Slug != "" {
		m.Item("Store page").OnClick(func() { c.OpenURL("https://www.gog.com/game/" + p.t.Slug) })
	}
	if forum := p.forum.Peek(); forum != "" {
		m.Item("Forum").OnClick(func() { c.OpenURL(forum) })
	}
}

// openSaves opens a save folder, rather than revealing it in its parent.
func (p *gamePage) openSaves(dir string) {
	if _, err := os.Stat(dir); err != nil {
		p.err.Set("No saves yet: " + dir + " appears once the game first saves.")
		return
	}
	p.err.Set("")
	_ = p.h.app.open(dir)
}

// platformPicker picks which version Install gets, on Linux, where either plays.
func (p *gamePage) platformPicker() {
	choice := ui.NewSignal(p.os)
	ui.Watch(choice.Get, func(os, prev string) {
		if os != prev && os != p.os {
			// After this event, as it replaces the page the picker is on.
			p.h.post(func() { p.h.library.choosePlatform(p.t, os) })
		}
	})
	ui.SelectNamed(choice, []string{"linux", "windows"}, platformName).Label("Version to install")
}

// runnerButton picks what a Windows build runs with.
func (p *gamePage) runnerButton() {
	open := ui.NewSignal(false)
	anchor := ui.Button("⚙").
		Style(square).
		Label("How this game runs").
		Tooltip("How this game runs").
		OnClick(func() { open.Set(true) })
	ui.Popover(anchor, open, func(ui.Element) {
		ui.Column().Style(s.Gap(8), s.MinWidth(260)).Children(func() {
			ui.Text("RUN WITH").Style(overline)
			ui.Show(func() bool { return len(p.runners.Get()) > 0 }, func() {
				choice := ui.NewSignal(p.runnerID.Peek())
				ui.Watch(choice.Get, func(id, prev string) {
					if id != prev && id != p.runnerID.Peek() {
						p.chooseRunner(id)
					}
				})
				ui.SelectNamed(choice, func() []string {
					return runnerIDs(p.runners.Get())
				}, func(id string) string {
					for _, r := range p.runners.Peek() {
						if r.ID() == id {
							return r.Name()
						}
					}
					return id
				}).Label("Runner")
			}, func() {
				ui.Text("Install " + runnerNames + " to play Windows games on this computer.").
					Style(muted)
			})
		})
	})
}

// rosettaWarning says when the game needs Rosetta and the Mac lacks it: failing, the game itself
// only says "Bad CPU type".
func (p *gamePage) rosettaWarning() string {
	t := p.target.Get()
	if t == nil || p.rosettaOK {
		return ""
	}
	runner := p.runner()
	if p.needsRunner() && runner == nil || !launch.NeedsRosetta(*t, runner) {
		return ""
	}
	if p.needsRunner() {
		return "CrossOver and Wine run on Intel code, which this Mac needs Rosetta for, and Rosetta is not installed."
	}
	return "This game is built for Intel Macs only, which needs Rosetta, and Rosetta is not installed."
}

// status is everything under the actions: what is happening and what needs an answer.
func (p *gamePage) status(c *ui.Context) {
	j, saves := p.job, p.h.saves.of(p.t.ID)
	ui.Show(p.resolving.Get, func() { ui.ProgressBar(-1.0).Style(s.Height(3)) })
	ui.Show(func() bool { return p.update.Get() != nil }, func() {
		ui.Text(func() string { return "A new version is out: " + latestVersion(p.update.Get()) }).
			Style(small)
	})
	ui.Show(func() bool { return p.needsRunner() && len(p.runners.Get()) == 0 }, func() {
		ui.Text("This is a Windows game. Install " + runnerNames + " to play it on this computer.")
	})
	ui.Show(func() bool { return p.rosettaWarning() != "" }, func() {
		ui.Column().Style(warningBox).Children(func() {
			ui.Text(p.rosettaWarning).Style(s.FontWeight(s.Semibold))
			ui.Text("Install it from Terminal with " + launch.RosettaInstallCommand).Style(small)
			ui.Button("Copy the command").OnClick(func() {
				c.WriteClipboard(launch.RosettaInstallCommand)
				p.note.Set("Copied. Paste it into Terminal; macOS asks to confirm.")
			})
		})
	})
	// Uninstalling is destructive, so it asks first.
	ui.Show(p.uninstall.Get, func() {
		ui.Text(func() string {
			if size := p.size.Get(); size != "" {
				return "Delete this install? " + size + " will be freed."
			}
			return "Delete this install?"
		})
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Button("Delete").OnClick(p.remove)
			ui.Button("Keep").OnClick(func() { p.uninstall.Set(false) })
		})
	})
	ui.Show(func() bool { return j() != nil }, func() {
		ui.ProgressBar(func() float64 { return jobProgress(j()) }).Style(s.Height(6))
		ui.Row().Style(s.Gap(12)).Children(func() {
			ui.Text(func() string {
				if jb := j(); jb != nil {
					return jb.text.Get()
				}
				return ""
			}).Style(small, s.Grow(1))
			ui.Text(func() string {
				if jb := j(); jb != nil {
					return jb.speed.Get()
				}
				return ""
			}).Style(small, s.FontWeight(s.Semibold))
		})
	})
	ui.Show(
		func() bool { return j() == nil && p.note.Get() != "" },
		func() { ui.Text(p.note).Style(small) },
	)
	ui.Show(func() bool { return p.err.Get() != "" }, func() { ui.Text(p.err).Style(errorText) })

	// Cloud saves sync around Play. A conflict holds the game back until a side is chosen.
	canSync := func() bool { _, ok := p.saveRequest(cloudsave.Ask); return ok }
	ui.Show(canSync, func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("☁").Style(muted)
			ui.Text(func() string {
				if st := saves.status.Get(); st != "" {
					return st
				}
				return "Saves sync with GOG when you play"
			}).Style(small, s.Grow(1))
			ui.Show(func() bool { return !saves.syncing.Get() }, func() {
				ui.Button("Sync now").OnClick(func() { p.syncSaves(cloudsave.Ask) })
			}, func() { ui.Spinner() })
			ui.Show(func() bool { return len(p.folders.Get()) == 1 }, func() {
				ui.Button("Open folder").OnClick(func() { p.openSaves(p.folders.Peek()[0].Dir) })
			})
		})
		ui.Show(saves.conflict.Get, func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("Keep this computer's").Disabled(saves.syncing).
					Tooltip("Upload the saves on this computer, replacing the cloud's").
					OnClick(func() { p.syncSaves(cloudsave.KeepLocal) })
				ui.Button("Keep the cloud's").Disabled(saves.syncing).
					Tooltip("Download the cloud's saves; what they replace is kept in a snapshot first").
					OnClick(func() { p.syncSaves(cloudsave.KeepCloud) })
			})
		})
	})
}

// carousel is one screenshot large, the rest as thumbnails underneath.
func (p *gamePage) carousel() {
	ui.Box().Style(shotBox).Tooltip("View full size").Role(ui.RoleButton).OnClick(p.openViewer).
		Children(func() {
			ui.DynamicOn(func() string {
				shots, i := p.screenshots.Get(), p.shot.Get()
				if i >= len(shots) {
					return ""
				}
				return shots[i].At(catalog.Large)
			}, func(u string) {
				if u != "" {
					netimage.Image(u, netimage.Options{MaxSide: 1600}).Style(coverImage)
				}
			})
			ui.Button(func() string {
				if p.slideshow.Get() {
					return "❚❚"
				}
				return "▶"
			}).Label("Slideshow").Tooltip(func() string {
				if p.slideshow.Get() {
					return "Pause"
				}
				return "Play slideshow"
			}).Style(corner(s.Right(10), s.Bottom(10))).OnClick(func() { p.slideshow.Set(!p.slideshow.Peek()) })
		})
	ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
		ui.For(func() []int {
			n := make([]int, len(p.screenshots.Get()))
			for i := range n {
				n[i] = i
			}
			return n
		}, func(i int) int { return i }, func(i int) {
			ui.Box().Role(ui.RoleButton).Label("Screenshot "+strconv.Itoa(i+1)).
				Style(shotThumb, s.Dynamic(func() s.Attr {
					if p.shot.Get() == i {
						return s.BorderColor(s.Palette.Accent)
					}
					return s.BorderColor(s.RGBA(255, 255, 255, 0.2))
				})).
				OnClick(func() { p.shot.Set(i) }).
				Children(func() {
					netimage.Image(p.screenshots.Peek()[i].At(catalog.Card), netimage.Options{MaxSide: 300}).
						Style(coverImage)
				})
		})
	})
}

// viewerView shows a screenshot full-window, at the largest size GOG offers.
func (p *gamePage) viewerView() {
	ui.Box().Style(viewerScreen).Focusable().AutoFocus().Label("Screenshot viewer").
		OnClick(p.closeViewer).
		OnKey(func(e ui.KeyEvent) bool {
			switch e.Key {
			case ui.KeyEscape:
				p.closeViewer()
			case ui.KeyLeft:
				p.stepViewer(-1)
			case ui.KeyRight:
				p.stepViewer(1)
			default:
				return false
			}
			return true
		}).
		Children(func() {
			ui.DynamicOn(func() string {
				shots, i := p.screenshots.Get(), p.viewer.Get()
				if i < 0 || i >= len(shots) {
					return ""
				}
				return shots[i].At(catalog.Large)
			}, func(u string) {
				if u != "" {
					netimage.Image(u, netimage.Options{Fit: ui.Contain, MaxSide: 1600}).
						Style(s.Width(s.Fill), s.Height(s.Fill)).PassThrough(true)
				}
			})
			ui.Button("‹").
				Label("Previous").
				Tooltip("Previous (←)").
				Style(round, corner(s.Left(14))).
				OnClick(func() { p.stepViewer(-1) })
			ui.Button("›").Label("Next").Tooltip("Next (→)").Style(round, corner(s.Right(14))).
				OnClick(func() { p.stepViewer(1) })
			ui.Row().
				Style(corner(s.Top(18), s.Right(18)), s.Gap(14), s.Align(s.Center)).
				Children(func() {
					ui.Text(func() string {
						return fmt.Sprintf("%d / %d", p.viewer.Get()+1, len(p.screenshots.Get()))
					}).Style(muted)
					ui.Button("✕").
						Label("Close").
						Tooltip("Close (Esc)").
						Style(round).
						OnClick(p.closeViewer)
				})
		})
}

func (p *gamePage) infoTab() {
	ui.Row().Style(twoCols).Children(func() {
		ui.Column().Style(halfCol).Children(func() {
			ui.Text("Details").Style(heading)
			fieldIf("Developer", p.developer)
			fieldIf("Publisher", p.publisher)
			fieldIf("Release date", p.released)
			ui.Show(p.installed, func() { field("Installed platform", platformName(p.os)) })
			field("Time played", func() string {
				if st := p.stats.Get(); st != nil && st.HasPlaytime {
					return timePlayed(st.PlaytimeMinutes)
				}
				return "Never"
			})
			field(
				"Last played",
				func() string { return cmp.Or(p.lastPlayed.Get(), "Not from Goggles yet") },
			)
			fieldIf("Features", p.features)
		})
		ui.Column().Style(halfCol, s.Gap(12)).Children(func() {
			ui.Text("Recent achievements").Style(heading)
			ui.Show(p.activity.Get, func() { ui.Text("Loading…").Style(muted) })
			days := ui.NewMemoFunc(
				func() []activityDay { return activity(p.stats.Get(), time.Now()) },
				nil,
			)
			ui.Show(func() bool { return !p.activity.Get() && len(days.Get()) == 0 }, func() {
				ui.Text("No achievements unlocked yet.").Style(muted)
			})
			ui.For(days, func(d activityDay) string { return d.day }, func(d activityDay) {
				ui.Column().Style(s.Gap(8), s.Margin(0, 0, 16, 0)).Children(func() {
					ui.Text(d.summary + " · " + d.ago)
					ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
						for _, a := range d.achievements {
							ui.Box().
								Style(s.Width(48), s.Height(48), s.Radius(6), s.Overflow(s.Clip)).
								Tooltip(a.name).
								Children(func() {
									if a.icon != "" {
										netimage.Image(a.icon, netimage.Options{MaxSide: 144}).
											Style(coverImage)
									}
								})
						}
					})
				})
			})
		})
	})
}

func (p *gamePage) installationTab() {
	units := p.h.app.units
	ui.Row().Style(twoCols).Children(func() {
		ui.Column().Style(halfCol).Children(func() {
			field("Size", func() string {
				if size := p.size.Get(); size != "" {
					return size
				}
				if b := p.build.Get(); b != nil && p.os != linux.Platform {
					return units.Get().Size(b.Size()) + " when installed"
				}
				if p.os == linux.Platform {
					return "Known once unpacked"
				}
				return "…"
			})
			field("Download", func() string {
				b := p.build.Get()
				if b == nil {
					return "…"
				}
				return units.Get().Size(b.DownloadSize()) + " · " + plural(len(b.Files), "file")
			})
			field("Version", func() string {
				if b := p.build.Get(); b != nil {
					return cmp.Or(b.VersionName, "—")
				}
				return "—"
			})
			ui.Show(func() bool { return p.build.Get() != nil }, func() {
				field("Build", func() string { return p.build.Get().ID })
			})
			ui.Show(func() bool { return p.path.Get() != "" }, func() {
				ui.Row().Style(fieldRow).Children(func() {
					ui.Text("Install path").Style(fieldLabel)
					ui.Text(p.path).Style(fieldValue).Tooltip(p.path)
					ui.Show(p.installed, func() {
						ui.Button("Show").OnClick(func() { p.h.app.reveal(p.path.Peek()) })
					})
				})
			})
		})
		ui.Column().Style(halfCol).Children(func() {
			field("Platform", platformName(p.os))
			field("Status", func() string {
				if p.installed() {
					return "Installed"
				}
				return "Not installed"
			})
			ui.Show(func() bool { return p.runner() != nil }, func() {
				field("Runs with", func() string {
					if _, ok := p.runner().(launch.CrossOver); ok {
						return "CrossOver"
					}
					return "Wine"
				})
				ui.Row().Style(fieldRow).Children(func() {
					ui.Text(func() string {
						if _, ok := p.runner().(launch.CrossOver); ok {
							return "CrossOver bottle"
						}
						return "Wine prefix"
					}).Style(fieldLabel)
					ui.Text(func() string {
						if r := p.runner(); r != nil {
							return r.Prefix()
						}
						return ""
					}).Style(fieldValue)
				})
			})
			ui.Show(p.canPlay, func() {
				field("Starts", func() string {
					if t := p.target.Get(); t != nil {
						return t.Name
					}
					return ""
				})
			})
		})
	})
}

func (p *gamePage) achievementsTab() {
	ui.Column().Style(s.Gap(16)).Children(func() {
		ui.Show(
			func() bool { st := p.stats.Get(); return st != nil && st.AchievementsTotal > 0 },
			func() {
				ui.Text(func() string {
					st := p.stats.Get()
					return fmt.Sprintf(
						"%d of %d unlocked",
						st.AchievementsUnlocked,
						st.AchievementsTotal,
					)
				}).Style(s.FontSize(15))
			},
		)
		ui.Show(p.activity.Get, func() { ui.Text("Loading…").Style(muted) })
		ui.Show(
			func() bool { st := p.stats.Get(); return !p.activity.Get() && (st == nil || len(st.All) == 0) },
			func() {
				ui.Text("This game has no achievements.").Style(muted)
			},
		)
		ui.Row().Style(s.Wrap(true), s.Gap(16), s.Align(s.Stretch)).Children(func() {
			ui.DynamicOn(p.stats.Get, func(st *library.Stats) {
				if st == nil {
					return
				}
				now := time.Now()
				for _, a := range st.All {
					unlocked := !a.UnlockedAt.IsZero()
					// A secret achievement stays secret until it is unlocked: its name would spoil it.
					secret := !unlocked && !a.Visible
					opacity := s.Opacity(1.0)
					if !unlocked {
						opacity = s.Opacity(0.45)
					}
					ui.Row().Style(achievementCard, opacity).Children(func() {
						ui.Box().Style(achievementIcon).Children(func() {
							icon := a.ImageURLLocked
							if unlocked {
								icon = a.ImageURLUnlocked
							}
							if icon != "" && !secret {
								netimage.Image(icon, netimage.Options{MaxSide: 216}).
									Style(coverImage)
							}
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
							when := ""
							if unlocked {
								when = "unlocked " + ago(a.UnlockedAt, now)
							}
							if secret {
								ui.Text("Hidden achievement").
									Style(s.FontSize(16), s.FontWeight(s.Semibold), s.Italic(true))
							} else {
								ui.Text(cmp.Or(a.Name, a.Key)).
									Style(s.FontSize(16), s.FontWeight(s.Semibold))
								if a.Description != "" {
									ui.Text(a.Description).Style(muted)
								}
							}
							if note := joinNonEmpty(
								rarity(a.RarityLevel, a.Rarity),
								when,
							); note != "" {
								ui.Text(note).Style(small, s.FontSize(14))
							}
						})
					})
				}
			})
		})
	})
}

func (p *gamePage) requirementsTab() {
	ui.Column().Style(s.Gap(24)).Children(func() {
		ui.Show(p.catalog.Get, func() { ui.Text("Loading…").Style(muted) })
		ui.Show(func() bool { return !p.catalog.Get() && len(p.requirement.Get()) == 0 }, func() {
			ui.Text("GOG lists no system requirements for " + platformName(p.os)).Style(muted)
		})
		ui.For(
			p.requirement,
			func(r catalog.RequirementSet) string { return r.Type },
			func(r catalog.RequirementSet) {
				ui.Column().Children(func() {
					ui.Text(requirementTitle(r.Type)).Style(heading)
					for _, item := range r.Items {
						field(item.Name, item.Value)
					}
				})
			},
		)
	})
}

func (p *gamePage) extrasTab() {
	ui.Column().Style(s.Gap(16)).Children(func() {
		ui.Show(p.details.Get, func() { ui.Text("Loading…").Style(muted) })
		ui.Show(func() bool { return len(p.dlcs.Get()) > 0 }, func() {
			ui.Text("Owned DLC").Style(heading)
			ui.For(p.dlcs, func(d string) string { return d }, func(d string) {
				ui.Row().Style(fieldRow).Children(func() { ui.Text(d).Style(s.FontSize(15)) })
			})
		})
		ui.Show(func() bool { return len(p.extras.Get()) > 0 }, func() {
			dir := p.extrasDir()
			ui.Text("Goodies").Style(heading)
			ui.Text("Saved to " + dir).Style(small)
			ui.For(p.extras, func(e *extra) *extra { return e }, func(e *extra) {
				ui.Row().Style(fieldRow).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(e.name()).Style(s.FontSize(15))
						ui.Text(e.detail()).Style(small)
						ui.Show(
							func() bool { return e.status.Get() != "" },
							func() { ui.Text(e.status).Style(small) },
						)
					})
					ui.Show(func() bool { return e.saved.Get() != "" }, func() {
						ui.Button("Show").OnClick(func() { p.h.app.reveal(e.saved.Peek()) })
					})
					ui.Button("Download").
						Disabled(e.downloading).
						OnClick(func() { e.download(p.h, dir) })
				})
			})
		})
		ui.Show(
			func() bool { return !p.details.Get() && len(p.extras.Get()) == 0 && len(p.dlcs.Get()) == 0 },
			func() {
				ui.Text("This game has no extras.").Style(muted)
			},
		)
	})
}

// restoreDialog lists the save snapshots, newest first, each restorable after a confirmation.
func (p *gamePage) restoreDialog(ui.Element) {
	units := p.h.app.units.Peek()
	ui.Column().Style(s.Gap(14), s.Width(560), s.MaxHeight(520)).Children(func() {
		ui.Text("Restore saves").Style(s.FontSize(20), s.FontWeight(s.Bold))
		ui.Text("Snapshots of this game's saves on this computer, taken around each sync. Restoring keeps a " +
			"snapshot of what is there now, so it can be undone; the restored files go up to the cloud at the " +
			"next sync.").
			Style(small)
		ui.Show(func() bool { return len(p.snapshots.Get()) == 0 }, func() {
			ui.Text("No snapshots yet. One is taken the first time a sync changes this game's saves.").
				Style(muted)
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.For(
				p.snapshots,
				func(sn cloudsave.Snapshot) string { return sn.ID },
				func(sn cloudsave.Snapshot) {
					ui.Row().Style(fieldRow).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
							ui.Text(snapshotWhen(sn, time.Now())).Style(s.FontWeight(s.Semibold))
							ui.Text(joinNonEmpty(sn.Reason, plural(len(sn.Files), "file"), units.Size(sn.Size()))).
								Style(small)
						})
						ui.Button("Restore…").OnClick(func() { p.pending.Set(&sn) })
					})
				},
			)
		})
		ui.Show(func() bool { return p.pending.Get() != nil }, func() {
			ui.Text(func() string {
				if sn := p.pending.Get(); sn != nil {
					return "Put back the saves from " + snapshotWhen(*sn, time.Now()) + "?"
				}
				return ""
			}).Style(s.FontWeight(s.Semibold))
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.PrimaryButton("Restore").OnClick(p.restore)
				ui.Button("Keep what is there").OnClick(func() { p.pending.Set(nil) })
			})
		})
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			ui.Button("Close").OnClick(func() {
				p.pending.Set(nil)
				p.restoring.Set(false)
			})
		})
	})
}

// snapshotWhen says when a snapshot was taken: "2 days ago · 3 Dec 2026, 21:40".
func snapshotWhen(sn cloudsave.Snapshot, now time.Time) string {
	return ago(sn.TakenAt, now) + " · " + sn.TakenAt.Local().Format("2 Jan 2006, 15:04")
}
