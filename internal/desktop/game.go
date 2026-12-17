package desktop

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/angelospanag/goggles/internal/cloudsave"
	"github.com/angelospanag/goggles/internal/gog/account"
	"github.com/angelospanag/goggles/internal/gog/catalog"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/launch"
	"github.com/angelospanag/goggles/internal/library"
	"github.com/angelospanag/goggles/internal/linux"
	"github.com/angelospanag/goggles/internal/manifest"
	"github.com/angelospanag/goggles/internal/session"
	"github.com/angelospanag/goggles/internal/setup"
	"github.com/egoist/mygo/ui"
)

// language is the one builds are resolved for, and so the one install scripts are applied for.
const language = "en-US"

// The tabs of a game's page.
const (
	infoTab = iota
	installationTab
	achievementsTab
	requirementsTab
	extrasTab
)

// gamePage is a game's page. It lives while it shows; the downloads and syncs it starts outlive it.
type gamePage struct {
	h      *home
	t      *tile
	os     string
	ctx    context.Context
	cancel context.CancelFunc

	tab  *ui.Signal[int]
	hero *ui.Signal[string]

	resolving *ui.Signal[bool]
	build     *ui.Signal[*manifest.Build]
	path      *ui.Signal[string]
	target    *ui.Signal[*launch.Target]
	size      *ui.Signal[string]
	err       *ui.Signal[string]
	// note says what just happened: an uninstall, a setup, where a log goes.
	note   *ui.Signal[string]
	update *ui.Signal[*install.Status]

	runners    *ui.Signal[[]launch.Runner]
	runnerID   *ui.Signal[string]
	rosettaOK  bool
	folders    *ui.Signal[[]cloudsave.Folder]
	uninstall  *ui.Signal[bool]
	favourite  *ui.Signal[bool]
	lastPlayed *ui.Signal[string]
	hasLog     *ui.Signal[bool]

	description *ui.Signal[string]
	expanded    *ui.Signal[bool]
	genres      *ui.Signal[[]string]
	developer   *ui.Signal[string]
	publisher   *ui.Signal[string]
	released    *ui.Signal[string]
	features    *ui.Signal[string]
	requirement *ui.Signal[[]catalog.RequirementSet]
	screenshots *ui.Signal[[]catalog.Screenshot]
	shot        *ui.Signal[int]
	slideshow   *ui.Signal[bool]
	// viewer is the screenshot shown full-window, -1 while it is closed.
	viewer  *ui.Signal[int]
	catalog *ui.Signal[bool]

	extras  *ui.Signal[[]*extra]
	dlcs    *ui.Signal[[]string]
	forum   *ui.Signal[string]
	details *ui.Signal[bool]

	stats    *ui.Signal[*library.Stats]
	activity *ui.Signal[bool]

	restoring *ui.Signal[bool]
	snapshots *ui.Signal[[]cloudsave.Snapshot]
	pending   *ui.Signal[*cloudsave.Snapshot]

	// heroSharp keeps gameDetails' blurrier backdrop from replacing the catalogue's.
	heroSharp bool
}

