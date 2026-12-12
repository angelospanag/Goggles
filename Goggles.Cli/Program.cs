using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text.Json;
using Goggles.Cli;
using Goggles.Core;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.ContentSystem;
using Goggles.Core.Diagnostics;
using Goggles.Core.Downloads;
using Goggles.Core.Galaxy;
using Goggles.Core.Installs;
using Goggles.Core.Launching;
using Goggles.Core.Library;
using Goggles.Core.Manifests;
using Goggles.Core.Saves;
using Goggles.Core.Settings;
using Goggles.Core.Setup;

var arguments = args.ToList();
var dumpDirectory = TakeOption(arguments, "--dump");
var outputDirectory = TakeOption(arguments, "--out") ?? "fixtures";
var includeHidden = TakeFlag(arguments, "--hidden");
var withDepots = TakeFlag(arguments, "--depots");
var operatingSystem = TakeOption(arguments, "--os") ?? "windows";
var requestedBuild = TakeOption(arguments, "--build");
var requestedBranch = TakeOption(arguments, "--branch");
var requestedPath = TakeOption(arguments, "--path") ?? "/";
var requestedLanguage = TakeOption(arguments, "--lang") ?? "en-US";
var requestedBitness = TakeOption(arguments, "--bitness") ?? "64";
var verifyHashes = TakeFlag(arguments, "--verify");
var dryRun = TakeFlag(arguments, "--dry-run");
var assumeYes = TakeFlag(arguments, "--yes");
var libraryRoot = TakeOption(arguments, "--library");
var galaxyPort = int.TryParse(TakeOption(arguments, "--port"), out var port) ? port : CommunicationService.DefaultPort;
var captureDirectory = TakeOption(arguments, "--capture");
var requestedExtra = int.TryParse(TakeOption(arguments, "--extra"), out var extraIndex) ? extraIndex : (int?)null;
var downloadSaves = TakeFlag(arguments, "--download");
var uploadSaves = TakeFlag(arguments, "--upload");
var syncSaves = TakeFlag(arguments, "--sync");
var keepSide = TakeOption(arguments, "--keep");
var forceSetup = TakeFlag(arguments, "--force");
var parallelChunks = int.TryParse(TakeOption(arguments, "--parallel"), out var parsed) ? parsed : 4;
var command = arguments.FirstOrDefault();
var argument = arguments.Skip(1).FirstOrDefault();

var tokenStore = new FileTokenStore();
var tokenStorePath = tokenStore.Path;

try
{
    switch (command)
    {
        case "login":
            return await LoginAsync();

        case "whoami":
            return await WhoAmIAsync();

        case "library":
            return await LibraryAsync();

        case "stats":
            return await StatsAsync();

        case "details":
            return await DetailsAsync();

        case "logout":
            return await LogoutAsync();

        case "builds":
            return await BuildsAsync();

        case "manifest":
            return await ManifestAsync();

        case "securelink":
            return await SecureLinkAsync();

        case "chunk":
            return await ChunkAsync();

        case "resolve":
            return await ResolveAsync();

        case "download":
            return await DownloadAsync();

        case "play":
            return await PlayAsync();

        case "update":
            return await UpdateAsync();

        case "uninstall":
            return await UninstallGameAsync();

        case "setup":
            return await SetupAsync();

        case "galaxy-service":
            return await GalaxyServiceAsync();

        case "saves":
            return await SavesAsync();

        case null or "help" or "--help" or "-h":
            PrintUsage();
            return command is null ? 2 : 0;

        default:
            Console.Error.WriteLine($"Unknown command '{command}'.");
            PrintUsage();
            return 2;
    }
}
catch (GogAuthException exception)
{
    Console.Error.WriteLine($"Authentication failed: {exception.Message}");
    if (exception.ResponseBody is { Length: > 0 } body)
    {
        Console.Error.WriteLine(body);
    }

    return 1;
}
catch (GogApiException exception)
{
    Console.Error.WriteLine($"GOG request failed: {exception.Message}");
    return 1;
}
catch (HttpRequestException exception)
{
    Console.Error.WriteLine($"Could not reach GOG: {exception.Message}");
    return 1;
}
catch (InvalidDataException exception)
{
    Console.Error.WriteLine($"Bad data from GOG: {exception.Message}");
    return 1;
}

async Task<int> LoginAsync()
{
    using var clients = CreateSession();
    var url = clients.Auth.BuildAuthorizationUrl();

    Console.WriteLine("Opening GOG sign-in. If nothing happens, visit this URL yourself:");
    Console.WriteLine();
    Console.WriteLine($"  {url}");
    Console.WriteLine();
    TryOpenBrowser(url);

    Console.WriteLine("After signing in you will land on a blank-looking embed.gog.com page.");
    Console.WriteLine("Copy the full address from the browser's address bar and paste it here.");
    Console.Write("> ");

    var pasted = Console.ReadLine()?.Trim();
    if (string.IsNullOrEmpty(pasted))
    {
        Console.Error.WriteLine("Nothing pasted; aborting.");
        return 2;
    }

    // Accept either the whole redirect URL or a bare code, since people paste both.
    string code;
    if (Uri.TryCreate(pasted, UriKind.Absolute, out var redirect))
    {
        if (!clients.Auth.TryExtractCode(redirect, out var extracted))
        {
            Console.Error.WriteLine("That URL has no authorization code in it.");
            Console.Error.WriteLine("Expected something like https://embed.gog.com/on_login_success?origin=client&code=...");
            return 2;
        }

        code = extracted!;
    }
    else
    {
        code = pasted;
    }

    var tokens = await clients.Auth.ExchangeCodeAsync(code);
    Console.WriteLine();
    Console.WriteLine($"Signed in. Token expires {tokens.ExpiresAt:u}, stored at {tokenStorePath}");

    var user = await clients.Embed.GetUserDataAsync();
    Console.WriteLine($"Hello, {user.Username} ({user.Email}) — {user.PurchasedItems?.Games ?? 0} games owned.");

    return 0;
}

async Task<int> WhoAmIAsync()
{
    using var clients = CreateSession();
    var user = await clients.Embed.GetUserDataAsync();

    Console.WriteLine($"Username    {user.Username}");
    Console.WriteLine($"Email       {user.Email}");
    Console.WriteLine($"User id     {user.UserId}");
    Console.WriteLine($"Galaxy id   {user.GalaxyUserId}");
    Console.WriteLine($"Country     {user.Country}");
    Console.WriteLine($"Games       {user.PurchasedItems?.Games ?? 0}");
    Console.WriteLine($"Checksum    {user.Checksum?.Games}");

    return 0;
}

