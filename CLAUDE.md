# Goggles

A cross-platform C# client for GOG.com. A from-scratch reimplementation — including the
download/manifest engine — not a wrapper around `gogdl` or similar.

## Commands

```bash
dotnet build -c Release                         # whole solution (Release); SDK pinned in global.json
dotnet test                                     # Core tests; needs no display server
dotnet format                                   # format the code
dotnet run --project Goggles.Desktop            # desktop app
dotnet publish Goggles.Desktop -c Release -r osx-arm64 -p:SelfContained=true -o publish/osx-arm64   # + Goggles.app
dotnet run --project Goggles.Cli -- help        # dev harness
dotnet run --project Goggles.Cli -- login       # OAuth: paste back the redirect URL
dotnet run --project Goggles.Cli -- library --dump ./fixtures
dotnet run --project Goggles.Cli -- builds <productId> [--os windows|osx|linux]
dotnet run --project Goggles.Cli -- manifest <productId> --depots   # fetch + outline v2 manifests
dotnet run --project Goggles.Cli -- securelink <productId>
dotnet run --project Goggles.Cli -- chunk <productId> <compressedMd5>   # download + verify one chunk
dotnet run --project Goggles.Cli -- details <productId> [--extra <n> --out <dir>]   # gameDetails; fetch one goodie
dotnet run --project Goggles.Cli -- galaxy-service --capture ./galaxy   # sign a game in and log what it asks Galaxy for
dotnet run --project Goggles.Cli -- saves <productId> --os osx [--download]   # where saves live; what the cloud holds
dotnet run --project Goggles.Cli -- saves <productId> --os osx --sync [--keep local|cloud]   # a real sync
dotnet run --project Goggles.Cli -- setup <productId> [--dry-run] [--force]   # apply a Windows build's install script
```

**CI** (`.github/workflows/ci.yml`) runs on every PR and push to `main`: build and test on Linux, macOS
and Windows with `-warnaserror` (so any new warning fails, and so does a package with a known
vulnerability, via the NuGet audit settings in `Directory.Build.props`); `dotnet format
--verify-no-changes`; and `dotnet list package --vulnerable --include-transitive`, which also runs
weekly because advisories appear without code changes. A package job publishes self-contained builds for
osx-arm64 (as `Goggles.app`), win-x64 and linux-x64, checks each, and keeps the archives as run
artifacts for a week. Dependabot opens PRs for NuGet packages and for
the workflow's actions, which are pinned to commit hashes. To reproduce locally:
`dotnet build -c Release -warnaserror && dotnet test -c Release --no-build && dotnet format --verify-no-changes`.

**`Goggles.Cli` is a development harness, not a product.** It exists for the things the desktop app
cannot do — capturing raw responses with `--dump`, decoding undocumented blobs with
`manifest --depots`, isolating failures (`play --dry-run` proved launch resolution was correct while
the launch itself was not), and running headless. It is also the second consumer of Core that keeps
the no-Avalonia rule honest and forced `GogSession` to exist. It carries no obligation to match the
app feature for feature, and needs no polish budget; the duplicated commands are conveniences.

Games go to `--library` (default `~/Games/Goggles`, the same root the desktop app uses) so
`download`, `play` and `uninstall` agree. `--out` is only for manifest and API dumps.

`--dump <dir>` writes every response to disk. Access tokens, refresh tokens, session ids, the client
secret and the authorization code are redacted from both bodies and URLs by `ResponseDumpHandler`,
but **dumps still contain the user's email, account id and owned library — never commit them.**

## Layout

```
Goggles.Desktop/  Avalonia UI — sign-in; then a top bar over Library, Downloads and Settings
  Services/         CoverImageCache (disk-cached _196.jpg tiles), InstallJobs (the download queue),
                    CloudSaves, PlaySessions, Problems (the error screen), ByteSize
  Styles/           Goggles.axaml — shared looks; colours live in App.axaml
  Packaging/macOS/  Info.plist and goggles.icns for the Goggles.app a macOS publish produces
Goggles.Core/     all logic; no UI dependency
  Api/Auth/         OAuth2, token storage, the auth DelegatingHandler
  Api/Embed/        embed.gog.com — owned library, user data
  Api/ContentSystem/ builds, manifests, secure links, CDN
  Api/Catalog/      api.gog.com/v2/games — public store text, screenshots, system requirements
  Api/RemoteConfig/ remote-config.gog.com — where each game keeps its saves, per platform
  Api/CloudStorage/ cloudstorage.gog.com — cloud saves (OpenStack Swift)
  Library/          domain models + LibrarySyncService, LibraryCache (library.json),
                    LocalGameState (games.json: favourites, last played)
  Manifests/        ManifestResolver → ResolvedBuild (files, chunks, offsets)
  Downloads/        DownloadEngine — parallel, resumable, verified
  Launching/        GameLauncher — reads goggame-{id}.info play tasks; WindowsRunner (CrossOver/
                    Wine), WindowsRunnerDiscovery, RunnerPreferences (runners.json)
  Installs/         GameUninstaller — guarded directory removal
  Diagnostics/      ResponseDumpHandler — credential-redacting response dumps
  Galaxy/           CommunicationService — stands in for Galaxy's local service (achievements)
  Saves/            SaveSyncService — cloud saves: SaveLocationResolver, SaveSyncPlanner, SaveSyncRecord,
                    SaveSnapshots (snapshots around each sync, and restore)
  Settings/         AppSettings — settings.json, shared by the app and the CLI
  Setup/            GameSetup — Windows builds' install scripts (goggame-{id}.script): GameScript,
                    RegistryFile, IniFile, ScriptPaths, IWindowsEnvironment (Wine or Windows), SetupRecord
Goggles.Cli/      dev harness for exercising Core against live GOG
Goggles.Core.Tests/
```

**The one hard rule: `Goggles.Core` never references Avalonia.** That is what keeps the tests
headless and the download engine off the UI thread. Everything else is negotiable.

Core is "everything that isn't UI", not "domain only" — the API client belongs here. There is no
`Infrastructure` project and no Clean-architecture layering, because GOG's API *is* the domain;
there is no business logic that would survive swapping it out. Revisit only if a second consumer
appears (a daemon, a published NuGet package) or platform-specific token storage starts dragging
native dependencies around.

