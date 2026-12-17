// Package session builds everything Goggles uses and wires it together: each GOG client with the
// right transport and signing, and each record at its place in the data directory.
//
// The desktop app and the CLI both start with New, so they cannot differ in how the stack is put
// together.
package session

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/angelospanag/goggles/internal/cloudsave"
	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/galaxy"
	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/account"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/catalog"
	"github.com/angelospanag/goggles/internal/gog/cloudstorage"
	"github.com/angelospanag/goggles/internal/gog/contentsystem"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
	"github.com/angelospanag/goggles/internal/gog/products"
	"github.com/angelospanag/goggles/internal/gog/remoteconfig"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/launch"
	"github.com/angelospanag/goggles/internal/library"
	"github.com/angelospanag/goggles/internal/linux"
	"github.com/angelospanag/goggles/internal/manifest"
	"github.com/angelospanag/goggles/internal/playtime"
	"github.com/angelospanag/goggles/internal/settings"
	"github.com/angelospanag/goggles/internal/setup"
)

// Options configures a Session; the zero value is the app's own setup.
type Options struct {
	// Dir is the data directory; "" is DefaultDir.
	Dir string
	// Tokens is where credentials live; nil is tokens.json in Dir.
	Tokens auth.Store
	// Download tunes the download engine.
	Download download.Options
	// Wrap, if set, wraps every client's transport but the CDN's: the CLI's -dump.
	Wrap func(http.RoundTripper) http.RoundTripper
}

// Session is everything Goggles talks to and keeps, for one run of the app or the CLI.
type Session struct {
	// Dir is the data directory every record below lives in.
	Dir    string
	Tokens auth.Store
	Auth   *auth.Service

	Account        *account.Client
	Gameplay       *gameplay.Client
	GalaxyGameplay *gameplay.GalaxyClient
	ContentSystem  *contentsystem.Client
	CDN            *contentsystem.CDN
	Catalog        *catalog.Client
	RemoteConfig   *remoteconfig.Client
	CloudStorage   *cloudstorage.Client

	Settings     *settings.Store
	LibraryCache *library.Cache
	// GameState keeps favourites, last-played times and hidden games, which GOG does not.
	GameState *library.LocalState
	// BoxArt finds portrait covers for the library grid, once each.
	BoxArt *library.BoxArt
	Stats  *library.StatsCache
	// Playtime reports play sessions to GOG, queueing them while offline.
	Playtime *playtime.Reporter

	Manifests *manifest.Resolver
	Downloads *download.Engine
	// Installers installs games' Linux versions, which are not in the content system.
	Installers *linux.Installers
	// Queue is the desktop app's download queue, kept across restarts.
	Queue *install.Queue
	// Unfinished records installs that started and never completed.
	Unfinished *install.Unfinished
	// Setup applies Windows builds' install scripts, and says where their support files go.
	Setup   *setup.Installer
	Runners *launch.Preferences
	// WinePrefix is Goggles' own prefix for a plain Wine runner.
	WinePrefix string
	// Saves syncs cloud saves around a play session.
	Saves *cloudsave.Syncer
	// Galaxy answers games' Galaxy SDKs: achievements and stats. It listens only once started.
	Galaxy *galaxy.Host

	transports []*http.Transport
}