/// <summary>
/// Calls the same gameplay.gog.com endpoints <c>GameDetailViewModel</c>'s achievement/activity
/// loading does, but also prints the raw <c>/sessions</c> response body — this host has no
/// official documentation, so this is the only way to confirm
/// <c>GameplayClient.GetSessionSummaryAsync</c>'s decoding actually matches what GOG returns for a
/// real account.
/// </summary>
async Task<int> StatsAsync()
{
    if (argument is null || !long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: stats <productId>");
        return 2;
    }

    using var clients = CreateSession();
    var tokens = await clients.Auth.GetValidTokenAsync();
    if (tokens.UserId is not { } rawUserId || !long.TryParse(rawUserId, out var userId))
    {
        Console.Error.WriteLine("Signed-in token has no usable user id.");
        return 1;
    }

    var achievements = await clients.Gameplay.GetAchievementsAsync(productId, userId);
    var unlocked = achievements.Unlocked();
    Console.WriteLine($"Achievements: {unlocked.Count}/{achievements.Total} unlocked");
    foreach (var achievement in unlocked)
    {
        Console.WriteLine($"  - {achievement.Name} (unlocked {achievement.UnlockedAt:O})");
    }

    var summary = await clients.Gameplay.GetSessionSummaryAsync(productId, userId);
    Console.WriteLine(summary.Available
        ? $"Playtime: {summary.Minutes} minutes"
        : "Playtime: not available (unrecognized response shape)");

    using var rawHandler = new GogAuthHandler(clients.Auth) { InnerHandler = new HttpClientHandler() };
    using var rawClient = new HttpClient(rawHandler);

    var achievementsUrl = new Uri(GogHosts.Gameplay, $"clients/{productId}/users/{userId}/achievements");
    Console.WriteLine($"Raw achievements response ({achievementsUrl}):");
    Console.WriteLine(await rawClient.GetStringAsync(achievementsUrl));

    var sessionsUrl = new Uri(GogHosts.Gameplay, $"clients/{productId}/users/{userId}/sessions");
    Console.WriteLine($"Raw sessions response ({sessionsUrl}):");
    Console.WriteLine(await rawClient.GetStringAsync(sessionsUrl));

    return 0;
}

/// <summary>
/// Prints what <c>account/gameDetails/{id}.json</c> decodes to — the response the detail page
/// reads its hero art and game info from. Pair with <c>--dump</c> to keep the raw body.
/// </summary>
async Task<int> DetailsAsync()
{
    if (argument is null || !long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: details <productId>");
        return 2;
    }

    using var clients = CreateSession();
    var details = await clients.Embed.GetGameDetailsAsync(productId);
    if (details is null)
    {
        Console.Error.WriteLine($"GOG returned no details for {productId} — the account does not own it.");
        return 1;
    }

    if (requestedExtra is { } index)
    {
        if (index < 0 || index >= details.Extras.Count || details.Extras[index].ManualUrl is not { } manualUrl)
        {
            Console.Error.WriteLine($"No extra #{index}; this game has {details.Extras.Count} (numbered from 0).");
            return 2;
        }

        var stopwatch = Stopwatch.StartNew();
        var path = await clients.Embed.DownloadExtraAsync(manualUrl, outputDirectory);
        Console.WriteLine($"Saved {details.Extras[index].Name} to {path} ({Bytes(new FileInfo(path).Length)}, {stopwatch.Elapsed.TotalSeconds:N1}s)");
        return 0;
    }

    var indented = new JsonSerializerOptions { WriteIndented = true };
    Console.WriteLine(JsonSerializer.Serialize(details with { CdKey = details.CdKey is null ? null : "[redacted]" }, indented));

    return 0;
}

async Task<int> LibraryAsync()
{
    using var clients = CreateSession();
    var sync = clients.Library;

    var stopwatch = Stopwatch.StartNew();
    var result = await sync.SyncAsync(includeHidden: includeHidden);
    stopwatch.Stop();

    foreach (var game in result.Games.OrderBy(game => game.Title, StringComparer.CurrentCultureIgnoreCase))
    {
        var platforms = game.Platforms == GamePlatforms.None ? "-" : game.Platforms.ToString().Replace(", ", "/");
        var dlc = game.DlcCount > 0 ? $" +{game.DlcCount} DLC" : string.Empty;
        var hidden = game.IsHidden ? " [hidden]" : string.Empty;

        Console.WriteLine($"{game.Id,-12} {Truncate(game.Title, 48),-48} {platforms,-20}{dlc}{hidden}");
    }

    Console.WriteLine();
    Console.WriteLine(
        $"{result.Games.Count} games over {result.PagesFetched} page(s) in {stopwatch.ElapsedMilliseconds} ms.");
    Console.WriteLine($"Library checksum: {result.Checksum}");

    return 0;
}

async Task<int> LogoutAsync()
{
    using var clients = CreateSession();
    await clients.Auth.SignOutAsync();

    Console.WriteLine($"Cleared {tokenStorePath}");
    return 0;
}

async Task<int> BuildsAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: builds <productId> [--os windows|osx|linux]");
        return 2;
    }

    using var clients = CreateSession();
    var builds = await clients.Builds.GetBuildsAsync(productId, operatingSystem);

    Console.WriteLine($"{builds.Count} of {builds.TotalCount} builds for {productId} on {operatingSystem}");
    if (builds.HasPrivateBranches)
    {
        Console.WriteLine("(this product has private branches)");
    }

    Console.WriteLine();

    foreach (var build in builds.Items)
    {
        var branch = build.Branch ?? "public";
        var published = build.DatePublished?.ToString("yyyy-MM-dd") ?? "?";
        var tags = build.Tags.Count > 0 ? $" [{string.Join(',', build.Tags)}]" : string.Empty;

        Console.WriteLine(
            $"{build.BuildId,-22} gen{build.Generation}  {published}  {branch,-10} {build.VersionName}{tags}");
    }

    return 0;
}