## Conventions

- **Build settings are shared.** `Directory.Build.props` sets the target framework, nullable and
  implicit usings for every project; `Directory.Packages.props` holds every NuGet version. A new
  package gets a `<PackageVersion>` there and a version-less `<PackageReference>` in its project.
  The desktop project is `Goggles.Desktop` but builds an assembly named `Goggles`, so the executable
  is `Goggles`. What macOS shows in Activity Monitor, the Dock and the menu bar is a separate thing:
  Avalonia's `Application.Name`, set in `App.axaml`. Left unset it is "Avalonia Application".
- **Code style is enforced in the build.** `EnforceCodeStyleInBuild` plus the warning-level rules in
  `.editorconfig` (collection expressions, file-scoped namespaces, namespaces matching folders,
  `System.Threading.Lock`, simple `using`, …) fail CI under `-warnaserror`. `dotnet format` fixes
  most of them. Code that needs the time takes a `TimeProvider` rather than reading `DateTimeOffset.Now`.
- **Wire DTOs stay inside `Api/<host>/Models/` and never leave the service layer.** `embed.gog.com`
  and `api.gog.com` speak different JSON dialects; they are reconciled in `Library/`, not merged
  into shared DTOs.
- **ViewModels depend on services, never on `HttpClient`.**
- **No interface until there are two implementations** (or a real need to fake one). `ITokenStore`
  earns its place; a `ILibraryCache` with one in-memory implementation would not.
- Tests use `StubHttpMessageHandler` and `FakeTimeProvider` from `Goggles.Core.Tests/TestDoubles/`.
  No mocking framework.
- Comments explain *why*, particularly where the code works around a GOG quirk. Skip the ones that
  restate the code.

## GOG API notes

Reference: https://gogapidocs.readthedocs.io/en/latest/ — community-maintained, incomplete, and
occasionally wrong about details. Verify against a real response before trusting it.

Hosts in `GogHosts`: `auth` (OAuth2), `embed` (owned library — legacy), `api` (product metadata,
`downlink`), `content-system` (build lists), `cdn` (manifests, depot chunks).

The client id/secret in `GogAuthOptions` are Galaxy's own, published in the docs above. GOG issues
no third-party client registrations, so every community client uses them.

**`redirect_uri` is validated, so the redirect cannot be moved.** Tested 2026-08-12: `auth.gog.com`
happily forwards any `redirect_uri` to `login.gog.com`, which makes it look permissive, but after a
real sign-in GOG answers

```json
{"error":"redirect_uri_mismatch","error_description":"The redirect URI provided does not match registered URI(s)."}
```

for `http://localhost:<port>/callback` and for custom schemes alike. Only Galaxy's registered
`https://embed.gog.com/on_login_success?origin=client` works. That rules out the RFC 8252 loopback
listener and any `goggles://` handler; a `LoopbackAuthListener` was written, tested and deleted.

The consequence: capturing the code automatically requires *observing the browser*, which means an
embedded WebView (what Heroic does, free with Electron) or asking the user to paste the redirect URL
(what Goggles does). Logins are rare because refresh tokens persist, so pasting is the cheaper trade
until a WebView earns its dependency.

**The docs only cover generation 1 manifests.** Generation 2 — what Galaxy actually uses for modern
builds — is undocumented. The shape below was captured from live responses by the `manifest` spike
command; `ManifestResolver` will still need to handle generation 1 behind the same abstraction.

### Generation 2 manifests (captured, not documented)

Metadata blobs are zlib-compressed JSON, sharded by hash: `/content-system/v2/meta/{h0..2}/{h2..4}/{hash}`.
Build links point at `gog-cdn-fastly.gog.com`; follow `build.link` rather than rebuilding the URL.

A build blob (`version: 2`) holds `baseProductId`, `platform`, `buildId`, `installDirectory`,
`clientId`/`clientSecret` (per-game Galaxy credentials, used for achievements and cloud saves),
`products[]`, `tags[]`, `scriptInterpreter`, an `offlineDepot`, and `depots[]`. Each depot entry has
`manifest` (the hash of a second blob), `size`, `compressedSize`, `productId`, `languages[]`
(`"*"` or e.g. `"en-US"`) and sometimes `osBitness[]` — so language and bitness selection happen at
depot granularity, before any file is fetched.

A depot blob is `{depot: {items[], smallFilesContainer}, version: 2}`. Each item is
`{path, type: "DepotFile", sha256, flags[] (e.g. "executable"), chunks[]}`, and each chunk is
`{md5, size, compressedMd5, compressedSize}` — 10 MiB uncompressed per chunk. That gives the
download engine everything: per-chunk addressing, per-chunk integrity, and a whole-file sha256.

**A build can span several products.** Baldur's Gate II: Enhanced Edition (`1207666373`) ships four
depots of its own and three belonging to `2119788107`, "Reflections Of Myth & Valor" — a DLC listed
in the same manifest's `products[]`. GOG signs download URLs per product and answers **403 Forbidden**
on `secure_link` for anything the account has not bought, so `ResolveOptions.OwnedProductIds` filters
those depots out before the download engine can ask. The base product is always kept, since resolving
a game implies owning it.

**Builds span branches, newest first.** `branch: null` is the default/public branch; named branches
(`"beta"`) are interleaved, so "the first item" is frequently a beta build. Always filter by branch.

### Downloading chunks (captured, not documented)

`GET content-system.gog.com/products/{id}/secure_link?generation=2&path=/&_version=2` (authenticated)
returns `{product_id, type: "depot", urls[]}`. Each entry is a CDN endpoint with a `url_format`
template, a `parameters` map, a `priority`, `supports_generation[]` and `fallback_only`.

Two templates were observed, and they place the path differently:

```
fastly  {base_url}/token=nva={expires_at}~dirs={dirs}~token={token}{path}
gcore   {base_url}/{path}?wsSecret={token}&wsTime={time}&prefix={prefix}
```

**The chunk hash extends the `path` parameter, not the end of the URL** — appending to the finished
string breaks gcore, whose query parameters come after `{path}`. `SecureLinkEndpoint.BuildChunkUri`
substitutes `{path}` with `path + "/" + GalaxyPath.Shard(compressedMd5)`.