func newGamePage(h *home, t *tile) *gamePage {
	ctx, cancel := context.WithCancel(h.ctx)
	state := h.app.s.GameState
	last := ""
	if at, ok := state.LastPlayed(t.ID); ok {
		last = ago(at, time.Now())
	}
	p := &gamePage{
		h: h, t: t, os: h.library.platform(t), ctx: ctx, cancel: cancel,
		tab:         ui.NewSignal(infoTab),
		hero:        ui.NewSignal(""),
		resolving:   ui.NewSignal(true),
		build:       ui.NewSignal[*manifest.Build](nil),
		path:        ui.NewSignal(""),
		target:      ui.NewSignal[*launch.Target](nil),
		size:        ui.NewSignal(""),
		err:         ui.NewSignal(""),
		note:        ui.NewSignal(""),
		update:      ui.NewSignal[*install.Status](nil),
		runners:     ui.NewSignalFunc[[]launch.Runner](nil, nil),
		runnerID:    ui.NewSignal(""),
		rosettaOK:   launch.RosettaInstalled(),
		folders:     ui.NewSignalFunc[[]cloudsave.Folder](nil, nil),
		uninstall:   ui.NewSignal(false),
		favourite:   ui.NewSignal(state.Favorite(t.ID)),
		lastPlayed:  ui.NewSignal(last),
		hasLog:      ui.NewSignal(false),
		description: ui.NewSignal(""),
		expanded:    ui.NewSignal(false),
		genres:      ui.NewSignalFunc[[]string](nil, nil),
		developer:   ui.NewSignal(""),
		publisher:   ui.NewSignal(""),
		released:    ui.NewSignal(""),
		features:    ui.NewSignal(""),
		requirement: ui.NewSignalFunc[[]catalog.RequirementSet](nil, nil),
		screenshots: ui.NewSignalFunc[[]catalog.Screenshot](nil, nil),
		shot:        ui.NewSignal(0),
		slideshow:   ui.NewSignal(true),
		viewer:      ui.NewSignal(-1),
		catalog:     ui.NewSignal(true),
		extras:      ui.NewSignalFunc[[]*extra](nil, nil),
		dlcs:        ui.NewSignalFunc[[]string](nil, nil),
		forum:       ui.NewSignal(""),
		details:     ui.NewSignal(true),
		stats:       ui.NewSignal[*library.Stats](nil),
		activity:    ui.NewSignal(true),
		restoring:   ui.NewSignal(false),
		snapshots:   ui.NewSignalFunc[[]cloudsave.Snapshot](nil, nil),
		pending:     ui.NewSignal[*cloudsave.Snapshot](nil),
	}
	if _, err := os.Stat(p.logPath()); err == nil {
		p.hasLog.Set(true)
	}
	return p
}

// close stops what the page loads for itself; installs and syncs carry on.
func (p *gamePage) close() { p.cancel() }

// needsRunner reports whether the build needs CrossOver or Wine: a Windows one, off Windows.
func (p *gamePage) needsRunner() bool { return p.os == "windows" && !isWindows }

// runner returns the runner chosen, or nil. Read in a binding, it follows the choice.
func (p *gamePage) runner() launch.Runner {
	if !p.needsRunner() {
		return nil
	}
	id := p.runnerID.Get()
	for _, r := range p.runners.Get() {
		if r.ID() == id {
			return r
		}
	}
	return nil
}

// job returns the game's download, nil when there is none. Read in a binding, it follows it.
func (p *gamePage) job() *job { return p.h.jobs.find(p.t.ID) }

func (p *gamePage) installed() bool { return p.h.library.isInstalled(p.t.ID) }

// canPlay reports whether Play can start the game.
func (p *gamePage) canPlay() bool {
	return p.installed() && p.target.Get() != nil && (!p.needsRunner() || p.runner() != nil)
}

func (p *gamePage) logPath() string { return p.h.app.s.LogPath(fmt.Sprintf("%d.log", p.t.ID)) }

func (p *gamePage) setupLogPath() string {
	return p.h.app.s.LogPath(fmt.Sprintf("%d-setup.log", p.t.ID))
}

// extrasDir is where goodies are saved: the library holds only what GOG's builds produce.
func (p *gamePage) extrasDir() string {
	home, _ := os.UserHomeDir()
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, p.t.Title)
	return filepath.Join(home, "Downloads", "Goggles", strings.TrimSpace(name))
}

// load fetches what the page shows, each part on its own, so one failing does not hide the rest.
func (p *gamePage) load() {
	p.loadRunners()
	go p.loadCatalog()
	go p.loadDetails()
	go p.loadActivity()
	go p.resolve(p.h.library.owned())
}

// loadRunners finds the runners installed and preselects one; see launch.Preferences.
func (p *gamePage) loadRunners() {
	if !p.needsRunner() {
		return
	}
	s := p.h.app.s
	runners := launch.FindRunners(s.WinePrefix)
	p.runners.Set(runners)
	if r := s.Runners.Choose(p.t.ID, runners); r != nil {
		p.runnerID.Set(r.ID())
	}
}

// chooseRunner remembers the runner picked. Saves live in its prefix, so the save folders change
// too.
func (p *gamePage) chooseRunner(id string) {
	p.runnerID.Set(id)
	if r := p.runner(); r != nil {
		_ = p.h.app.s.Runners.Remember(p.t.ID, r)
	}
	p.loadFolders()
}