async Task<int> ManifestAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: manifest <productId> [--os ...] [--build <id>] [--depots]");
        return 2;
    }

    using var clients = CreateSession();
    var builds = await clients.Builds.GetBuildsAsync(productId, operatingSystem);

    // GOG returns newest first across every branch, so the top entry is often a beta. Without an
    // explicit choice, take the newest build on the default branch (branch: null).
    var build = requestedBuild is not null
        ? builds.Items.FirstOrDefault(candidate => candidate.BuildId == requestedBuild)
        : requestedBranch is not null
            ? builds.Items.FirstOrDefault(candidate => candidate.Branch == requestedBranch)
            : builds.Items.FirstOrDefault(candidate => candidate.Branch is null);

    if (build is null)
    {
        Console.Error.WriteLine(
            $"No matching build for {productId} on {operatingSystem}. Try: builds {productId}");
        return 1;
    }

    if (build.Link is null)
    {
        Console.Error.WriteLine($"Build {build.BuildId} has no metadata link.");
        return 1;
    }

    Console.WriteLine(
        $"Build {build.BuildId} (generation {build.Generation}, branch {build.Branch ?? "default"}) — {build.VersionName}");
    Console.WriteLine($"  {build.Link}");
    Console.WriteLine();

    var json = await clients.Cdn.GetMetaJsonAsync(build.Link);
    var saved = Save($"build-{productId}-{operatingSystem}-{build.BuildId}.json", json);

    using var document = JsonDocument.Parse(json);
    Console.WriteLine($"Build metadata ({json.Length:N0} bytes decompressed) -> {saved}");
    JsonOutline.Print(document.RootElement);

    if (!withDepots)
    {
        Console.WriteLine();
        Console.WriteLine("Pass --depots to follow the depot manifests too.");
        return 0;
    }

    if (!document.RootElement.TryGetProperty("depots", out var depots) ||
        depots.ValueKind != JsonValueKind.Array)
    {
        Console.WriteLine();
        Console.WriteLine("No depots array in this build's metadata.");
        return 0;
    }

    var index = 0;
    foreach (var depot in depots.EnumerateArray())
    {
        if (!depot.TryGetProperty("manifest", out var manifest) ||
            manifest.GetString() is not { Length: > 0 } hash)
        {
            continue;
        }

        var depotJson = await clients.Cdn.GetMetaJsonAsync(hash);
        var depotPath = Save($"depot-{productId}-{operatingSystem}-{hash}.json", depotJson);

        Console.WriteLine();
        Console.WriteLine($"Depot {++index} ({depotJson.Length:N0} bytes decompressed) -> {depotPath}");

        // The first one is enough to read the shape; the rest are saved for later.
        if (index == 1)
        {
            using var depotDocument = JsonDocument.Parse(depotJson);
            JsonOutline.Print(depotDocument.RootElement);
        }
    }

    return 0;
}

async Task<int> SecureLinkAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: securelink <productId> [--path /]");
        return 2;
    }

    using var clients = CreateSession();
    var json = await clients.SecureLinks.GetSecureLinkJsonAsync(productId, requestedPath);
    var saved = Save($"securelink-{productId}.json", json);

    using var document = JsonDocument.Parse(json);
    Console.WriteLine($"Secure link for {productId}, path {requestedPath} -> {saved}");
    Console.WriteLine();
    JsonOutline.Print(document.RootElement, maxDepth: 5);

    return 0;
}

async Task<int> ChunkAsync()
{
    var compressedMd5 = arguments.Skip(2).FirstOrDefault();

    if (!long.TryParse(argument, out var productId) || compressedMd5 is null)
    {
        Console.Error.WriteLine("Usage: chunk <productId> <compressedMd5>");
        return 2;
    }

    using var clients = CreateSession();
    var link = await clients.SecureLinks.GetSecureLinkAsync(productId);
    var endpoint = link.SelectEndpoint();

    if (endpoint is null)
    {
        Console.Error.WriteLine($"No generation 2 endpoint offered for {productId}.");
        return 1;
    }

    var uri = endpoint.BuildChunkUri(compressedMd5);
    Console.WriteLine($"Endpoint {endpoint.EndpointName} (priority {endpoint.Priority})");
    Console.WriteLine($"  {uri.GetLeftPart(UriPartial.Path)}");
    Console.WriteLine();

    using var http = new HttpClient();
    var compressed = await http.GetByteArrayAsync(uri);

    var compressedHash = Convert.ToHexStringLower(MD5.HashData(compressed));
    Console.WriteLine($"Downloaded    {compressed.Length:N0} bytes");
    Console.WriteLine($"compressedMd5 {compressedHash}  {(compressedHash == compressedMd5 ? "OK" : "MISMATCH")}");

    var plain = CdnClient.DecompressToBytes(compressed);
    Console.WriteLine($"Inflated      {plain.Length:N0} bytes");
    Console.WriteLine($"md5           {Convert.ToHexStringLower(MD5.HashData(plain))}");

    return compressedHash == compressedMd5 ? 0 : 1;
}

async Task<int> ResolveAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: resolve <productId> [--os ...] [--branch ...] [--lang en-US]");
        return 2;
    }

    using var clients = CreateSession();
    var build = await clients.Manifests.ResolveAsync(productId, await ResolveOptionsAsync(clients));

    Console.WriteLine($"Build {build.BuildId} — {build.Platform} — install dir '{build.InstallDirectory}'");
    Console.WriteLine(
        $"{build.Files.Count:N0} files, {build.TotalChunks:N0} chunks, " +
        $"{Bytes(build.TotalSize)} on disk, {Bytes(build.TotalDownloadSize)} to download");

    if (build.Dependencies.Count > 0)
    {
        Console.WriteLine($"Dependencies: {string.Join(", ", build.Dependencies)}");
    }

    Console.WriteLine();

    foreach (var file in build.Files.OrderByDescending(file => file.Size).Take(15))
    {
        var executable = file.IsExecutable ? " *" : string.Empty;
        Console.WriteLine($"{Bytes(file.Size),12}  {file.Chunks.Count,4} chunks  {file.Path}{executable}");
    }

    if (build.Files.Count > 15)
    {
        Console.WriteLine($"… and {build.Files.Count - 15:N0} more");
    }

    return 0;
}