Chunks are addressed by **`compressedMd5`**, zlib-compressed, and served raw. Verified end to end:
downloaded bytes match `compressedSize` and `compressedMd5`; inflated bytes match `size` and `md5`.
Tokens are short-lived — fetch a secure link per download session, not once at startup.

Still unknown: what `smallFilesContainer` means for extraction, and whether `priority` sorts
ascending or descending (highest-first is assumed, and fastly at priority 10 does serve).

### Quirks confirmed against live responses

- `userData.checksum` mixes cases: `games` and `wishlist` are camelCase, but `games_rating` and
  `reviews_votes` are snake_case. Hence the explicit `[JsonPropertyName]` attributes.
- `worksOn` keys are PascalCase (`Windows`/`Mac`/`Linux`); the deserializer is case-insensitive.
- Product images are protocol-relative, extension-less, and served from `gog-statics.com`:
  `//images-3.gog-statics.com/<hash>`. A size suffix must be appended before use.
- Dates use PHP's `DateTime` shape (`{date, timezone_type, timezone}`) — see `PhpDateTime`.
- A signed-out embed session returns an **HTML login page with HTTP 200**, so unparseable bodies are
  raised as `GogApiException`. `GogAuthHandler` treats that page like a 401 — refresh, retry once —
  and if it survives the refresh, raises `AuthService.SignInRequired`.
- **Session expiry has one path.** `AuthService.SignInRequired` fires when the token endpoint refuses
  the credentials (400/401/403 only — 429 and 5xx are transient) or none are stored; the shell
  subscribes once and returns to sign-in. Screens just show the error; they never sign out themselves.
  A 401 that survives a refresh deliberately does *not* fire it: endpoints can refuse single products.
- `gameDetails/{id}.json` returns a literal `null` body for products the account does not own.
- Product-level `tags` have been observed as both `["12"]` and `[{"id":"12"}]`; `TagIdListConverter`
  accepts either.
- `getFilteredProducts` reports `hasHiddenProducts`, so the hidden pass can usually be skipped.
- A product's `rating` in `getFilteredProducts` is GOG's **community average in whole stars (0–5)**,
  not the user's own rating — a 254-game library came back all 0–4. The gogapidocs sample shows
  tenths (`41`), so the scale has changed at least once. The user's own ratings are a separate
  endpoint, `user/games_rating.json`, which does use stars×10.
- `content-system.gog.com` speaks snake_case, unlike embed, and publishes dates as
  `2023-09-19T18:36:09+0000` — an offset with no colon, which `System.Text.Json` rejects. See
  `LenientDateTimeOffsetConverter`.

## State

Working end to end against live GOG: OAuth2 login/refresh/storage, library sync, build listing,
manifest resolution, and downloading. A full 348 MiB game has been fetched, resumed (250/250 chunks
skipped), and SHA-256 verified.

The desktop app signs in, shows the owned library as a grid with cover art and live search, and its
detail panel installs and launches games. Absolute Drift has been fetched as a native macOS `.app`
bundle and resolved to a runnable play task end to end.

Games launched from the desktop app report achievements and stats to GOG through Goggles' own
Galaxy service — confirmed with real unlocks in The Coma 2 (native macOS) and Hell is Us (a Windows
build in a CrossOver bottle); see Achievements below.

Windows-only titles run on macOS/Linux through CrossOver or Wine — A.D. 2044 has been launched
through a CrossOver 26.2 bottle end to end. The runner is picked per game in the detail panel; the
CLI's `play` still launches natively only.

Cloud saves sync before Play and after the game quits, from the desktop app, and with `saves --sync`
from the CLI — confirmed live for Absolute Drift on macOS. Windows builds under CrossOver/Wine sync the
saves inside their bottle or prefix; the mapping is confirmed against a real bottle, a full play
session is not yet.

Windows builds' install scripts run before Play, in the game's bottle — Hercules starts because of
it (see Install scripts below). Not built yet: dependencies/redistributables (listed but not
installed), generation 1 builds, creating bottles or managing Wine builds, Proton.

### Launching (captured, not documented)

An installed build contains `goggame-{productId}.info` — at the install root on Windows/Linux, and
inside `Contents/Resources/` on macOS. It holds `playTasks[]`, each
`{category, isPrimary, name, path, type}`; `type: "FileTask"` is runnable and `"URLTask"` is a
manual or support link. `path` is relative to the install directory and backslash-separated on
Windows builds, so it goes through `ManifestResolver.ToRelativePath` — it is third-party input like
any manifest path.

macOS builds install *as* the bundle: `installDirectory` is `absolutedrift.app`, and the play task
path is `Contents/MacOS/absolutedrift`. `GameLauncher` detects the enclosing bundle and hands it to
`open` rather than exec'ing the inner binary, so LaunchServices gives it a dock icon and activation.

### Windows builds on macOS/Linux (runners)

A `WindowsRunner` turns a `LaunchTarget` into a `ProcessStartInfo`; nothing else about launching
changes. Goggles drives a runner the user already has and never installs one.

- **CrossOver:** `…/CrossOver.app/Contents/SharedSupport/CrossOver/bin/wine --bottle <name>
  --workdir <dir> <native exe path> <args>`. **Do not use `--cx-app`**: despite its help text it
  looks the path up inside the bottle's `C:` drive and fails with "could not find … Is it
  installed?" (confirmed against CrossOver 26.2). A plain argument is resolved as a native path.
- A bottle is a directory under `~/Library/Application Support/CrossOver/Bottles` containing
  `cxbottle.conf`; one runner is offered per bottle.