// resolve resolves the build so the page can say what installing costs, then looks at the install.
func (p *gamePage) resolve(owned map[int64]bool) {
	if p.linuxOnly() {
		p.h.post(func() {
			p.resolving.Set(false)
			p.note.Set("This game has only a Linux version, which Goggles installs on Linux.")
		})
		return
	}
	s := p.h.app.s
	b, err := resolveBuild(p.ctx, s, p.t.ID, manifest.Options{OS: p.os, Owned: owned})
	var path string
	if err == nil {
		path, err = p.installPath(b)
	}
	p.h.post(func() {
		p.resolving.Set(false)
		if errors.Is(err, linux.ErrNoInstaller) {
			p.note.Set("GOG lists this as working on Linux, but has no Linux installer for it.")
			return
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				p.err.Set(err.Error())
			}
			return
		}
		p.build.Set(&b)
		p.path.Set(path)
		if p.job() == nil && s.Unfinished.Has(p.t.ID, path) {
			p.note.Set("The last install did not finish. Install picks up where it stopped.")
		}
		p.lookAtInstall()
		p.loadFolders()
	})
}

// linuxOnly reports whether the page is about a Linux version this computer cannot run.
func (p *gamePage) linuxOnly() bool {
	return p.os == linux.Platform && p.h.app.goos != linux.Platform
}

// installPath returns where b goes. A Linux version stays where it was installed: its folder is
// named after the title, which GOG can change.
func (p *gamePage) installPath(b manifest.Build) (string, error) {
	lib := install.Library{Root: p.h.app.libraryRoot()}
	if b.Platform == linux.Platform {
		if in, ok := lib.Find(p.t.ID); ok && in.Platform == linux.Platform {
			return in.Path, nil
		}
	}
	return lib.Path(p.t.ID, b.InstallDirectory)
}

// resolveBuild resolves a build, or for Linux the offline installer that stands in for one.
func resolveBuild(
	ctx context.Context,
	s *session.Session,
	productID int64,
	opts manifest.Options,
) (manifest.Build, error) {
	if opts.OS == linux.Platform {
		return s.Installers.Resolve(ctx, productID)
	}
	return s.Manifests.Resolve(ctx, productID, opts)
}

// jobEnded says how the game's download ended and reads the install it left.
func (p *gamePage) jobEnded(j *job) {
	p.note.Set(j.text.Peek())
	p.err.Set(j.err.Peek())
	p.lookAtInstall()
}

// lookAtInstall reads the install's play task and size, and checks for an update. An unfinished
// install offers none of them, whatever is on disk.
func (p *gamePage) lookAtInstall() {
	path, id, s := p.path.Peek(), p.t.ID, p.h.app.s
	if path == "" {
		return
	}
	if s.Unfinished.Has(id, path) {
		p.target.Set(nil)
		p.size.Set("")
		p.update.Set(nil)
		return
	}
	go func() {
		t, err := launch.ResolveInstall(path, id)
		size := install.Size(path)
		var status *install.Status
		if info, ierr := install.ReadInfo(path, id); ierr == nil && info.BuildID != "" {
			st, serr := checkUpdate(p.ctx, s, id, p.os, info.BuildID)
			if serr == nil && st.Available {
				status = &st
			}
		}
		p.h.post(func() {
			if err == nil {
				p.target.Set(&t)
			} else {
				p.target.Set(nil)
			}
			if size > 0 {
				p.size.Set(p.h.app.units.Peek().Size(size))
			} else {
				p.size.Set("")
			}
			p.update.Set(status)
		})
	}()
}

// loadFolders finds where the game keeps its saves, for the ⋮ menu. It needs no token.
func (p *gamePage) loadFolders() {
	b, path := p.build.Peek(), p.path.Peek()
	loc, ok := cloudsave.BuildLocations(p.os, path, p.runner())
	if b == nil || b.ClientID == "" || !ok {
		p.folders.Set(nil)
		return
	}
	syncer := p.h.app.s.Saves
	go func() {
		folders, err := syncer.Folders(p.ctx, b.ClientID, p.os, loc)
		if err != nil {
			folders = nil
		}
		p.h.post(func() { p.folders.Set(folders) })
	}()
}