async Task<int> DownloadAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine(
            "Usage: download <productId> [--os ...] [--lang ...] [--parallel N] [--library <dir>]");
        return 2;
    }

    var options = new DownloadOptions
    {
        MaxParallelChunks = parallelChunks,
        VerifyFileHashes = verifyHashes,
    };

    using var clients = CreateSession(options);
    var build = await clients.Manifests.ResolveAsync(productId, await ResolveOptionsAsync(clients));

    var destination = new GameLibrary(LibraryRoot()).InstallPathFor(productId, build.InstallDirectory);
    Console.WriteLine($"Build {build.BuildId} -> {destination}");
    Console.WriteLine(
        $"{build.Files.Count:N0} files, {Bytes(build.TotalDownloadSize)} to fetch " +
        $"({Bytes(build.TotalSize)} installed), {parallelChunks} at a time");
    Console.WriteLine();

    // The same record the desktop app keeps: until this completes, the folder is not an install.
    clients.UnfinishedInstalls.Mark(productId, destination);
    var report = await clients.Downloads.DownloadAsync(
        build, destination, new Progress<DownloadProgress>(Render), supportDirectory: clients.Setup.SupportDirectoryFor(productId));
    clients.UnfinishedInstalls.Clear(productId);

    Console.WriteLine();
    Console.WriteLine(
        $"Done in {report.Duration.TotalSeconds:N1}s — {report.ChunksDownloaded:N0} chunks downloaded, " +
        $"{report.ChunksSkipped:N0} already present, {Bytes(report.BytesWritten)} written.");

    return 0;

    static void Render(DownloadProgress progress)
    {
        var path = progress.CurrentPath ?? string.Empty;
        Console.Write(
            $"\r{progress.Fraction,7:P1}  {progress.ChunksCompleted:N0}/{progress.TotalChunks:N0} chunks  " +
            $"{Truncate(path, 44),-44}");
    }
}

/// <summary>
/// Brings an installed game up to the newest build on its branch: download the new build over the
/// old one (unchanged chunks are kept), then delete what the new build no longer has.
/// </summary>
async Task<int> UpdateAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: update <productId> [--dry-run] [--os ...] [--library <dir>]");
        return 2;
    }

    if (new GameLibrary(LibraryRoot()).Find(productId) is not { BuildId: { } installedBuildId } installed)
    {
        Console.Error.WriteLine($"{productId} is not installed under {LibraryRoot()}, or its marker names no build.");
        return 1;
    }

    // A macOS build installs as the bundle; anything else is whatever --os says.
    var os = installed.InstallPath.EndsWith(".app", StringComparison.OrdinalIgnoreCase) ? "osx" : operatingSystem;
    using var clients = CreateSession(new DownloadOptions { MaxParallelChunks = parallelChunks, VerifyFileHashes = verifyHashes });
    var status = UpdateStatus.Check(await clients.Builds.GetBuildsAsync(productId, os), installedBuildId);

    Console.WriteLine($"{installed.Name ?? productId.ToString()} — installed build {installedBuildId} ({os})");
    if (!status.IsUpdateAvailable || status.Latest?.BuildId is not { } latestBuildId)
    {
        Console.WriteLine(status.Latest is null ? "GOG lists no build to compare with." : "Up to date.");
        return 0;
    }

    Console.WriteLine($"Update: build {latestBuildId}, {status.Latest.VersionName} ({status.Latest.DatePublished:yyyy-MM-dd})");

    var options = await ResolveOptionsAsync(clients) with { Os = os };
    var next = await clients.Manifests.ResolveAsync(productId, options with { BuildId = latestBuildId });

    // The installed build is needed only to know what to delete; one GOG no longer lists is not an
    // obstacle to updating, it just leaves the old build's extra files where they are.
    ResolvedBuild? current = null;
    try
    {
        current = await clients.Manifests.ResolveAsync(productId, options with { BuildId = installedBuildId });
    }
    catch (GogApiException exception)
    {
        Console.WriteLine($"  the installed build cannot be resolved ({exception.Message}); files it alone had will stay");
    }

    if (current is not null)
    {
        var diff = BuildDiff.Compare(current, next);
        Console.WriteLine(
            $"  {diff.Changed.Count} changed, {diff.Added.Count} added, {diff.Removed.Count} removed, {diff.Unchanged} unchanged " +
            $"— at most {Bytes(diff.DownloadSize)} to download");
        foreach (var file in diff.Changed.Take(10))
        {
            Console.WriteLine($"    changed {file.Path}");
        }

        foreach (var file in diff.Added.Take(10))
        {
            Console.WriteLine($"    added   {file.Path}");
        }

        foreach (var path in diff.Removed.Take(10))
        {
            Console.WriteLine($"    removed {path}");
        }
    }

    if (dryRun)
    {
        return 0;
    }

    if (!string.Equals(
            Path.GetFullPath(new GameLibrary(LibraryRoot()).InstallPathFor(productId, next.InstallDirectory)),
            Path.GetFullPath(installed.InstallPath),
            StringComparison.Ordinal))
    {
        Console.Error.WriteLine($"The new build installs to '{next.InstallDirectory}', not where the old one is; not updating in place.");
        return 1;
    }

    clients.UnfinishedInstalls.Mark(productId, installed.InstallPath);
    var report = await clients.Downloads.DownloadAsync(next, installed.InstallPath, supportDirectory: clients.Setup.SupportDirectoryFor(productId));
    var removed = current is null ? 0 : GameUpdater.RemoveFiles(installed.InstallPath, BuildDiff.Compare(current, next).Removed);
    clients.UnfinishedInstalls.Clear(productId);
    Console.WriteLine(
        $"Updated in {report.Duration.TotalSeconds:N1}s — {report.ChunksDownloaded:N0} chunks downloaded, " +
        $"{report.ChunksSkipped:N0} kept, {removed} file(s) removed.");
    return 0;
}

async Task<int> PlayAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: play <productId> [--library <dir>] [--dry-run]");
        return 2;
    }

    // Games installed by the desktop app land here; --library points at another install root.
    var root = LibraryRoot();
    var installed = new GameLibrary(root).Find(productId);

    if (installed is null)
    {
        Console.Error.WriteLine($"No install of {productId} found under {root}.");
        return 1;
    }

    if (new UnfinishedInstalls().Contains(productId, installed.InstallPath))
    {
        Console.Error.WriteLine($"The install in '{installed.InstallPath}' never finished; run download {productId} to complete it.");
        return 1;
    }

    var target = await GameLauncher.ResolveTargetAsync(installed.InstallPath, productId);

    if (target is null)
    {
        Console.Error.WriteLine($"'{installed.InstallPath}' has no runnable play task.");
        return 1;
    }

    Console.WriteLine($"Task         {target.Name}");
    Console.WriteLine($"Executable   {target.Executable}");
    Console.WriteLine($"Working dir  {target.WorkingDirectory}");
    Console.WriteLine($"Bundle       {target.Bundle ?? "-"}");
    Console.WriteLine($"Exists       {File.Exists(target.Executable)}");

    if (dryRun)
    {
        return 0;
    }

    new GameLauncher().Launch(target);
    Console.WriteLine("Launched.");

    return 0;
}