- **Wine:** `wine <exe> <args>` with `WINEPREFIX` set (Goggles' own, under app data). Discovery
  checks `PATH` *and* Homebrew / Wine.app locations explicitly, because an app started from the Dock
  does not inherit the shell's `PATH`.
- Play-task `arguments` are a single Windows command line; `WindowsCommandLine.Split` applies the C
  runtime's quoting rules so each argument reaches the game intact through `ArgumentList`.
- Output is discarded on a normal Play. **Play with logs** passes `logPath` to `GameLauncher.Launch`,
  which writes the command line, everything the game or runner prints, and the exit code to
  `<app data>/Goggles/logs/{productId}.log` — the way to see why a runner fails immediately. A macOS
  bundle is exec'd directly in that mode rather than through `open`, whose output never comes back.

### Achievements: the Galaxy Communication Service (captured, not documented)

Games do not report achievements themselves. Their Galaxy SDK connects to a service Galaxy runs on
`127.0.0.1:9977`, and that service talks to GOG. Launched outside Galaxy, a game has nobody to report
to. Heroic solves this by bundling Comet (Rust, imLinguin/comet) as a separate process; Goggles builds
the service into Core instead. Phases 1 (observe), 2 (answer auth), 3 (achievements and stats) and
4 (run it from the desktop app) are done, and **an unlock has reached GOG end to end** — see below.
Windows games under CrossOver reach it too, with no bridge — see below.

- **Framing:** big-endian `u16` header length, a protobuf `gog.protocols.pb.Header` (`sort`, `type`,
  `size`, `oseq`), then `size` bytes of body. A reply quotes the request's `oseq` as `rseq`, header
  extension 100; extension 101 is a status code numbered like HTTP. `sort` 1 is the communication
  service. Definitions are vendored, CC0, in `Galaxy/Protocols` — see its README.
- **Auth is per game.** `AUTH_INFO_REQUEST` carries the *game's* `client_id`/`client_secret` (the
  ones in the build manifest); the service exchanges the user's refresh token for that client at
  `auth.gog.com/token?grant_type=refresh_token&without_new_session=1`, and returns the user id with
  `2 << 56` OR-ed in. Unlocks then go to `gameplay.gog.com/clients/{gameClientId}/users/{userId}/…`.
- **The SDK is a shim.** `LIBRARY_INFO_REQUEST` asks where GOG's "peer" library is; the service must
  download it (`cfg.gog.com/desktop-galaxy-peer/7/master/files-{windows,osx}.json`) and say where.