// saveRequest returns the sync of the game's saves, and false when Goggles cannot sync them: not
// installed, no known prefix, or no Galaxy credentials in the build.
func (p *gamePage) saveRequest(conflicts cloudsave.Choice) (cloudsave.Request, bool) {
	b, path := p.build.Get(), p.path.Get()
	if b == nil || b.ClientID == "" || b.ClientSecret == "" || path == "" || !p.installed() {
		return cloudsave.Request{}, false
	}
	loc, ok := cloudsave.BuildLocations(p.os, path, p.runner())
	if !ok {
		return cloudsave.Request{}, false
	}
	return cloudsave.Request{
		ClientID:     b.ClientID,
		ClientSecret: b.ClientSecret,
		OS:           p.os,
		Locations:    loc,
		Conflicts:    conflicts,
	}, true
}

func (p *gamePage) syncSaves(conflicts cloudsave.Choice) {
	if r, ok := p.saveRequest(conflicts); ok {
		p.h.saves.sync(p.t.ID, r, nil)
	}
}

// install queues the build the page resolved.
func (p *gamePage) install() {
	if b := p.build.Peek(); b != nil && p.path.Peek() != "" {
		p.err.Set("")
		p.note.Set("")
		p.h.jobs.start(p.t.ID, p.t.Title, *b, p.path.Peek(), nil)
	}
}

// updateGame downloads the new build over the installed one, then deletes the files it dropped.
func (p *gamePage) updateGame() {
	status, path := p.update.Peek(), p.path.Peek()
	if status == nil || status.Latest == nil || path == "" {
		return
	}
	p.err.Set("")
	p.resolving.Set(true)
	s, current := p.h.app.s, p.build.Peek()
	opts := manifest.Options{OS: p.os, Owned: p.h.library.owned()}
	root := p.h.app.libraryRoot()
	go func() {
		var next manifest.Build
		var removed []string
		var err error
		if opts.OS == linux.Platform {
			// It knows by itself which files it drops.
			next, err = s.Installers.Resolve(p.ctx, p.t.ID)
		} else {
			next, removed, err = prepareUpdate(
				p.ctx,
				s.Manifests,
				p.t.ID,
				opts,
				*status,
				current,
				root,
				path,
			)
		}
		p.h.post(func() {
			p.resolving.Set(false)
			if err != nil {
				p.err.Set("Could not prepare the update: " + err.Error())
				return
			}
			p.update.Set(nil)
			p.h.library.forgetUpdate(p.t.ID)
			p.h.jobs.start(p.t.ID, p.t.Title, next, path, removed)
		})
	}()
}

// prepareUpdate resolves the new build and what the installed one has that it does not.
func prepareUpdate(
	ctx context.Context,
	r *manifest.Resolver,
	productID int64,
	opts manifest.Options,
	status install.Status,
	current *manifest.Build,
	root, path string,
) (manifest.Build, []string, error) {
	var next manifest.Build
	if current != nil && current.ID == status.Latest.BuildID {
		next = *current
	} else {
		o := opts
		o.BuildID = status.Latest.BuildID
		var err error
		if next, err = r.Resolve(ctx, productID, o); err != nil {
			return manifest.Build{}, nil, err
		}
	}
	// Updating in place only makes sense where the new build expects to be.
	if dest, err := (install.Library{Root: root}).Path(
		productID,
		next.InstallDirectory,
	); err != nil ||
		dest != path {
		return manifest.Build{}, nil, fmt.Errorf(
			"this update installs to %q rather than where the game is now; uninstall and install it again instead",
			next.InstallDirectory,
		)
	}
	// An installed build GOG no longer lists still updates, leaving behind the files only it had.
	o := opts
	o.BuildID = status.Installed
	installed, err := r.Resolve(ctx, productID, o)
	if err != nil {
		return next, nil, nil
	}
	return next, install.Compare(installed, next).Removed, nil
}

// play sets the game up, syncs its saves and starts it. A conflict stops it, since the game would
// overwrite one side; a sync that fails, as offline, does not.
func (p *gamePage) play(withLog bool) {
	target, runner, path := p.target.Peek(), p.runner(), p.path.Peek()
	if target == nil {
		return
	}
	logPath := ""
	if withLog {
		logPath = p.logPath()
	}
	p.err.Set("")
	go func() {
		p.setUp(runner, path)
		p.h.post(func() {
			r, ok := p.saveRequest(cloudsave.Ask)
			if !ok {
				p.start(*target, runner, logPath, nil)
				return
			}
			p.h.saves.sync(p.t.ID, r, func(synced bool) {
				if !synced && p.h.saves.of(p.t.ID).conflict.Peek() {
					return
				}
				p.start(*target, runner, logPath, &r)
			})
		})
	}()
}