async Task<int> UninstallGameAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: uninstall <productId> [--library <dir>] [--yes]");
        return 2;
    }

    var root = LibraryRoot();
    var install = new GameLibrary(root).Find(productId);

    if (install is null)
    {
        Console.Error.WriteLine($"No install of {productId} found under {root}.");
        return 1;
    }

    var size = GameUninstaller.Measure(install.InstallPath);

    if (!assumeYes)
    {
        Console.WriteLine($"Would delete {install.InstallPath} ({Bytes(size)}).");
        Console.WriteLine("Re-run with --yes to actually remove it.");
        return 0;
    }

    try
    {
        // The script's uninstall steps first, in the bottle the desktop app would use; they read the install.
        await new GameSetup(new SetupRecord()).UninstallAsync(
            productId, install.InstallPath, requestedLanguage, GameSetup.EnvironmentFor(operatingSystem, ChooseRunner(productId)), Console.Out);

        var result = new GameUninstaller().Uninstall(root, install.InstallPath, productId);
        Console.WriteLine(result.Removed
            ? $"Removed {result.Path} — freed {Bytes(result.BytesFreed)}."
            : "Nothing to remove.");

        return 0;
    }
    catch (InvalidOperationException exception)
    {
        Console.Error.WriteLine(exception.Message);
        return 1;
    }
}

/// <summary>Applies an installed Windows build's install scripts, as the desktop app does before Play.</summary>
async Task<int> SetupAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: setup <productId> [--dry-run] [--force] [--lang <tag>] [--library <dir>]");
        return 2;
    }

    if (new GameLibrary(LibraryRoot()).Find(productId) is not { } install)
    {
        Console.Error.WriteLine($"No install of {productId} found under {LibraryRoot()}.");
        return 1;
    }

    var scripts = await GameSetup.LoadScriptsAsync(install.InstallPath, productId);
    if (scripts.Count == 0)
    {
        Console.WriteLine("No install script: nothing to set up.");
        return 0;
    }

    if (dryRun)
    {
        foreach (var script in scripts)
        {
            Console.WriteLine($"goggame-{script.ProductId}.script");
            foreach (var entry in script.Entries)
            {
                Console.WriteLine($"  {entry.Name,-32} {entry.Install?.ToString() ?? "-"}");
                if (entry.Uninstall is { } uninstall)
                {
                    Console.WriteLine($"  {"",-32} uninstall: {uninstall}");
                }
            }
        }

        return 0;
    }

    var runner = ChooseRunner(productId);
    if (GameSetup.EnvironmentFor("windows", runner) is not { } environment)
    {
        Console.Error.WriteLine("No Windows to set it up in: install CrossOver or Wine.");
        return 2;
    }

    var record = new SetupRecord();
    if (forceSetup)
    {
        record.Forget(productId);
    }

    var report = await new GameSetup(record).InstallAsync(productId, install.InstallPath, requestedLanguage, environment, Console.Out);
    Console.WriteLine(!report.Ran
        ? "Already set up in this environment (--force runs it again)."
        : $"{report.Applied} step(s) applied, {report.Problems.Count} problem(s).");
    return report.Problems.Count == 0 ? 0 : 1;
}

/// <summary>The runner the desktop app would use for a Windows build here; null on Windows itself.</summary>
WindowsRunner? ChooseRunner(long productId) =>
    OperatingSystem.IsWindows() ? null : new RunnerPreferences().Choose(productId, WindowsRunnerDiscovery.Find());

// The desktop app's choice, so both install to and launch from the same place.
string LibraryRoot() => libraryRoot ?? new AppSettingsStore().Load().EffectiveLibraryRoot;

/// <summary>
/// Builds can bundle DLC the account does not own, and GOG refuses to sign downloads for those, so
/// the owned set is fetched and handed to the resolver.
/// </summary>
async Task<ResolveOptions> ResolveOptionsAsync(GogSession session) => new()
{
    Os = operatingSystem,
    Branch = requestedBranch,
    BuildId = requestedBuild,
    Language = requestedLanguage,
    Bitness = requestedBitness,
    OwnedProductIds = (await session.Embed.GetOwnedProductIdsAsync()).ToHashSet(),
};