// New builds a Session. Nothing is read from disk or the network until it is asked for.
func New(o Options) (*Session, error) {
	dir := o.Dir
	if dir == "" {
		var err error
		if dir, err = DefaultDir(); err != nil {
			return nil, err
		}
	}
	at := func(name ...string) string { return filepath.Join(append([]string{dir}, name...)...) }
	tokens := o.Tokens
	if tokens == nil {
		tokens = auth.NewFileStore(at("tokens.json"))
	}
	wrap := func(t http.RoundTripper) http.RoundTripper {
		if o.Wrap != nil {
			return o.Wrap(t)
		}
		return t
	}

	s := &Session{Dir: dir, Tokens: tokens}
	// A plain client: the token endpoint is unauthenticated, and signing it would recurse.
	s.Auth = auth.NewService(client(wrap(s.newTransport(true))), tokens)
	signed := func(base string) *http.Client {
		return client(
			&auth.Transport{Auth: s.Auth, Host: hostname(base), Base: wrap(s.newTransport(true))},
		)
	}
	// Public, or signed with a game's own token on each call.
	public := client(wrap(s.newTransport(true)))
	// Public, signed URLs: no bearer token belongs on these requests.
	cdn := client(s.newTransport(true))

	s.Account = account.New(signed(gog.EmbedHost))
	s.Gameplay = gameplay.New(signed(gog.GameplayHost))
	s.GalaxyGameplay = gameplay.NewGalaxy(public)
	s.ContentSystem = contentsystem.New(signed(gog.ContentSystemHost))
	s.CDN = contentsystem.NewCDN(cdn)
	s.Catalog = catalog.New(public)
	s.RemoteConfig = remoteconfig.New(public)
	// Signed with each game's token, and left gzipped for the client to inflate.
	s.CloudStorage = cloudstorage.New(client(wrap(s.newTransport(false))))

	s.Settings = settings.NewStore(at("settings.json"))
	s.LibraryCache = &library.Cache{Path: at("library.json")}
	s.GameState = library.NewLocalState(at("games.json"))
	s.BoxArt = library.NewBoxArt(s.Catalog, at("boxart.json"))
	s.Stats = library.NewStatsCache(s.Gameplay)
	s.Playtime = playtime.NewReporter(s.Gameplay, tokens, at("playtime.json"))

	s.Manifests = &manifest.Resolver{Builds: s.ContentSystem, CDN: s.CDN}
	s.Downloads = &download.Engine{
		HTTP:    cdn,
		Links:   download.NewLinks(s.ContentSystem),
		Options: o.Download,
	}
	s.Installers = &linux.Installers{
		Products: products.New(signed(gog.APIHost)),
		Engine:   s.Downloads,
	}
	s.Queue = &install.Queue{Path: at("downloads.json")}
	s.Unfinished = install.NewUnfinished(at("unfinished-installs.json"))
	s.Setup = &setup.Installer{Records: setup.NewRecords(at("setup")), SupportRoot: at("support")}
	s.Runners = launch.NewPreferences(at("runners.json"))
	s.WinePrefix = at("WinePrefix")
	s.Saves = &cloudsave.Syncer{
		Auth:         s.Auth,
		RemoteConfig: s.RemoteConfig,
		Storage:      s.CloudStorage,
		Root:         at("saves"),
	}
	s.Galaxy = &galaxy.Host{
		Auth: s.Auth, Account: s.Account, Gameplay: s.GalaxyGameplay,
		LedgerRoot: at("gameplay"), LogPath: at("logs", "galaxy.log"),
	}
	return s, nil
}

// LogPath returns where a log named name goes: logs/{name} in the data directory.
func (s *Session) LogPath(name string) string { return filepath.Join(s.Dir, "logs", name) }

// Close stops the Galaxy service and closes idle connections.
func (s *Session) Close() error {
	err := s.Galaxy.Close()
	for _, t := range s.transports {
		t.CloseIdleConnections()
	}
	return err
}

// hostname returns the host of one of gog's base URLs, as auth.Transport matches it.
func hostname(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		panic(err) // the constants are well formed
	}
	return u.Hostname()
}

// newTransport returns a transport for one client, so downloads do not starve the others. Idle
// connections drop after 90 seconds, so the CDN's rotating addresses are resolved again.
func (s *Session) newTransport(decompress bool) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone() // the standard library's own
	t.DisableCompression = !decompress
	s.transports = append(s.transports, t)
	return t
}

// client returns an http.Client sending through t, which names Goggles to GOG.
func client(t http.RoundTripper) *http.Client {
	return &http.Client{Transport: userAgent{t}}
}

// userAgent names Goggles on every request that does not name itself.
type userAgent struct{ base http.RoundTripper }

func (u userAgent) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("User-Agent") == "" {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", gog.UserAgent)
	}
	return u.base.RoundTrip(req)
}

// DefaultDir returns the data directory, without creating it: ~/Library/Application
// Support/Goggles, ~/.config/Goggles or %AppData%\Goggles.
func DefaultDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("session: %w", err)
	}
	return filepath.Join(dir, "Goggles"), nil
}