func (p *gamePage) start(
	t launch.Target,
	runner launch.Runner,
	logPath string,
	saves *cloudsave.Request,
) {
	s := p.h.app.s
	go func() {
		// Before the game: its Galaxy SDK connects early and soon gives up.
		s.Galaxy.Start()
		proc, err := launch.Start(t, runner, logPath)
		p.h.post(func() {
			if err != nil {
				p.err.Set("Could not start the game: " + err.Error())
				log := ""
				if _, serr := os.Stat(logPath); logPath != "" && serr == nil {
					log = logPath
				}
				p.h.app.problems.reportError(p.t.Title+" would not start", err, log)
				return
			}
			p.h.sessions.watch(p.t.ID, proc, saves)
			_ = s.GameState.RecordPlayed(p.t.ID)
			p.lastPlayed.Set(ago(time.Now(), time.Now()))
			p.h.library.changedLocally()
			if logPath != "" {
				p.hasLog.Set(true)
				p.note.Set("Logging to " + logPath)
			}
		})
	}()
}

// setUp applies a Windows build's install script if its environment has not had it. Problems show
// but do not stop the game. It runs off the main thread.
func (p *gamePage) setUp(runner launch.Runner, path string) {
	env := setup.For(p.os, runner)
	if env == nil || path == "" {
		return
	}
	var log bytes.Buffer
	report, err := p.h.app.s.Setup.Install(p.ctx, p.t.ID, path, language, env, &syncWriter{w: &log})
	if err == nil && !report.Ran {
		return
	}
	logPath := p.setupLogPath()
	_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
	_ = os.WriteFile(logPath, log.Bytes(), 0o600)
	p.h.post(func() {
		switch {
		case err != nil:
			p.err.Set("Could not set up the game: " + err.Error())
			p.h.app.problems.reportError(p.t.Title+" could not be set up", err, logPath)
		case len(report.Problems) == 0:
			name := "Windows"
			if runner != nil {
				name = runner.Name()
			}
			p.note.Set("Set up in " + name)
		default:
			p.note.Set(
				fmt.Sprintf(
					"Set up, but %s did not work. See %s",
					plural(len(report.Problems), "step"),
					logPath,
				),
			)
		}
	})
}

// syncWriter serialises writes: helper programs' output arrives from other goroutines.
type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (w *syncWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(b)
}

// remove uninstalls the game. The script's uninstall steps read the install, so they go first, and
// failing does not stop the rest.
func (p *gamePage) remove() {
	p.uninstall.Set(false)
	path := p.path.Peek()
	if path == "" {
		return
	}
	s, root, id := p.h.app.s, p.h.app.libraryRoot(), p.t.ID
	env := setup.For(p.os, p.runner())
	go func() {
		_, _ = s.Setup.Uninstall(p.ctx, id, path, language, env, nil)
		result, err := install.Uninstall(root, path, id)
		// A Linux version keeps no such record: one there is for an unfinished Windows build.
		if err == nil && p.os != linux.Platform {
			err = s.Unfinished.Clear(id)
		}
		p.h.post(func() {
			if err != nil {
				p.err.Set("Could not uninstall: " + err.Error())
				return
			}
			p.target.Set(nil)
			p.size.Set("")
			p.update.Set(nil)
			if result.Removed {
				p.note.Set("Uninstalled — freed " + p.h.app.units.Peek().Size(result.BytesFreed))
			} else {
				p.note.Set("Nothing to remove")
			}
			p.h.library.scan()
		})
	}()
}

func (p *gamePage) toggleFavourite() {
	on := !p.favourite.Peek()
	p.favourite.Set(on)
	_ = p.h.app.s.GameState.SetFavorite(p.t.ID, on)
	p.h.library.changedLocally()
}

// toggleHidden hides or shows the game here; GOG's endpoint for it is undocumented.
func (p *gamePage) toggleHidden() {
	hidden := !p.t.hidden.Peek()
	p.t.hidden.Set(hidden)
	_ = p.h.app.s.GameState.SetHidden(p.t.ID, hidden, p.t.Hidden)
	p.h.library.changedLocally()
}