/// <summary>
/// Read-only spike for cloud saves. Shapes follow Heroic's gogdl (saves.py) and are unverified:
/// remote-config says where a game keeps its saves, cloudstorage.gog.com holds them, addressed by
/// the game's own client id and signed with a token issued to that client.
/// </summary>
async Task<int> SavesAsync()
{
    if (!long.TryParse(argument, out var productId))
    {
        Console.Error.WriteLine("Usage: saves <productId> [--os windows|osx] [--download --out <dir>]");
        return 2;
    }

    using var clients = CreateSession();
    var builds = await clients.Builds.GetBuildsAsync(productId, operatingSystem);
    var build = builds.Items.FirstOrDefault(candidate => candidate.Branch is null);
    if (build?.Link is null)
    {
        Console.Error.WriteLine($"No default-branch build for {productId} on {operatingSystem}.");
        return 1;
    }

    // The game's own Galaxy credentials live in the build manifest.
    using var manifest = JsonDocument.Parse(await clients.Cdn.GetMetaJsonAsync(build.Link));
    var clientId = manifest.RootElement.TryGetProperty("clientId", out var id) ? id.GetString() : null;
    var clientSecret = manifest.RootElement.TryGetProperty("clientSecret", out var secret) ? secret.GetString() : null;
    if (clientId is null || clientSecret is null)
    {
        Console.Error.WriteLine($"Build {build.BuildId} carries no client credentials.");
        return 1;
    }

    Console.WriteLine($"Product {productId}, build {build.BuildId} ({operatingSystem}), client {clientId}");
    Console.WriteLine();

    if (syncSaves)
    {
        return await SyncSavesAsync(clients, productId, manifest.RootElement, clientId, clientSecret);
    }

    using var http = new HttpClient(
        dumpDirectory is null
            ? new HttpClientHandler()
            : new ResponseDumpHandler(dumpDirectory, Console.Error) { InnerHandler = new HttpClientHandler() });

    var platformKey = operatingSystem switch { "osx" => "MacOS", "linux" => "Linux", _ => "Windows" };
    var saveLocations = new List<(string Name, string Template)>();

    // 1. Where the saves are. Public; gogdl sends no token.
    var configUri = new Uri(
        $"https://remote-config.gog.com/components/galaxy_client/clients/{clientId}?component_version=2.0.45");
    Console.WriteLine($"GET {configUri}");
    using (var response = await http.GetAsync(configUri))
    {
        var body = await response.Content.ReadAsStringAsync();
        Console.WriteLine($"  {(int)response.StatusCode} {response.StatusCode}, {body.Length:N0} bytes");
        if (response.IsSuccessStatusCode)
        {
            Console.WriteLine($"  -> {Save($"remote-config-{productId}.json", body)}");
            using var config = JsonDocument.Parse(body);
            if (config.RootElement.TryGetProperty("content", out var content) &&
                content.ValueKind == JsonValueKind.Object)
            {
                foreach (var platform in content.EnumerateObject())
                {
                    // Beside the platforms sits content.cloudStorage, holding only the quota.
                    if (platform.Name == "cloudStorage")
                    {
                        Console.WriteLine($"  quota: {platform.Value.GetProperty("quota")} bytes");
                        continue;
                    }

                    Console.WriteLine($"  {platform.Name}:");
                    if (!platform.Value.TryGetProperty("cloudStorage", out var storage))
                    {
                        Console.WriteLine("    (no cloudStorage)");
                        continue;
                    }

                    Console.WriteLine($"    enabled: {storage.GetProperty("enabled")}");
                    if (storage.TryGetProperty("locations", out var locations))
                    {
                        foreach (var location in locations.EnumerateArray())
                        {
                            Console.WriteLine($"    {location.GetProperty("name")}: {location.GetProperty("location")}");
                            if (platform.Name == platformKey && storage.GetProperty("enabled").GetBoolean())
                            {
                                saveLocations.Add((location.GetProperty("name").GetString()!,
                                    location.GetProperty("location").GetString()!));
                            }
                        }
                    }
                }
            }
        }
        else
        {
            Console.WriteLine($"  {body}");
        }
    }

    Console.WriteLine();

    // 2. A token for the game's own client, as the Galaxy service gets one.
    var gameTokens = await clients.Auth.GetTokenForClientAsync(clientId, clientSecret);
    Console.WriteLine($"Token for client {clientId}: user id {gameTokens.UserId}");

    var storageRoot = $"https://cloudstorage.gog.com/v1/{gameTokens.UserId}/{clientId}";

    if (uploadSaves)
    {
        Console.WriteLine();
        foreach (var (name, template) in saveLocations)
        {
            if (ResolveSaveLocation(template) is not { } directory)
            {
                Console.WriteLine($"  {name}: cannot resolve {template} on this machine");
                continue;
            }

            if (!Directory.Exists(directory))
            {
                Console.WriteLine($"  {name}: {directory} does not exist");
                continue;
            }

            foreach (var path in Directory.EnumerateFiles(directory, "*", SearchOption.AllDirectories))
            {
                var relative = Path.GetRelativePath(directory, path).Replace('\\', '/');
                var compressed = GzipBytes(await File.ReadAllBytesAsync(path));
                var modified = new DateTimeOffset(File.GetLastWriteTimeUtc(path), TimeSpan.Zero);

                // As gogdl sends it: gzipped body, Etag = MD5 of the gzipped bytes, and the local
                // modification time as ISO 8601 in UTC.
                using var put = new HttpRequestMessage(HttpMethod.Put, $"{storageRoot}/{name}/{relative}")
                {
                    Content = new ByteArrayContent(compressed),
                };
                put.Headers.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue("Bearer", gameTokens.AccessToken);
                put.Headers.TryAddWithoutValidation("Etag", Convert.ToHexStringLower(MD5.HashData(compressed)));
                put.Headers.TryAddWithoutValidation(
                    "X-Object-Meta-LocalLastModified",
                    modified.ToString("yyyy-MM-dd'T'HH:mm:ss.ffffff'+00:00'", System.Globalization.CultureInfo.InvariantCulture));
                put.Content.Headers.ContentEncoding.Add("gzip");

                using var putResponse = await http.SendAsync(put);
                var putBody = await putResponse.Content.ReadAsStringAsync();
                Console.WriteLine($"PUT {name}/{relative} ({compressed.Length:N0} bytes gzipped, modified {modified:O}): " +
                                  $"{(int)putResponse.StatusCode} {putResponse.StatusCode} {putBody}");
                foreach (var header in putResponse.Headers)
                {
                    Console.WriteLine($"      {header.Key}: {string.Join(",", header.Value)}");
                }
            }
        }

        Console.WriteLine();
    }

    // 3. What the cloud holds.
    using var list = new HttpRequestMessage(HttpMethod.Get, storageRoot);
    list.Headers.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue("Bearer", gameTokens.AccessToken);
    list.Headers.Accept.ParseAdd("application/json");
    Console.WriteLine($"GET {storageRoot}");
    using var listed = await http.SendAsync(list);
    var listing = await listed.Content.ReadAsStringAsync();
    Console.WriteLine($"  {(int)listed.StatusCode} {listed.StatusCode}, {listing.Length:N0} bytes");
    if (!listed.IsSuccessStatusCode)
    {
        Console.WriteLine($"  {listing}");
        return 1;
    }

    Console.WriteLine($"  -> {Save($"cloudstorage-{productId}.json", listing)}");
    using var files = JsonDocument.Parse(listing);
    if (files.RootElement.ValueKind != JsonValueKind.Array)
    {
        JsonOutline.Print(files.RootElement);
        return 0;
    }

    Console.WriteLine($"  {files.RootElement.GetArrayLength()} file(s):");
    foreach (var file in files.RootElement.EnumerateArray())
    {
        Console.WriteLine($"    {file}");
    }

    if (!downloadSaves)
    {
        Console.WriteLine();
        Console.WriteLine("Pass --download to fetch them into --out.");
        return 0;
    }

    // 4. The files themselves, written exactly as served so the encoding can be inspected.
    var saveRoot = Path.Combine(outputDirectory, $"saves-{productId}");
    foreach (var file in files.RootElement.EnumerateArray())
    {
        if (!file.TryGetProperty("name", out var nameElement) || nameElement.GetString() is not { } name)
        {
            continue;
        }

        var target = Path.GetFullPath(Path.Combine(saveRoot, name));
        if (!target.StartsWith(Path.GetFullPath(saveRoot) + Path.DirectorySeparatorChar, StringComparison.Ordinal))
        {
            Console.WriteLine($"  skipping {name}: escapes {saveRoot}");
            continue;
        }

        using var get = new HttpRequestMessage(HttpMethod.Get, $"{storageRoot}/{name}");
        get.Headers.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue("Bearer", gameTokens.AccessToken);
        using var fetched = await http.SendAsync(get);
        var bytes = await fetched.Content.ReadAsByteArrayAsync();
        Console.WriteLine($"  {name}: {(int)fetched.StatusCode}, {bytes.Length:N0} bytes, " +
                          $"Content-Encoding {string.Join(",", fetched.Content.Headers.ContentEncoding)}, " +
                          $"Content-Type {fetched.Content.Headers.ContentType}, " +
                          $"gzip magic {(bytes is [0x1F, 0x8B, ..] ? "yes" : "no")}");
        foreach (var header in fetched.Headers.Concat(fetched.Content.Headers)
                     .Where(header => header.Key.StartsWith("X-Object", StringComparison.OrdinalIgnoreCase)
                                      || header.Key.Equals("ETag", StringComparison.OrdinalIgnoreCase)
                                      || header.Key.Equals("Last-Modified", StringComparison.OrdinalIgnoreCase)))
        {
            Console.WriteLine($"      {header.Key}: {string.Join(",", header.Value)}");
        }

        if (fetched.IsSuccessStatusCode)
        {
            Directory.CreateDirectory(Path.GetDirectoryName(target)!);
            await File.WriteAllBytesAsync(target, bytes);

            // Compare with the local copy, through the location the name is prefixed with.
            var separator = name.IndexOf('/', StringComparison.Ordinal);
            var location = separator < 0 ? default : saveLocations.FirstOrDefault(l => l.Name == name[..separator]);
            if (location.Template is not null && ResolveSaveLocation(location.Template) is { } directory &&
                Path.Combine(directory, name[(separator + 1)..]) is var local && File.Exists(local))
            {
                var content = bytes is [0x1F, 0x8B, ..] ? GunzipBytes(bytes) : bytes;
                var localBytes = await File.ReadAllBytesAsync(local);
                var same = content.AsSpan().SequenceEqual(localBytes);
                Console.WriteLine($"      {(same ? "matches" : "DIFFERS FROM")} {local}{(bytes is [0x1F, 0x8B, ..] ? " after gunzip" : "")}");
            }
        }
    }

    Console.WriteLine($"  -> {saveRoot}");
    return 0;
}