- **Playtime is the launcher's job, not the service's.** Comet never records sessions; Heroic does it
  itself after a game exits: `POST gameplay.gog.com/games/{productId}/users/{userId}/sessions` with
  `{session_date (unix seconds), time (minutes)}`, expecting `201`, skipping sessions under a minute
  and queueing them while offline (`updateGOGPlaytime` in Heroic's `gog/games.ts`). Goggles does the
  same (`PlaytimeReporter`, queue in `playtime.json`, keyed by user): the desktop app's
  `PlaySessions` waits for the launched process — the game, `open -W`, or CrossOver's wrapper — and
  reports on exit, one session per game at a time so Play on a running game is not counted twice.
- **Product id or client id?** Both work for reads: `GameplayClient` reads achievements at
  `clients/{productId}/…` with Galaxy's own token, and `GalaxyGameplayClient` at
  `clients/{gameClientId}/…` with the game's. Writes go to the client id with the game's token, as
  Comet sends them — confirmed for both stats and achievements (below).
- Under Wine, some SDK versions also want a registered Windows service (Comet ships a dummy one).
  Hell is Us did not; an older SDK might.

**Confirmed against a real game (2026-11-14, Absolute Drift, native macOS, `libGalaxy64.dylib`):**

- The framing is exactly as above; Goggles re-encodes the captured frame byte for byte (test
  `A_frame_captured_from_a_real_game_decodes_as_expected`).
- The **first** message is `AUTH_INFO_REQUEST` — `client_id`, `client_secret`, `game_pid`, no
  `platform_type` or `openid`. This SDK never sent `LIBRARY_INFO_REQUEST`, so the peer download is
  not needed for every game; it is presumably a newer-SDK thing.
- The game's `client_id` (`52472569771423029`) is not its product id (`1136126792`); it is the
  `clientId` in the build manifest and in the installed `goggame-{id}.info`, so Goggles knows it
  before launch.
- Unanswered, it re-sent the identical request (same `oseq` 1, same connection) four times over
  about nine seconds, then went quiet; the game kept running.

**Answering auth (phase 2, same game, same day):** `CommunicationHandler` answers
`AUTH_INFO_REQUEST` with a refresh token issued to the *game's* client
(`AuthService.GetTokenForClientAsync` — `without_new_session=1`, not stored, and a 403 there means
"not owned", so it never raises `SignInRequired`), the `galaxyUserId` from `userData.json` with
`2 << 56` OR-ed in, and the username. Like Comet it first pushes `OVERLAY_STATE_CHANGE_NOTIFICATION`
(initialized) — Goggles has no overlay; it is sent because SDKs are known to work after it. The game
accepted the reply and immediately asked for, in order:

- three `sort 2 type 3` messages (Comet's "webbroker": topic subscriptions for push notifications —
  not decoded, not needed for achievements);
- `GET_USER_STATS_REQUEST` and `GET_USER_ACHIEVEMENTS_REQUEST`, both with the tagged user id;
- `GET_LEADERBOARDS_REQUEST`.

Unanswered, each is re-sent with the same `oseq` every few seconds. Comet never sends an error reply:
unimplemented requests get silence, an unowned game gets its connection closed
(a handler returns the `GalaxyOutcome` union — reply, `NoReply` or `RefuseConnection`), and a failed exchange still gets a reply without a token so the
game can run offline.

The rest still comes from Comet's source and the protocol definitions. `galaxy-service --capture
<dir>` is how each piece gets checked: it logs every message, answers nothing yet, and writes each
frame with credentials redacted (it answers what `CommunicationHandler` handles). Bodies it cannot decode
(other subprotocols) are written as received, so inspect captures before committing them.

**Achievements and stats (phase 3, built from Comet's source):** once a game has
signed in, its achievements and stats are fetched from `gameplay.gog.com/clients/{gameClientId}/
users/{userId}/{achievements,stats}` with the *game's* access token, by `GalaxyGameplayClient` — a
client deliberately outside `GogAuthHandler`, which would swap in Galaxy's token. Achievement and stat
ids are 64-bit numbers sent as strings; stats carry `type: int|float|avgrate`. Writes, as Comet makes
them: `POST …/achievements/{id}` with `{"date_unlocked": "2026-12-05T10:00:00+00:00"}` (or `null`,
which is how a clear is sent) and `POST …/stats/{id}` with `{"value": n}`.

The game is answered from a `GameplayLedger` — `<app data>/Goggles/gameplay/{galaxyUserId}/
{clientId}.json` — refreshed from GOG on the first request of each session. Unlocks, clears and stat
updates are written to the ledger and marked pending; the reply goes back at once and pending changes
are sent in the background after an unlock or clear, when the game disconnects, and when it next signs
in, so an offline unlock is not lost. That is Comet's design too (SQLite with a `changed` column).
Leaderboards, playtime and `DELETE_USER_*` (developer calls that wipe a game's progress on GOG) are
left unanswered.

**Confirmed live (2026-12-05, from the desktop app, native macOS builds):**

- Absolute Drift signed in, read its 20 achievements and 12 stats, and updated
  `TimeAirborneInFreeRoam` (a float). GOG accepted the stat on disconnect.
- The Coma 2: Vicious Sisters (client `52967903085470967`) sent `UNLOCK_USER_ACHIEVEMENT_REQUEST`
  for "Vicious Sisters" with its own unix `time`; Goggles replied, posted it in the same second, and
  GOG's achievements list then showed it unlocked at that time.
- Games report stats far more often than they change meaningfully: Absolute Drift sent 350 updates to
  one stat in about 80 seconds. Only the latest value goes to GOG, but the ledger file is rewritten
  for each, which could be debounced.
- If Galaxy or Comet is running, it holds the port and the game talks to it instead; the log says so
  (Heroic leaves Comet running after a game, which is easy to miss).

**In the desktop app (phase 4):** `GalaxyServiceHost` starts the service before the first Play and
keeps it until the app quits, rather than around each launch: Goggles usually cannot tell when a game
exits (`open` returns at once for a bundle, and a runner hands the game on to Wine), and Galaxy's own
service runs the whole time Galaxy does. Starting on first Play rather than at app start means Goggles
never takes port 9977 from Galaxy or Comet for someone who does not play through it; if the port is
taken, the game is answered by whoever holds it and Goggles tries again next launch. Sign-out stops the
service, since the handler remembers who is signed in. Every message and reply is logged, credentials
redacted, to `<app data>/Goggles/logs/galaxy.log`, replaced each run.

**Under CrossOver (confirmed 2026-12-06, Hell is Us, Windows build, CrossOver 26.2):** a game under
Wine opens real macOS sockets, so its SDK's connection to `127.0.0.1:9977` reaches Goggles' service
with nothing in between. Hell is Us signed in with its own client id (`55481474529838279`) and
three unlocks over the day reached GOG, none left pending. It did not need the registered Windows
service Comet fakes.

### Cloud saves (captured, not documented)

Shapes follow Heroic's gogdl (`saves.py`); `saves <productId> --os osx` checks them. Confirmed
2026-12-05 against The Coma 2 and Absolute Drift:

- **Where:** `GET remote-config.gog.com/components/galaxy_client/clients/{clientId}?component_version=2.0.45`,
  public, no token. `content` has a key per platform (`MacOS`, `Windows`), each with
  `cloudStorage.{enabled, locations[{name, location}]}`, beside a platform-less
  `content.cloudStorage.{quota}` (209715200, 200 MiB). Locations are templates:
  `<?APPLICATION_SUPPORT?>/unity.Funselektor Labs Inc..Absolute Drift/GOG_cloud` on macOS,
  `<?APPLICATION_DATA_LOCAL_LOW?>/…` on Windows. `name` (`saves`) prefixes the file names in storage.
- **Per platform, not per game.** The Coma 2 enables cloud saves on Windows and disables them on its
  macOS build (`enabled: false, locations: []`).
- **Storage:** `GET cloudstorage.gog.com/v1/{userId}/{clientId}` with `Accept: application/json`,
  signed with a token issued to the *game's* client (`AuthService.GetTokenForClientAsync`), and `userId`
  the `user_id` that token carries. Answers `200 []` for a game with nothing stored. For a game with cloud
  saves off everywhere (A.D. 2044: both platforms `enabled: false`, `quota: 0`) it answers
  `400 {"error":"not_enabled_for_client"}`; the sync never asks, since remote-config says so first.
- **It is OpenStack Swift** (`X-Openstack-Request-Id`, `X-Trans-Id`), with Swift's semantics.
  Round trip confirmed with Absolute Drift's `SaveGame.dat`:
  - `PUT …/{clientId}/{locationName}/{relative path}`, body gzipped, `Content-Encoding: gzip`,
    `Etag` = MD5 of the **gzipped** bytes, `X-Object-Meta-LocalLastModified` = the file's mtime in
    UTC ISO 8601 (`2026-12-05T09:35:18.007507+00:00`). Answers `201 Created` with an empty body.
  - The listing then holds `{bytes, last_modified, hash, name, content_type}`: `bytes` and `hash` are
    of the gzipped object, and **`last_modified` is the upload time, not the file's** — the local
    mtime comes back only as the `X-Object-Meta-Locallastmodified` header on a `GET` (or `HEAD`).
  - `GET …/{name}` serves the stored gzip as is, with `Content-Encoding: gzip`; an `HttpClient` with
    automatic decompression would inflate it silently. Inflated, it matched the original byte for byte.
- Because the hash covers gzip output, which differs between compressors, it cannot be compared with
  a local file. Change detection has to remember what was last synced (the hash seen, the mtime
  sent) rather than hash local files against the cloud.

**How Goggles syncs** (`Saves/`): `SaveSyncService` resolves the locations (`SaveLocationResolver`:
macOS home, or a Windows user profile — natively or, later, inside a Wine prefix), lists the cloud,
scans the folders, and lets `SaveSyncPlanner` compare both sides with `SaveSyncRecord`
(`<app data>/Goggles/saves/{userId}/{clientId}.json`: per file, the cloud hash plus the local size
and mtime after the last sync). Only one side changed → copy it; both → conflict. A file on both sides
with no record (a first sync) is downloaded and compared, and identical contents are simply recorded,
so a first sync against Galaxy's uploads does not ask about every file. Rules that keep a sync from
losing a save:

- **Nothing is deleted** on either side; a file missing on one side is copied back from the other.
- A real conflict is left alone and reported unless the caller passes `KeepLocal`/`KeepCloud`.
- A download over an existing file copies it to `saves/{userId}/backups/{clientId}/{time}/` first,
  is written beside its target and renamed into place, with the uploader's recorded mtime.
- Cloud names and location templates are GOG's input: `..` and empty segments are refused.
- **In the desktop app** (`Services/CloudSaves`, owned by the library screen like installs): Play
  syncs first and holds the game back on a conflict until "Keep this computer's" or "Keep the
  cloud's" is chosen; a sync that fails (offline) does not stop the game. The game's process is then
  watched and its saves synced when it exits — which is why `GameLauncher` starts a bundle with
  `open -W`, so `open` lasts as long as the app. Syncs for one game never overlap.
- **Under CrossOver or Wine** a Windows build's saves are in the runner's prefix:
  `WindowsRunner.UserProfile` is `<bottle>/drive_c/users/crossover` (CrossOver names every bottle's
  user `crossover`; seen in 26.2) or `<WINEPREFIX>/drive_c/users/$USER`, and
  `SaveLocationResolver.ForBuild` maps `AppData/{Roaming,Local,LocalLow}`, `Documents` and
  `Saved Games` into it. In a CrossOver bottle `Documents` is a link to `~/Documents`, so those saves
  are really in the Mac's own folder.
- **The sync record is kept per bottle** (`SaveLocationResolver.Scope`, the Windows profile; the
  record file name gets a hash of it). With one record per game, moving a game from bottle A to B and
  back would make A's untouched save look changed and upload it over B's newer one.
- **Waiting for exit works under CrossOver:** its `bin/wine` is a Perl wrapper that stays until the
  program exits (a 4 s `cmd /c ping` kept it for 5.9 s), so the after-exit sync is the same as for a
  native game. A game whose launcher starts the real game and exits would defeat it, natively too.
- The game page's ⋮ menu has **Open save folder** (a submenu when there are several locations), and
  the ☁ line an "Open folder" link. The folders come from the same remote-config locations
  (`SaveSyncService.GetSaveFoldersAsync`, no token), so a game whose platform has cloud saves turned
  off — The Coma 2 on macOS — has none to offer.
- The cloud storage client has automatic decompression off (`GogSession.CreateClient(decompress:
  false)`) and inflates objects itself; a `.DS_Store` is never uploaded.

### Extras and DLC on the detail page (captured, not documented)

`account/gameDetails/{id}.json` — already fetched for the hero image — also carries the goodies and
owned DLC shown on the Extras tab. Sampled across 26 games on 2026-11-15:

- `extras[]` is a plain array of `{manualUrl, name, type, info, size}`; 20 of 26 games had some.
  `size` is display text (`"5 MB"`), and `type` is not reliable — one `"avatars"` entry was a 3 GB
  installer. Only `downloads` has the awkward `[["English", {…}]]` shape.
- `manualUrl` (`/downloads/{slug}/{id}`) is fetched from embed.gog.com with the bearer token and
  redirects to a signed CDN URL whose last segment is the real file name. The transport follows the
  redirect and drops `Authorization` on the way. `EmbedClient.DownloadExtraAsync` refuses anything
  that is not an embed `/downloads/` path, since the token goes wherever that URL points.
- `dlcs[]` lists only DLC the account owns, each shaped like its parent (so it has its own `extras`).
  Unverified against a real entry: the account used so far owns no DLC.
- `textInformation` was empty for all 26; `features` lists Galaxy features (achievements, cloud
  saves, overlay), which Goggles mostly does not provide, so neither is shown. `changelog` is HTML
  up to ~70 KB and is not shown yet.

Goodies are saved under `~/Downloads/Goggles/<title>/`, not the library root, which holds only what
GOG's builds produce.

### The game page: store catalogue (captured, not documented)

`api.gog.com/v2/games/{id}?locale=en-US` is public — no token — and is the same source Heroic's game
page uses (its system requirements match row for row). HAL-shaped: `description` is store HTML
(`HtmlText.ToPlainText` flattens it); `_embedded` has `product.globalReleaseDate`, `developers[]`,
`publisher`, `tags[]` (genres), `features[]`, `screenshots[]._links.self.href` — a template with
`{formatter}` (`product_card_screenshot_748`, `1600`, …) — and `supportedOperatingSystems[]`, each
with `systemRequirements[]` of `{type: minimum|recommended, requirements[{id, name, description}]}`.
It answers 404 for products no longer listed. `_links.galaxyBackgroundImage` is the same 2560×670
art as gameDetails' `backgroundImage`, compressed half as hard; stretched across a window, the
difference is visible.

Two things GOG does not have: the sessions endpoint returns only `{"time_sum": 571}`, so "last
played" is recorded by Goggles at launch (`LocalGameState`), as Heroic records its own; and there is
no favourites list, so the heart is local too. Achievements carry `rarity` (percent) and
`rarity_level_description` (Common … Legendary), and some games send `\'` in their text —
`GameplayClient` unescapes it.

### Library cache

`LibraryCache` keeps the last sync in `library.json` beside the tokens. On launch the library screen
shows it at once and calls `SyncAsync(knownChecksum)`, which costs one `userData.json` request when
`checksum.games` is unchanged (measured ~0.4 s, against ~2–3 s for a full three-page sync). The
Refresh button always syncs in full. The checksum is only trusted for `LibraryCache.MaxAge` (a day),
because it tracks what is owned, not every field shown — a community rating can change without it.
The file is tied to the account id, ignored if it belongs to anyone else or is an older format, and
deleted on sign-out. Heroic, by comparison, caches its GOG library forever and re-fetches all of it
on every online refresh.

Pages after the first are fetched four at a time; the empty-page guard still stops in page order, so
a `totalPages` GOG over-reports costs at most one wasted batch.

### Install layout

`GameLibrary` owns it. A build goes into the library root under the directory name the manifest
gives it — nothing is wrapped, renamed or added:

```
~/Games/Goggles/Tyranny/…
~/Games/Goggles/absolutedrift.app/…
```

A game counts as installed when GOG's own `goggame-{productId}.info` marker is present, at the
install root or in `Contents/Resources` for a macOS bundle. That keeps the installed filter to a
single directory listing rather than a manifest fetch per game.

**Interrupted installs:** `PrepareFiles` sizes every file before fetching a chunk, and that marker
is small enough to arrive early, so an interrupted download used to leave a full-size but hollow
tree that read as installed — Baldur's Gate II was left with an 18 MB executable of pure zeros, and
Play launched it. A completion marker inside the install was built and removed deliberately, to keep
the install directory exactly as GOG produces it, so `UnfinishedInstalls` keeps the record in app
data instead (`unfinished-installs.json`): marked before the first byte, cleared only after the
download (and an update's file removal) completes, by the desktop app and the CLI alike. An
unfinished install is not installed — no Play, Install resumes it, the CLI's `play` refuses it.
Installs made before the record existed are not covered. Confirmed by interrupting a Hercules
download and giving it a readable marker over a still-empty `hercules.exe`.

### Install scripts and support files (captured, not documented)

Many Windows builds — about half in a survey of real builds — ship `goggame-{productId}.script` at the
install root: what Galaxy does after copying files. Some games will not start without it: Disney's
Hercules says "Hercules is not installed. Run SETUP from the CD." until the script's registry keys
exist. Heroic runs GOG's own `scriptinterpreter.exe` (from the redistributables) inside the prefix;
Goggles interprets the script itself (`Setup/`).

The shape: `{productId, actions[]}`, each action `{name, languages[], osBitness[]?, install?,
uninstall?}` and each step `{action, arguments}`. Every action seen in the survey:

| Action | What it does |
|---|---|
| `setRegistry` | `root` (`HKLM`/`HKEY_LOCAL_MACHINE`, `HKCU`/…), `subkey` (`\` or `/`), `valueName` (absent = key only, `""` = default), `valueType` (`string`, `dword`, `binary`, any case), `valueData`, `deleteSubkeys` |
| `delRegistry` | deletes a key; mostly on uninstall |
| `setIni` | `filename`, `section`, `keyName`, `keyValue`, `utf8` |
| `supportData` | copies `source` (file or folder) to `target`, `overwrite`; no `source` just creates the folder |
| `deleteData` | deletes a file |
| `savePath` | informational: where saves go |
| `Execute` | `executable`, `argument`, `workingDir`, `runAsAdmin`; a bare name is a support file (`galaxy_<game>_2.x.exe`) or the game's (`directplay.cmd`, `firewall.cmd`) |
| `installSDB` | a Windows compatibility database; Wine has none, so it is skipped there |

`conditions` (`onlyOnce`, `onLanguageChange`, `onVersionChange`) arrive as a list or as `""`, and
GOG once wrote `ValueData` for `valueData`. Placeholders: `{app}`, `{supportDir}` (once `%SUPPORT%`),
`{productID}`, `{userdocs}`, `{userappdata}`, `{localappdata}`; `{userdocs}/../Saved Games` is real,
so paths may climb but must end inside the install, the support directory or the Windows profile.
Braces with digits are GUIDs, not placeholders. Dwords are decimal or `$`-prefixed hex. Some binary
values are base64 of raw bytes; others (Hercules') of Latin-1 written out as UTF-8 — `RegistryFile`
tells them apart, an inference not yet checked against what Galaxy writes.

**How Goggles applies it** (`GameSetup`): before Play, for a Windows build, in the environment it is
about to run in — `WineEnvironment` over the game's runner, or `NativeWindowsEnvironment` (untested
on Windows). It runs when the installed build, the language or the environment differs from the last
run in `setup/{productId}.json` (`SetupRecord`), and each entry follows its conditions. Registry steps
are batched into one `.reg` file and imported with `reg import /reg:32`: GOG's interpreter is 32-bit,
so on 64-bit Windows its `HKLM\Software` keys land in `WOW6432Node`, where the games read them —
confirmed in a CrossOver bottle. A failed file or registry step leaves the setup incomplete, so the
next Play retries; a failed helper (`firewall.cmd` under Wine) is reported but not retried. An action
Goggles does not know is skipped and reported. Each run is logged to `logs/{productId}-setup.log`.
Uninstall runs the `uninstall` steps first, then deletes the support files and the record.

**Support files** are depot files flagged `support`. They are not part of the install: as in gogdl,
they go to a support directory per product, `<app data>/Goggles/support/{baseProductId}/{productId}/`,
which is the script's `{supportDir}`; `supportData` copies them into place (`app/lure.ini` →
`{app}/lure.ini` for Lure of the Temptress). `DownloadEngine` needs that directory for any build
that has them, and `BuildDiff` ignores them. Installs made before this put them inside the game
folder at their depot paths (`app/…`, `galaxy_*.exe`) — harmless, and not cleaned up.

### The desktop app's shape and look

After sign-in, `HomeViewModel` owns a top bar over three places — Library, Downloads, Settings
(⌘1–3, ⌘,) — and everything that must outlive a screen: the download queue, cloud-save syncs, play
sessions. Each place stays alive while hidden, so the library keeps its scroll and open page. The
look is Goggles' own rather than Galaxy's or Heroic's (both use a sidebar): the icon's violet
`#5B3FD0` as accent and amber `#F2A33A` for what wants attention, violet-tinted surfaces, pills for
navigation and toolbar buttons. Colours are `Gg*` resources with light and dark variants in
`App.axaml`; game pages stay dark whatever the theme.

- **Key shortcuts go on the window**, not a view: a view's `KeyBindings` fire only while something
  inside it has focus (nothing does after launch), and focus navigation takes the arrow keys before
  any binding sees them. The screenshot viewer catches its keys with a tunnelling handler on the
  window while it is open.
- **Downloads** (`InstallJobs`): one at a time, in an order the user can change (drag the handle, or
  the row's buttons), kept in `downloads.json` with the exact build so a restart resumes what was
  started — paused, so launching never starts a download unasked. Pause cancels and keeps the job;
  the engine's resume-by-rehash does the rest. Speed counts only network bytes, since a resume first
  re-hashes what is on disk, and the bar never moves backwards while it does.
- **Settings** (`settings.json`, `AppSettingsStore`): library folder (the CLI follows it), MiB or MB,
  theme, save snapshots to keep, default Windows runner (stored in `runners.json`). Every change
  applies at once. .NET has no human-readable size formatter, hence `ByteSize`.
- **Save snapshots** (`SaveSnapshots`): before and after any sync that moves a file, under
  `saves/{userId}/snapshots/{clientId}[-scope]/`; contents stored once by SHA-256, an unchanged
  snapshot not kept, the newest N kept. Restore snapshots what is there first and deletes nothing;
  the next sync uploads the restored files. This replaced copying files aside before a download.
- **Hidden games**: the library now fetches GOG's hidden products too (`LibraryCache` format 2), and
  shows them only under the Hidden filter. Hiding or showing from a game's page is local
  (`games.json`), since GOG's endpoint for it is undocumented; only choices that differ from GOG's
  are stored.
- **Rosetta**: on Apple Silicon without Rosetta, an Intel-only build — or any Windows build, since
  every Wine on macOS is x86_64 — fails with only "Bad CPU type". `Rosetta` reads the Mach-O header
  (thin or universal) and the game page says so before Play, with the command that installs it.
- **The error screen** (`Problems`): install, launch and setup failures and anything uncaught (UI
  thread or unobserved task) show full-window with Copy details / Copy log, and are appended to
  `logs/errors.log`. Expected failures (offline, refused sign-in) stay inline.

### Uninstalling

`GameUninstaller` deletes a directory tree, so it refuses unless all three hold: the target is
strictly inside the library root, it is a real directory rather than a symlink, and it contains
`goggame-{productId}.info` for the product being removed. The guards live in Core, not the UI, so
the CLI is protected too. The CLI's `uninstall` is a dry run unless given `--yes`.

UI notes: `GogSession` is the single composition root — both the app and the CLI build the client
stack through it, so they cannot drift. The library grid is a `ListBox` over `Controls/TileWrapPanel`:
as many columns as a 180 px minimum allows, each stretched to fill the row (a `WrapPanel` left a gap
of up to a whole tile on the right), with covers held at the 342x482 box-art shape by
`AspectRatioDecorator`. Neither virtualises; fine for a few hundred tiles, worth revisiting for
larger libraries. Covers load for the whole library at once, throttled to six concurrent fetches.
The owned-library endpoints only carry wide 196x110 tile art, so the portrait box art comes from
the catalogue's `_links.boxArtImage`, one lookup per game: `BoxArtIndex` keeps the answers in
`boxart.json` (255 games took about 30 s the first time; 7 had none and keep the tile art). Covers
are decoded at 256 px wide, about 90 MB for that library, against about 170 MB at full size.
Sign-in happens in the window on macOS: `Goggles.Desktop/Platform/MacWebView.cs` embeds a real `WKWebView`
through `NativeControlHost` and the Objective-C runtime, and the authorization code is taken from
the address once GOG redirects. No package and no bundled Chromium — the CEF-based Avalonia web
views would ship a browser, which is what avoiding Electron was meant to prevent. Elsewhere, and
behind a "sign in with your browser instead" link, the paste flow remains.

Three things that cost an evening and are easy to hit again:

- **Avalonia leaves the container view it wraps a native control in at a zero frame**, and AppKit
  views do not clip to their superview, so the page renders against an empty box at the window
  origin. `MacWebView.SyncFrame` positions the container itself, converting Avalonia's top-left
  coordinates to AppKit's bottom-left ones.
- **⌘V does nothing without an Edit menu.** macOS dispatches editing shortcuts through the main
  menu's key equivalents before the focused view sees them, and Avalonia provides no Edit menu.
  `MacEditMenu` builds one with AppKit directly — Avalonia's own `NativeMenu` did not work — and
  appends it to the existing menu bar, with nil targets so actions walk the responder chain.
- The web view identifies as Safari, because GOG serves a CAPTCHA more readily to a browser it does
  not recognise, and a CAPTCHA is the thing an embedded browser handles worst. It does so the way
  Safari does — WebKit's own user agent plus `applicationNameForUserAgent` = `Version/<installed
  Safari> Safari/605.1.15` — never a whole made-up string: GOG's login sits behind a Cloudflare check
  that refuses a user agent at odds with the engine, which broke Heroic's GOG sign-in (2.22.4).

Download engine notes: chunks are verified on both sides of decompression before touching disk;
resume works by re-hashing chunk ranges of pre-existing files rather than keeping a state file, so
there is nothing to corrupt or clean up. Files are pre-sized and written at offset via
`RandomAccess`, so parallel workers never contend. Retries rotate CDN endpoints and re-fetch the
secure link on 403, since signing tokens expire mid-download.

### Updates

`goggame-{id}.info` records the installed `buildId` but not its branch, so `UpdateStatus.Check` finds
that build in GOG's list (newest first, every branch) and compares it with the newest on the same
branch; a build GOG no longer lists is compared with the default branch. An update is the new build
downloaded over the old one — the engine re-hashes chunks in place and fetches only what differs —
followed by deleting what only the old build had (`BuildDiff`, `GameUpdater.RemoveFiles`, guarded
like the uninstaller). Deletion waits for a complete download, so a failed update never removes files
the old build still needs. Files are sized exactly to the manifest (they used to be only grown), so a
file that shrank keeps no tail of the old version.

Confirmed 2026-12-05 with Disney's Hercules (`1117508714`), 1.0 → 1.0 hotfix: 4 changed, 3 added,
1 removed (`winmm.dll`, replaced by `_inmm.dll` and `dxcfg`), 34 unchanged; 7 chunks downloaded, 47
kept, and the result passed a full SHA-256 verify. The desktop app checks installed games once per
build (`Update` badge on the tile, **Update** beside Play); GOG's own patch files (true delta
patching) are still not used.

Tokens are stored as plaintext JSON in `tokens.json` (mode 600) in the app data folder —
`~/Library/Application Support/Goggles/` on macOS, `~/.config/Goggles/` on Linux, `%APPDATA%\Goggles\`
on Windows (`Environment.SpecialFolder.ApplicationData`), beside `library.json` and the rest. OS-backed secure
storage slots in behind `ITokenStore` later.

Roughly in order: library cache (done, as JSON) → manifest resolution (spike first) → download engine → delta
patching (deferred; v1 can do full downloads only) → install → launch + cloud saves (done for native
builds and for Windows builds in a CrossOver bottle or Wine prefix). Windows titles
run through user-installed CrossOver or Wine; managing runners themselves (bottles, Wine builds,
Proton) is not planned for v1.