// openRestore lists the snapshots of the game's saves for Restore saves.
func (p *gamePage) openRestore() {
	p.pending.Set(nil)
	r, ok := p.saveRequest(cloudsave.Ask)
	user, uok := p.h.userIDString()
	if ok && uok {
		p.snapshots.Set(p.h.saves.snapshots(r, user))
	} else {
		p.snapshots.Set(nil)
	}
	p.restoring.Set(true)
}

func (p *gamePage) restore() {
	snap := p.pending.Peek()
	r, ok := p.saveRequest(cloudsave.Ask)
	user, uok := p.h.userIDString()
	p.pending.Set(nil)
	p.restoring.Set(false)
	if snap != nil && ok && uok {
		p.h.saves.restore(p.t.ID, r, user, *snap)
	}
}

// refreshActivity reads achievements and play time again, after the game was played.
func (p *gamePage) refreshActivity() { go p.loadActivity() }

// loadActivity fetches achievements and play time. The page works without them.
func (p *gamePage) loadActivity() {
	userID, ok := p.h.userID()
	if !ok {
		p.h.post(func() { p.activity.Set(false) })
		return
	}
	st := p.h.app.s.Stats.Get(p.ctx, p.t.ID, userID)
	p.h.post(func() {
		p.activity.Set(false)
		p.stats.Set(&st)
	})
}

// loadDetails fetches gameDetails: the backdrop, the goodies, owned DLC and the forum link.
func (p *gamePage) loadDetails() {
	d, err := p.h.app.s.Account.GameDetails(p.ctx, p.t.ID)
	var extras []*extra
	var dlcs []string
	if err == nil {
		extras = appendExtras(extras, d.Extras, "")
		for _, dlc := range d.DLCs {
			if dlc.Title != "" {
				dlcs = append(dlcs, dlc.Title)
			}
			extras = appendExtras(extras, dlc.Extras, dlc.Title)
		}
	}
	p.h.post(func() {
		p.details.Set(false)
		if err != nil {
			return
		}
		p.extras.Set(extras)
		p.dlcs.Set(dlcs)
		p.forum.Set(gogLink(d.ForumLink))
		// GOG's image addresses have no extension; without one its CDN answers 404.
		if bg := d.BackgroundImage; bg != "" && !p.heroSharp {
			p.hero.Set(absoluteURL(bg) + ".jpg")
		}
	})
}

// loadCatalog fetches the store's description, people, genres, screenshots and requirements.
func (p *gamePage) loadCatalog() {
	product, err := p.h.app.s.Catalog.Product(p.ctx, p.t.ID, language)
	p.h.post(func() {
		p.catalog.Set(false)
		if err != nil {
			return
		}
		// Galaxy's own background is the same art as gameDetails' but far less compressed.
		if product.BackgroundImage != "" {
			p.heroSharp = true
			p.hero.Set(product.BackgroundImage)
		}
		p.description.Set(product.Description)
		p.genres.Set(product.Genres)
		p.developer.Set(strings.Join(product.Developers, ", "))
		p.publisher.Set(product.Publisher)
		p.features.Set(strings.Join(product.Features, ", "))
		// Not converted to local time: the store shows the publisher's calendar day.
		if !product.ReleasedAt.IsZero() {
			p.released.Set(product.ReleasedAt.Format("January 2, 2006"))
		}
		if reqs, ok := product.RequirementsFor(p.os); ok {
			p.requirement.Set(reqs.Sets)
		}
		p.screenshots.Set(product.Screenshots)
	})
}

// nextShot moves the carousel on.
func (p *gamePage) nextShot() {
	if n := len(p.screenshots.Peek()); n > 0 {
		p.shot.Set((p.shot.Peek() + 1) % n)
	}
}

// openViewer shows the carousel's screenshot full-window; the carousel stops meanwhile.
func (p *gamePage) openViewer() {
	if len(p.screenshots.Peek()) > 0 {
		p.viewer.Set(p.shot.Peek())
	}
}

func (p *gamePage) closeViewer() {
	if i := p.viewer.Peek(); i >= 0 {
		p.shot.Set(i)
		p.viewer.Set(-1)
	}
}

