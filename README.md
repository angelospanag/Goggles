<p align="center">
  <img src="resources/goggles.svg" alt="Goggles logo" width="128" height="128">
</p>

<h1 align="center">Goggles</h1>

<p align="center">
  <a href="https://github.com/angelospanag/goggles/actions/workflows/ci.yml"><img src="https://github.com/angelospanag/goggles/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="License: MIT"></a>
  <a href="https://go.dev"><img src="https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&amp;logoColor=white" alt="Go 1.27"></a>
  <a href="https://mygo.run"><img src="https://img.shields.io/badge/UI-mygo-5B3FD0" alt="mygo native UI"></a>
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey" alt="Platforms: macOS, Linux, Windows">
</p>

A fast, native, cross-platform client for [GOG.com](https://www.gog.com) — written in Go with
[mygo](https://mygo.run)'s native UI, and built from scratch down to the download and manifest engine.

> **Status: early.** Goggles has been tested on macOS and Windows against the real GOG API: the
> library, downloading, updating and playing games, cloud saves, achievements and stats. It also runs
> on Linux (Ubuntu 26.04, ARM), where it installs games' Windows versions and, newer and less tried,
> their native Linux versions. Playing games on Linux has yet to be tried.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/library.jpg" alt="Your GOG library in Goggles: a grid of cover art with search, genre filter and sorting"></td>
    <td width="50%"><img src="docs/screenshots/library-light.jpg" alt="The same library in the light theme"></td>
  </tr>
  <tr>
    <td align="center">Your library, with search, genres and sorting</td>
    <td align="center">The light theme</td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/game-page.jpg" alt="A game's page: title, genres and description over the game's art, a screenshot carousel, and an Info tab with developer, release date, time played and recent achievements"></td>
    <td width="50%"><img src="docs/screenshots/achievements.jpg" alt="The Achievements tab: every achievement as a card with its rarity and when it was earned, locked and hidden ones dimmed"></td>
  </tr>
  <tr>
    <td align="center">A game's page — store details, screenshots and play time</td>
    <td align="center">Achievements, as GOG has recorded them</td>
  </tr>
</table>

## Why

[Heroic Games Launcher](https://heroicgameslauncher.com) already does "GOG launcher with a GUI"
well, on an Electron front end over the Python `gogdl` backend. Goggles isn't trying to beat it at
that. The point is to own the whole stack — including the parts most clients delegate — in one
native binary: no Electron, no Python, no bundled browser.

## Getting started

Goggles needs Go 1.27 and a few tools, all pinned in [`mise.toml`](mise.toml). With
[mise](https://mise.jdx.dev) installed:

```bash
git clone https://github.com/angelospanag/goggles.git
cd goggles
mise install        # Go, golangci-lint, buf

mise run dev        # run the desktop app, reloading as the code changes
mise run build      # build Goggles.app and a .dmg (or this platform's app) under build/
mise run test       # the tests, with the race detector; no display server needed
mise run lint       # golangci-lint, and mygo's checks of the UI code
```

Without mise, any Go 1.27 works for running and testing: `go run ./cmd/goggles` and
`go test ./...`.

### Signing in

The desktop app signs in inside its window, in the system's own web view, and finishes on its own.
If that doesn't work for you — or GOG serves a CAPTCHA the embedded view can't handle — choose
**Sign in with your browser instead**: GOG's page opens in your browser, and when it lands on a
blank-looking `embed.gog.com` page, copy the whole address and paste it back into Goggles.

### The command-line harness (optional)

`goggles-cli` drives the same code from the terminal. It's a development tool rather than a second
app, but it works:

```bash
go run ./cmd/goggles-cli login      # the paste-the-address sign-in
go run ./cmd/goggles-cli library
go run ./cmd/goggles-cli help       # every command
```

```
whoami                  show the signed-in account
library -hidden         include products you have hidden
logout                  forget the stored tokens
builds <id>             list the builds GOG publishes for a game
manifest <id> -depots   fetch a build's manifest, decompress it and outline its structure
securelink <id>         fetch the signed CDN endpoints for a game's depot store
chunk <id> <md5>        download a single depot chunk and verify its checksums
resolve <id>            list the files a build would install
download <id>           download a build (resumable; -parallel N, -verify, -lang, -os)
                        or, with -os linux, a game's Linux version from its installer
play <id>               launch an installed game (-dry-run to just resolve it)
update <id>             update an installed game, downloading only what changed (-dry-run)
uninstall <id>          delete an installed game (dry run unless -yes)
setup <id>              apply a Windows build's install script (-dry-run, -force)
stats <id>              print achievements and play time
details <id>            print a game's account details; -extra n fetches one goodie
galaxy-service          run Galaxy's local service by hand, logging every message (-capture dir)
saves <id> -os osx      where a game keeps its saves and what its cloud holds (-download)
saves <id> -sync        sync a game's cloud saves (-keep local|cloud to settle a conflict)
-dump <dir>             write raw API responses to <dir>
```

**On credentials:** tokens are written as plaintext JSON to `tokens.json` in the app's data folder —
`~/Library/Application Support/Goggles` on macOS, `~/.config/Goggles` on Linux, `%AppData%\Goggles`
on Windows — with owner-only permissions. The same folder holds the library cache, the download
queue, and the records of each game's cloud saves. Response dumps contain your email, account id and owned library — keep them out
of version control.

## Playing Windows games on macOS and Linux

Many GOG games only ship for Windows. Goggles can run them through a compatibility layer you already
have installed — much like Heroic's per-game "Wine version":

- **[CrossOver](https://www.codeweavers.com/crossover)** (on macOS) — every bottle you have is offered
  separately, so different games can live in different bottles.
- **Wine** — any `wine` on your `PATH`, from Homebrew, or from the Wine Stable / Devel / Staging
  app bundles. Goggles keeps its own prefix for it, in its data folder.

On Linux, a game with a Linux version of its own installs that one unless you choose **Windows** next
to Install.

Install the Windows build as usual, then pick a runner with **⚙** on the game's page and press Play.
Each game remembers its own choice, and new games start with the default from Settings, or the last
one you picked.

Before Play, Goggles applies the game's install script in that bottle: the registry keys, settings
files and support files GOG Galaxy would set up. Some older games refuse to start without them;
Disney's Hercules asks you to "Run SETUP from the CD". This happens the first time, after an update,
and when you move a game to another bottle, and its steps are logged to `logs/<game id>-setup.log`.

Goggles drives these tools; it doesn't install them, create bottles, or set up a game's
redistributables (DirectX, Visual C++ runtimes). If a game starts and then complains about a missing
DLL, install the runtime into its bottle from CrossOver.

On Apple Silicon, Windows games (and Intel-only Mac games) need Rosetta. If it isn't installed, the
game's page says so before you press Play, with the command that installs it.

## Games' Linux versions

GOG keeps Linux versions out of the system Galaxy downloads from, and offers them only as offline
installers: one large `.sh` file each. Goggles downloads that file, checks it, and unpacks the game
from it without running it. Play then starts the game with GOG's own start script.

A game installs as one version at a time. When it has both, choose **Linux** or **Windows** next to
Install; to switch later, uninstall it first.

- An update downloads the whole installer again, not only what changed. Your saves and any files you
  added to the game's folder stay.
- While installing, a game needs room for both the installer and the unpacked game. The installer is
  deleted afterwards.
- DLC comes in installers of its own, which Goggles doesn't install yet.
- Cloud saves aren't synced for Linux versions yet: their installers lack the game's own GOG
  credentials, which syncing needs.
- GOG's Linux versions are generally built for Intel and AMD processors, so they don't run on ARM.

## Achievements

Games launched from Goggles unlock achievements on GOG, the same as from GOG Galaxy — for native
builds and for Windows games in CrossOver, where a game in a bottle reaches Goggles directly.

Games don't report achievements themselves. Each one ships with GOG's Galaxy SDK, which hands unlocks
to a background service that the GOG Galaxy app runs on your machine (`127.0.0.1:9977`), and that
service sends them on to GOG. Started by anything other than Galaxy, a game finds nobody listening.
Goggles runs its own version of that service:

| | How unlocks reach GOG |
|---|---|
| GOG Galaxy | Galaxy's own background service |
| Heroic | [Comet](https://github.com/imLinguin/comet), a separate Rust program Heroic starts alongside the game |
| Goggles | Built into the app: no extra program, and it uses the sign-in Goggles already has |

It starts the first time you press Play and runs until you quit Goggles. Unlocks are kept on disk
first, so one earned offline reaches GOG the next time you play that game online. Stats (the counters
some achievements are based on) are kept the same way. Play time is reported to GOG after each
session, and queued while offline.

Only one program can answer games at a time. If GOG Galaxy or Comet is running, it answers instead —
Heroic can leave Comet running after a game, so quit it if achievements don't appear. Everything the
service sees is logged, with credentials removed, to `logs/galaxy.log` in the data folder.

The message formats come from the community's reverse-engineered
[gog_protocols](https://github.com/Yepoleb/gog_protocols) (public domain), checked against real game
traffic.

## Cloud saves

Games whose saves GOG keeps in the cloud sync them through Goggles, using the same cloud storage and
format as GOG Galaxy, so the two share saves.

- **Pressing Play** brings down anything newer from the cloud before the game starts.
- **Quitting the game** sends what it saved up to the cloud, even if you've gone back to the library
  in the meantime.
- **If saves changed both here and in the cloud** since the last sync, the game waits while you
  choose **Keep this computer's** or **Keep the cloud's**. Saves that are identical on both sides
  never ask.
- **Sync now** on the game's page syncs by hand.

Goggles never deletes a save on either side. Before and after every sync that changes anything, it
keeps a snapshot of the game's saves on this computer; **Restore saves…** in the game page's **⋮**
menu puts one back. **Open save folder** in the same menu opens the folder itself. (It's only offered
for games with cloud saves on your platform. Some don't have them everywhere: The Coma 2 keeps cloud
saves on Windows but not on macOS.)

Windows games in CrossOver or Wine sync too. Their saves live inside the bottle (or Wine prefix) you
picked, so moving a game to another bottle gives it that bottle's saves; the next sync brings the
cloud's copy into it.

## Layout

| Package | What it is |
|---|---|
| `cmd/goggles` | The desktop app's entry point |
| `cmd/goggles-cli` | The development harness |
| `internal/desktop` | The mygo UI — sign-in, library, game pages, downloads, settings |
| `internal/gog/…` | One client per GOG host: auth, account, catalog, content system, gameplay, remote config, cloud storage, offline installers |
| `internal/library`, `manifest`, `download`, `install`, `linux`, `launch`, `setup`, `cloudsave`, `galaxy`, `playtime` | Everything else Goggles does, with no UI dependency |
| `internal/session` | Wires the clients and records together, once, for the app and the CLI |

Only `internal/desktop` and `cmd/goggles` may import the UI toolkit, so everything else is tested
headless. [`AGENTS.md`](AGENTS.md) has the conventions and everything
learned about GOG's undocumented APIs.

## Roadmap

- [x] OAuth2 login, token storage and refresh; sign-in inside the window
- [x] Library sync, cached so the last one shows instantly at launch
- [x] Manifest resolution against GOG's undocumented generation 2 manifests
- [x] Download engine — parallel, resumable, checksum-verified — with a reorderable queue
- [x] Launch native builds, and Windows builds through CrossOver (any bottle) or Wine
- [x] Install scripts for Windows builds, applied in their bottle before Play
- [x] Updates that download only what changed and remove files the new version dropped
- [x] Cloud saves compatible with GOG Galaxy, with snapshots to restore from
- [x] Achievements, stats and play time reported to GOG
- [x] Tested on macOS and Windows against the real GOG
- [x] Run on Linux
- [x] Install games' Linux versions from GOG's offline installers
- [ ] Play them on a real Linux PC, and install their DLC
- [ ] Dependencies and redistributables (DirectX, Visual C++ runtimes)
- [ ] Older games that only have generation 1 builds
- [ ] Delta patching with GOG's own patch files
- [ ] Tokens in the system keychain
- [ ] Creating CrossOver bottles and managing Wine builds; Proton on Linux

## Notes

Goggles uses GOG's unofficial API, documented by the community at
[gogapidocs](https://gogapidocs.readthedocs.io/en/latest/). It is not affiliated with, endorsed by,
or supported by GOG.com or CD PROJEKT.

## License

[MIT](LICENSE)