/// <summary>What the desktop app will do around a play session, through Core's SaveSyncService.</summary>
async Task<int> SyncSavesAsync(GogSession clients, long productId, JsonElement manifest, string clientId, string clientSecret)
{
    var installDirectory = manifest.TryGetProperty("installDirectory", out var directory) ? directory.GetString() : null;
    var installPath = new GameLibrary(LibraryRoot()).InstallPathFor(productId, installDirectory);

    // A Windows build off Windows syncs the saves in the runner the desktop app would use for it.
    var runner = operatingSystem == "windows" && !OperatingSystem.IsWindows()
        ? new RunnerPreferences().Choose(productId, WindowsRunnerDiscovery.Find())
        : null;
    if (SaveLocationResolver.ForBuild(operatingSystem, installPath, runner) is not { } locations)
    {
        Console.Error.WriteLine($"No way to run {operatingSystem} builds here, so no saves to sync: install CrossOver or Wine.");
        return 2;
    }

    if (runner is not null)
    {
        Console.WriteLine($"Saves in {runner.DisplayName}: {runner.UserProfile}");
    }

    SaveConflictChoice? choice = keepSide switch
    {
        "local" => SaveConflictChoice.KeepLocal,
        "cloud" => SaveConflictChoice.KeepCloud,
        null => null,
        _ => throw new ArgumentException("--keep takes local or cloud."),
    };

    var result = await clients.SaveSync.SyncAsync(new SaveSyncRequest
    {
        ClientId = clientId,
        ClientSecret = clientSecret,
        Os = operatingSystem,
        Locations = locations,
        Conflicts = choice,
        SnapshotsToKeep = new AppSettingsStore().Load().SaveSnapshotsToKeep,
    });

    if (!result.Enabled)
    {
        Console.WriteLine($"GOG keeps no cloud saves for this game on {operatingSystem}.");
        return 0;
    }

    foreach (var name in result.Uploaded)
    {
        Console.WriteLine($"  uploaded   {name}");
    }

    foreach (var name in result.Downloaded)
    {
        Console.WriteLine($"  downloaded {name}");
    }

    foreach (var name in result.Conflicts)
    {
        Console.WriteLine($"  conflict   {name} (changed on both sides; sync again with --keep local|cloud)");
    }

    foreach (var template in result.UnresolvedLocations)
    {
        Console.WriteLine($"  skipped    {template} (no folder for it on this machine)");
    }

    if (result.SnapshotBefore is { } before)
    {
        Console.WriteLine($"  the local saves before this sync are in snapshot {before.Id}");
    }

    if (result.Uploaded.Count + result.Downloaded.Count + result.Conflicts.Count == 0)
    {
        Console.WriteLine("  in sync");
    }

    return result.Conflicts.Count > 0 ? 1 : 0;
}

/// <summary>The macOS templates seen so far; Windows ones need a Wine prefix to mean anything here.</summary>
static string? ResolveSaveLocation(string template)
{
    var home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
    var roots = new Dictionary<string, string>
    {
        ["<?APPLICATION_SUPPORT?>"] = Path.Combine(home, "Library", "Application Support"),
    };

    foreach (var (token, root) in roots)
    {
        if (template.StartsWith(token, StringComparison.Ordinal))
        {
            return root + template[token.Length..];
        }
    }

    return null;
}

static byte[] GzipBytes(byte[] data)
{
    using var output = new MemoryStream();
    using (var gzip = new System.IO.Compression.GZipStream(output, System.IO.Compression.CompressionLevel.Optimal))
    {
        gzip.Write(data);
    }

    return output.ToArray();
}

static byte[] GunzipBytes(byte[] data)
{
    using var input = new System.IO.Compression.GZipStream(new MemoryStream(data), System.IO.Compression.CompressionMode.Decompress);
    using var output = new MemoryStream();
    input.CopyTo(output);
    return output.ToArray();
}

string Save(string fileName, string json)
{
    Directory.CreateDirectory(outputDirectory);
    var path = Path.Combine(outputDirectory, fileName);

    // Reformatted on the way out: these are read by humans trying to work out the format.
    using var document = JsonDocument.Parse(json);
    File.WriteAllText(path, JsonSerializer.Serialize(document, new JsonSerializerOptions { WriteIndented = true }));

    return path;
}