func (p *gamePage) stepViewer(step int) {
	n, i := len(p.screenshots.Peek()), p.viewer.Peek()
	if n > 0 && i >= 0 {
		p.viewer.Set((i + step + n) % n)
	}
}

// requirementTitle names a set of system requirements: "Minimum", "Recommended".
func requirementTitle(kind string) string {
	switch kind {
	case "minimum":
		return "Minimum"
	case "recommended":
		return "Recommended"
	default:
		return capitalise(kind)
	}
}

// activityDay is the achievements unlocked on one day.
type activityDay struct {
	day          string
	summary, ago string
	achievements []achievement
}

type achievement struct{ name, icon string }

// activity groups the unlocked achievements by day, newest first.
func activity(st *library.Stats, now time.Time) []activityDay {
	if st == nil {
		return nil
	}
	unlocked := slices.Clone(st.Unlocked)
	slices.SortStableFunc(
		unlocked,
		func(a, b gameplay.Achievement) int { return b.UnlockedAt.Compare(a.UnlockedAt) },
	)
	var days []activityDay
	for _, a := range unlocked {
		if a.UnlockedAt.IsZero() {
			continue
		}
		day := a.UnlockedAt.UTC().Format(time.DateOnly)
		if len(days) == 0 || days[len(days)-1].day != day {
			days = append(days, activityDay{day: day, ago: ago(a.UnlockedAt, now)})
		}
		d := &days[len(days)-1]
		d.achievements = append(
			d.achievements,
			achievement{cmp.Or(a.Name, a.Key), a.ImageURLUnlocked},
		)
	}
	for i := range days {
		days[i].summary = "Earned " + plural(len(days[i].achievements), "achievement")
	}
	return days
}

// extra is one goodie on the Extras tab, downloadable on its own.
type extra struct {
	account.Extra
	from        string
	downloading *ui.Signal[bool]
	status      *ui.Signal[string]
	saved       *ui.Signal[string]
}

func appendExtras(extras []*extra, from []account.Extra, dlc string) []*extra {
	for _, e := range from {
		if e.ManualURL == "" {
			continue
		}
		extras = append(extras, &extra{
			Extra: e, from: dlc,
			downloading: ui.NewSignal(false), status: ui.NewSignal(""), saved: ui.NewSignal(""),
		})
	}
	return extras
}

func (e *extra) name() string { return cmp.Or(capitalise(e.Name), "Untitled") }

// detail is the extra's kind, size and, for a DLC's goodie, which DLC it came with.
func (e *extra) detail() string { return joinNonEmpty(kindLabel(e.Type), e.Size, e.from) }

// download saves the goodie into dir.
func (e *extra) download(h *home, dir string) {
	if e.downloading.Peek() {
		return
	}
	e.downloading.Set(true)
	e.status.Set("Starting…")
	units := h.app.units.Peek()
	go func() {
		var last time.Time
		path, err := h.app.s.Account.DownloadExtra(h.ctx, e.ManualURL, dir, func(n int64) {
			if now := time.Now(); now.Sub(last) >= progressInterval {
				last = now
				h.post(func() { e.status.Set(units.Size(n)) })
			}
		})
		h.post(func() {
			e.downloading.Set(false)
			if err != nil {
				e.status.Set("Failed: " + err.Error())
				return
			}
			e.status.Set("")
			e.saved.Set(path)
		})
	}()
}

// kindLabel turns GOG's types, lower-case plurals, into labels.
func kindLabel(kind string) string {
	switch kind {
	case "":
		return ""
	case "manuals":
		return "Manual"
	case "artworks":
		return "Artwork"
	case "game add-ons":
		return "Add-on"
	case "guides & reference":
		return "Guide"
	default:
		return capitalise(kind)
	}
}

func capitalise(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 || !unicode.IsLower(r) {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// gogLink returns link if it is https on gog.com, else "": it is GOG's input, and gets opened.
func gogLink(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" ||
		(u.Host != "gog.com" && !strings.HasSuffix(u.Host, ".gog.com")) {
		return ""
	}
	return link
}

// absoluteURL makes GOG's protocol-relative image URLs usable.
func absoluteURL(u string) string {
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	return u
}

// latestVersion names the build an update brings.
func latestVersion(st *install.Status) string {
	if st == nil || st.Latest == nil {
		return ""
	}
	return cmp.Or(st.Latest.VersionName, st.Latest.BuildID)
}
