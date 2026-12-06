<p align="center">
  <img src="Goggles.Desktop/Assets/goggles.svg" alt="Goggles logo" width="128" height="128">
</p>

<h1 align="center">Goggles</h1>

<p align="center">
  <a href="https://github.com/angelospanag/Goggles/actions/workflows/ci.yml"><img src="https://github.com/angelospanag/Goggles/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/angelospanag/Goggles" alt="License: MIT"></a>
  <a href="https://dotnet.microsoft.com"><img src="https://img.shields.io/badge/.NET-11-512BD4?logo=dotnet&amp;logoColor=white" alt=".NET 11"></a>
  <a href="https://avaloniaui.net"><img src="https://img.shields.io/badge/UI-Avalonia-8B44AC?logo=avaloniaui&amp;logoColor=white" alt="Avalonia UI"></a>
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey" alt="Platforms: macOS, Linux, Windows">
  <a href="https://github.com/angelospanag/Goggles/commits/main"><img src="https://img.shields.io/github/last-commit/angelospanag/Goggles" alt="Last commit"></a>
</p>

A fast, native, cross-platform client for [GOG.com](https://www.gog.com) — written in C# with
Avalonia UI, and built from scratch down to the download and manifest engine.

> **Status: early.** Sign-in, library browsing, downloading and launching native builds all work
> against the real GOG API, from the desktop app as well as the CLI, and native games unlock
> achievements and sync cloud saves with GOG. On macOS and Linux, Windows-only titles run through
> CrossOver or Wine. Not ready for daily use.

![Your GOG library in Goggles: a grid of cover art with search, genre filter and sorting](docs/screenshots/library.png)

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/game-page.png" alt="A game's page: title, genres and description over the game's art, a screenshot carousel, and an Info tab with developer, release date, time played and recent achievements"></td>
    <td width="50%"><img src="docs/screenshots/achievements.png" alt="The Achievements tab: every achievement as a card with its rarity and when it was earned, locked and hidden ones dimmed"></td>
  </tr>
  <tr>
    <td align="center">A game's page — store details, screenshots and play time</td>
    <td align="center">Achievements, as GOG has recorded them</td>
  </tr>
</table>

## Why

[Heroic Games Launcher](https://heroicgameslauncher.com) already does "GOG launcher with a GUI"
well, on an Electron front end over the Python `gogdl` backend. Goggles isn't trying to beat it at
that. The point is to own the whole stack — including the parts most clients delegate — as a
genuinely custom C# implementation: one native binary, no Electron, no Python.

## Requirements

- macOS, Linux, or Windows
- .NET 11 SDK — pinned in [`global.json`](global.json) to 11.0.100 or any later 11.0.x

## Getting started

### 1. Install the .NET SDK

The simplest way is [dotnetup](https://learn.microsoft.com/dotnet/core/tools/dotnetup/getting-started),
Microsoft's per-user .NET toolchain manager (currently in public preview). Download it:

```bash
# macOS / Linux
curl -fsSL https://aka.ms/dotnetup/get-dotnetup.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://aka.ms/dotnetup/get-dotnetup.ps1 | iex
```

Follow the script's instructions to add `dotnetup` to your `PATH`, open a new terminal, then run
the one-time setup — it wires `dotnet` into your shell and installs the latest stable SDK:

```bash
dotnetup init
dotnetup install 11      # only needed if init picked something other than .NET 11
```

Open a new terminal once more and check that `dotnet --version` prints 11.0.something.

Prefer a regular installer? Any .NET 11 SDK from [dot.net](https://dot.net) works just as well.

### 2. Build and run

Clone the repository and run everything from its root:

```bash
git clone https://github.com/angelospanag/Goggles.git
cd Goggles

dotnet run --project Goggles.Desktop # launch the desktop app
dotnet build -c Release              # build the whole solution
dotnet test                          # run the tests (headless, no display server needed)
dotnet format                        # format the code
```

### 3. The command-line harness (optional)

You can also sign in and pull your library from the terminal:

```bash
dotnet run --project Goggles.Cli -- login
dotnet run --project Goggles.Cli -- library
```

`login` opens GOG's sign-in page in your browser. When it finishes you land on a blank-looking
`embed.gog.com` page — copy the whole address from the address bar and paste it back. Goggles reads
the authorization code out of it and exchanges it for tokens.

The desktop app does better on macOS: sign-in happens inside the window, in the system's own web
view, and finishes on its own. Elsewhere — and whenever GOG serves a CAPTCHA the embedded view can't
handle — it falls back to the same paste-the-address flow.

Other commands:

```
whoami                  show the signed-in account
library --hidden        include products you have hidden
logout                  forget the stored tokens
builds <productId>      list the builds GOG publishes for a game
manifest <productId>    fetch a build's manifest, decompress it and outline its structure
securelink <productId>  fetch the signed CDN endpoints for a game's depot store
chunk <id> <md5>        download a single depot chunk and verify its checksums
resolve <id>            list the files a build would install
download <id>           download a build (resumable; --parallel N, --verify, --lang, --out)
play <id>               launch an installed game (--dry-run to just resolve it)
update <id>             update an installed game, downloading only what changed (--dry-run)
uninstall <id>          delete an installed game (dry run unless --yes)
galaxy-service          run Galaxy's local service by hand, logging every message (--capture <dir>)
saves <id> --os osx     where a game keeps its saves and what its cloud holds (--download)
saves <id> --sync       sync a game's cloud saves (--keep local|cloud to settle a conflict)
--dump <dir>            write raw API responses to <dir>
```

**On credentials:** tokens are written as plaintext JSON to `tokens.json` in the app's data folder
— `~/Library/Application Support/Goggles` on macOS, `~/.config/Goggles` on Linux — with owner-only
permissions. Secure OS-backed storage is planned. The same folder holds `library.json`, the last
library sync, which Goggles shows at launch and deletes when you sign out, and `saves/`, the record
of each game's last cloud-save sync along with backups of any saves a sync replaced. Response dumps contain
your email, account id, and owned library — keep them out of version control.

## Playing Windows games on macOS and Linux

Many GOG games only ship for Windows. Goggles can run them through a compatibility layer you already
have installed — much like Heroic's per-game "Wine version":

- **[CrossOver](https://www.codeweavers.com/crossover)** — every bottle you have is offered
  separately, so different games can live in different bottles.
- **Wine** — any `wine` on your `PATH`, from Homebrew, or from the Wine Stable / Devel / Staging
  app bundles. Goggles keeps its own prefix for it, in its app data folder.

Install the Windows build as usual, then pick a runner under **Run with** on the game's page and
press Play. Each game remembers its own choice, and new games start with the last one you picked.
Bottles you add in CrossOver show up the next time you open a game.

Before Play, Goggles also applies the game's install script in that bottle: the registry keys,
settings files and support files GOG Galaxy would set up. Some older games refuse to start without
them; Disney's Hercules asks you to "Run SETUP from the CD". This happens the first time, after an
update, and when you move a game to another bottle, and its steps are logged to
`logs/<game id>-setup.log` in the app's data folder.

Goggles drives these tools; it doesn't install them, create bottles, or set up a game's
redistributables (DirectX, Visual C++ runtimes). If a game starts and then complains about a missing
DLL, install the runtime into its bottle from CrossOver.

## Achievements

Games launched from Goggles unlock achievements on GOG, the same as from GOG Galaxy. This works for
native builds (tested on macOS) and for Windows games running in CrossOver (tested with Hell is Us):
a game in a bottle reaches the service on your Mac directly. Plain Wine should work the same way but
hasn't been tested.

Games don't report achievements themselves. Each one ships with GOG's Galaxy SDK, which hands unlocks
to a background service that the GOG Galaxy app runs on your machine (`127.0.0.1:9977`), and that
service sends them on to GOG. Started by anything other than Galaxy, a game finds nobody listening.
Goggles runs its own version of that service:

| | How unlocks reach GOG |
|---|---|
| GOG Galaxy | Galaxy's own background service |
| Heroic | [Comet](https://github.com/imLinguin/comet), a separate Rust program Heroic downloads and starts alongside the game |
| Goggles | Built into the app: no extra program, and it uses the sign-in Goggles already has |

It starts the first time you press Play and runs until you quit Goggles. Unlocks are kept on disk
first, so one earned offline reaches GOG the next time you play that game online. Stats (the counters
some achievements are based on) are kept the same way.

Only one program can answer games at a time. If GOG Galaxy or Comet is running, it answers instead —
Heroic can leave Comet running after a game, so quit it if achievements don't appear. Everything the
service sees is logged, with credentials removed, to `logs/galaxy.log` in the app's data folder.

The `galaxy-service` command in the command-line harness runs the same service by hand and prints each
message. The message formats come from the community's reverse-engineered
[gog_protocols](https://github.com/Yepoleb/gog_protocols) (public domain), checked against real
game traffic.

## Cloud saves

Games whose saves GOG keeps in the cloud sync them through Goggles, using the same cloud storage and
format as GOG Galaxy, so the two should share saves. Uploading from Goggles has been checked against a
real game; picking up a save Galaxy made on another computer hasn't been tried yet.

- **Pressing Play** brings down anything newer from the cloud before the game starts.
- **Quitting the game** sends what it saved up to the cloud, even if you've gone back to the library
  in the meantime.
- **If saves changed both here and in the cloud** since the last sync — say, you played on two
  computers without syncing in between — the game waits while you choose **Keep this computer's** or
  **Keep the cloud's**. Saves that are identical on both sides never ask.
- **Sync now** on the game's page syncs by hand.

Goggles never deletes a save on either side, and before a save from the cloud replaces one on your
computer, the old one is copied to `saves/…/backups` in the app's data folder.

To get at the files yourself — to copy a save somewhere, or put one back — use **Open save folder**
in the game page's **⋮** menu, or **Open folder** next to the sync status. The folder is the one GOG
names for cloud saves, so it's only offered for games that have cloud saves on your platform. (Some
don't: The Coma 2 keeps cloud saves on Windows but not on macOS.)

Windows games running in CrossOver or Wine sync too. Their saves live inside the bottle (or Wine
prefix) you picked under **Run with**, so moving a game to another bottle gives it that bottle's
saves; the next sync brings the cloud's copy into it. Native games have been tested end to end on
macOS; for CrossOver, finding the saves in a bottle has been checked, a full play session not yet.

## Layout

| Project | What it is |
|---|---|
| `Goggles.Desktop` | The Avalonia desktop app — sign-in, library, game pages, installing and playing |
| `Goggles.Core` | Everything else: API clients, auth, library sync, downloads, launching, the Galaxy service, cloud saves. No UI dependency. |
| `Goggles.Cli` | Development harness for driving Core against live GOG |
| `Goggles.Core.Tests` | Unit tests; run headless |

`Goggles.Core` never references Avalonia, so the tests need no display server and the eventual
download engine can't accidentally touch the UI thread.

## Roadmap

- [x] OAuth2 login, token storage and refresh
- [x] Library sync (owned games)
- [x] Library cache — the last sync is shown instantly at launch, then checked against GOG behind it
- [x] Manifest resolution — build/branch/language/bitness selection against GOG's undocumented
      generation 2 manifests
- [x] Download engine — multi-threaded, resumable, checksum-verified
- [x] Install scripts — the registry keys, settings and support files a Windows game expects, applied
      in its bottle before Play
- [ ] Dependencies and redistributables (DirectX, Visual C++ runtimes)
- [ ] Older games that only have generation 1 builds
- [x] Launch — native builds, via the play tasks GOG ships with each install
- [x] Playtime reported to GOG after each session, queued while offline
- [x] "Recently played" library order, for games started from Goggles
- [x] Interrupted installs are never mistaken for installed games
- [x] Cloud save sync, compatible with GOG Galaxy — native games, and Windows games in CrossOver or Wine
- [x] Achievement and stats sync — Goggles' own stand-in for Galaxy's local service, for native games
      and Windows games in CrossOver
- [x] Game updates — installed games are checked against GOG, and an update downloads only the
      chunks that changed and removes files the new version dropped
- [ ] Delta patching with GOG's own patch files
- [x] Windows games on macOS and Linux through CrossOver (any bottle) or Wine, chosen per game
- [ ] Creating CrossOver bottles and managing Wine builds from Goggles
- [ ] Proton (via umu) on Linux

## Notes

Goggles uses GOG's unofficial API, documented by the community at
[gogapidocs](https://gogapidocs.readthedocs.io/en/latest/). It is not affiliated with, endorsed by,
or supported by GOG.com or CD PROJEKT.

## License

[MIT](LICENSE)