async Task<int> GalaxyServiceAsync()
{
    if (captureDirectory is not null)
    {
        Directory.CreateDirectory(captureDirectory);
    }

    using var clients = CreateSession();
    // Disposed after the service (declared first), so changes still on their way to GOG get a moment to land.
    await using var handler = new CommunicationHandler(clients.Auth, clients.Embed, clients.GalaxyGameplay, log: Console.Error);

    var received = 0;
    await using var service = new CommunicationService(
        async (connection, message, cancellationToken) =>
        {
            Console.WriteLine($"[{connection.Id}] <- {CommunicationMessages.Describe(message)}");

            if (captureDirectory is not null)
            {
                var name = $"{Interlocked.Increment(ref received):D4}-c{connection.Id}-s{message.Sort}-t{message.Type}.bin";
                File.WriteAllBytes(Path.Combine(captureDirectory, name), GalaxyFraming.Encode(CommunicationMessages.Redact(message)));
            }

            var outcome = await handler.HandleAsync(connection, message, cancellationToken);
            Console.WriteLine(outcome switch
            {
                GalaxyMessage reply => $"[{connection.Id}] -> {CommunicationMessages.Describe(reply)}",
                NoReply or null => $"[{connection.Id}] -> (no answer)",
                RefuseConnection refusal => $"[{connection.Id}] -> (closing: {refusal.Reason})",
            });
            return outcome;
        },
        galaxyPort,
        Console.Error);

    try
    {
        service.Start();
    }
    catch (InvalidOperationException exception)
    {
        Console.Error.WriteLine(exception.Message);
        return 1;
    }

    Console.WriteLine($"Listening on {service.LocalEndpoint}. Launch a game; Ctrl+C to stop.");

    // Ctrl+C or a plain `kill`: either way, stop listening and close game connections cleanly.
    var stopped = new TaskCompletionSource();
    void Stop(PosixSignalContext context)
    {
        context.Cancel = true;
        stopped.TrySetResult();
    }

    using var interrupt = PosixSignalRegistration.Create(PosixSignal.SIGINT, Stop);
    using var terminate = PosixSignalRegistration.Create(PosixSignal.SIGTERM, Stop);
    await stopped.Task;
    return 0;
}

void PrintUsage()
{
    Console.WriteLine(
        """
        goggles — development harness for Goggles.Core

        Commands:
          login              Sign in to GOG and store the tokens
          whoami             Show the signed-in account
          library            Sync and list the owned library
          logout             Forget the stored tokens
          builds <id>        List content-system builds for a product
          manifest <id>      Fetch a build's metadata, decompress it and outline its shape
          securelink <id>    Fetch the signed CDN endpoints for a product's depot store
          chunk <id> <md5>   Download one depot chunk by compressedMd5 and verify it
          resolve <id>       Resolve a build into the file list that would be downloaded
          download <id>      Download a build into <library>/<installDirectory>
          play <id>          Launch an installed game (--dry-run resolves without starting it)
          update <id>        Update an installed game to the newest build on its branch
                             (--dry-run shows what would change)
          uninstall <id>     Delete an installed game (dry run unless --yes)
          setup <id>         Apply an installed Windows build's install script in the game's bottle;
                             --dry-run lists its steps, --force runs them again
          details <id>       Print a game's account details (extras, owned DLC, links);
                             --extra <n> downloads extra n into --out instead
          stats <id>         Print achievement/playtime stats, plus the raw sessions response body
                              (gameplay.gog.com is undocumented — this is how to verify decoding
                              against a real account)
          saves <id>         Where GOG says a game keeps its saves, and what its cloud storage holds;
                             --download also fetches each file into --out; --upload first sends
                             the local saves (macOS locations only) — that writes to the account;
                             --sync runs a real sync (--keep local|cloud settles conflicts)
          galaxy-service     Stand in for Galaxy's local Communication Service, logging every message a
                             game sends it; answers sign-in, achievements and stats, so
                             unlocks reach GOG

        Options:
          --hidden           Include hidden products (library)
          --os <name>        windows | osx | linux (default: windows)
          --build <id>       Which build to fetch (default: newest on the default branch)
          --branch <name>    Pick the newest build on a named branch instead
          --depots           Also follow the depot manifests (manifest)
          --lang <tag>       Depot language to install (default: en-US)
          --bitness <bits>   32 or 64 (default: 64)
          --parallel <n>     Concurrent chunk downloads (default: 4)
          --verify           Re-check every finished file's SHA-256
          --path <path>      Content store path for securelink (default: /)
          --library <dir>    Where games are installed (default: ~/Games/Goggles)
          --out <dir>        Where to save fetched manifests (default: fixtures)
          --dump <dir>       Write every raw response to <dir>, for building test fixtures
          --port <n>         Port for galaxy-service (default: 9977, which games expect)
          --capture <dir>    Also save each message galaxy-service receives, credentials redacted
        """);
}

static void TryOpenBrowser(Uri url)
{
    try
    {
        Process.Start(new ProcessStartInfo(url.ToString()) { UseShellExecute = true })?.Dispose();
    }
    catch (Exception exception)
    {
        // Headless machines and locked-down desktops both land here; the printed URL still works.
        Console.Error.WriteLine($"  (could not open a browser automatically: {exception.Message})");
    }
}

GogSession CreateSession(DownloadOptions? downloadOptions = null) => GogSession.Create(
    tokenStore,
    downloadOptions,
    dumpDirectory is null
        ? null
        : inner => new ResponseDumpHandler(dumpDirectory, Console.Error) { InnerHandler = inner });

static string Bytes(long value) => value switch
{
    >= 1L << 30 => $"{value / (double)(1L << 30):N2} GiB",
    >= 1L << 20 => $"{value / (double)(1L << 20):N1} MiB",
    >= 1L << 10 => $"{value / (double)(1L << 10):N0} KiB",
    _ => $"{value} B",
};

static string Truncate(string value, int length) =>
    value.Length <= length ? value : string.Concat(value.AsSpan(0, length - 1), "…");

static string? TakeOption(List<string> arguments, string name)
{
    var index = arguments.IndexOf(name);
    if (index < 0)
    {
        return null;
    }

    if (index + 1 >= arguments.Count)
    {
        throw new ArgumentException($"{name} needs a value.");
    }

    var value = arguments[index + 1];
    arguments.RemoveRange(index, 2);

    return value;
}

static bool TakeFlag(List<string> arguments, string name) => arguments.Remove(name);
