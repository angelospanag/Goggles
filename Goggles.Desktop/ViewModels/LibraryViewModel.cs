using System.Collections.ObjectModel;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Catalog;
using Goggles.Core.Api.Embed;
using Goggles.Core.Downloads;
using Goggles.Core.Galaxy;
using Goggles.Core.Installs;
using Goggles.Core.Launching;
using Goggles.Core.Library;
using Goggles.Core.Manifests;
using Goggles.Core.Playtime;
using Goggles.Core.Saves;
using Goggles.Core.Setup;
using Goggles.Desktop.Services;

namespace Goggles.Desktop.ViewModels;

/// <summary>The owned-games grid.</summary>
public partial class LibraryViewModel : ViewModelBase
{
    private readonly LibrarySyncService _library;
    private readonly LibraryCache _cache;
    private readonly EmbedClient _embed;
    private readonly CoverImageCache _covers;
    private readonly GameStatsCache _stats;
    private readonly ITokenStore _tokens;
    private readonly ManifestResolver _manifests;
    private readonly InstallJobs _installs;
    private readonly CloudSaves _cloudSaves;
    private readonly PlaySessions _sessions;
    private readonly UnfinishedInstalls _unfinished;
    private readonly GameSetup _setup;
    private readonly Problems _problems;
    private string _installRoot;
    private readonly List<GameTileViewModel> _allGames = [];
    private readonly RunnerPreferences _runnerPreferences;
    private readonly CatalogClient _catalog;
    private readonly LocalGameState _gameState;
    private readonly BoxArtIndex _boxArt;
    private readonly GalaxyServiceHost _galaxy;

    /// <summary>Set while <see cref="ApplyFilter"/> refills the grid; see <see cref="OnSelectedGameChanged"/>.</summary>
    private bool _isRebuildingGrid;

    /// <summary>False until the first sync, which is the one allowed to start from the cache.</summary>
    private bool _hasRefreshed;

    /// <summary>Update checks already made, by product: the build checked and the answer. Kept per
    /// installed build, so re-showing the library does not ask again, and updating does.</summary>
    private readonly Dictionary<long, (string BuildId, bool HasUpdate)> _updateChecks = [];

    private CancellationTokenSource? _updateChecking;
    private CancellationTokenSource? _coverLoading;
    private CancellationTokenSource? _statsLoading;

    [ObservableProperty]
    public partial GameTileViewModel? SelectedGame { get; set; }

    [ObservableProperty]
    public partial GameDetailViewModel? Detail { get; set; }

    [ObservableProperty]
    public partial string? AccountName { get; set; }

    [ObservableProperty]
    public partial LibraryFilter Filter { get; set; } = LibraryFilter.All;

    [ObservableProperty]
    public partial int InstalledCount { get; set; }

    [ObservableProperty]
    public partial int HiddenCount { get; set; }

    [ObservableProperty]
    public partial LibrarySort Sort { get; set; } = LibrarySort.RecentlyPlayed;

    [ObservableProperty]
    public partial LibraryLayout Layout { get; set; } = LibraryLayout.Grid;

    /// <summary>Null means every genre; otherwise the one chosen from <see cref="Categories"/>.</summary>
    [ObservableProperty]
    public partial string? Category { get; set; }

    [ObservableProperty]
    public partial string Search { get; set; } = string.Empty;

    [ObservableProperty]
    public partial bool IsLoading { get; set; }

    [ObservableProperty]
    public partial string? Status { get; set; }

    [ObservableProperty]
    public partial string? Error { get; set; }

    public LibraryViewModel(
        LibrarySyncService library,
        LibraryCache cache,
        EmbedClient embed,
        CoverImageCache covers,
        GameStatsCache stats,
        ITokenStore tokens,
        ManifestResolver manifests,
        InstallJobs installs,
        CloudSaves cloudSaves,
        PlaySessions sessions,
        PlaytimeReporter playtime,
        UnfinishedInstalls unfinished,
        GameSetup setup,
        CatalogClient catalog,
        LocalGameState gameState,
        BoxArtIndex boxArt,
        GalaxyServiceHost galaxy,
        RunnerPreferences runnerPreferences,
        Problems problems,
        string installRoot)
    {
        _runnerPreferences = runnerPreferences;
        _problems = problems;
        _boxArt = boxArt;
        _galaxy = galaxy;
        _catalog = catalog;
        _gameState = gameState;
        _library = library;
        _cache = cache;
        _embed = embed;
        _covers = covers;
        _stats = stats;
        _tokens = tokens;
        _manifests = manifests;
        _unfinished = unfinished;
        _setup = setup;
        _installs = installs;
        _cloudSaves = cloudSaves;
        _sessions = sessions;
        _sessions.Ended += (_, productId) => _ = RefreshStatsAfterPlayAsync(productId);

        // Sessions played offline, or that GOG did not take last time, go out now.
        _ = FlushPlaytimeAsync(playtime);

        // The game's page may be closed by now, so the library restates what is installed itself.
        _installs.Started += (_, job) =>
        {
            if (FindGame(job.ProductId) is { } game)
            {
                game.Install = job;
                job.Cover ??= game.Cover;
            }
        };
        _installs.Ended += (_, _) =>
        {
            RefreshInstalledState();
            ApplyFilter();
            StartCheckingForUpdates();
        };
        _installRoot = installRoot;
    }

    public ObservableCollection<GameTileViewModel> Games { get; } = [];

    /// <summary>Genres actually present in this library, rather than a list GOG might change.</summary>
    public ObservableCollection<string> Categories { get; } = [];

    public int PlayableCount => _allGames.Count(game => !game.IsHidden && game.SupportsCurrentPlatform);

    public int FavoriteCount => _allGames.Count(game => !game.IsHidden && _gameState.IsFavorite(game.Id));

    /// <summary>Every product the account owns, hidden ones included — what depot filtering needs.</summary>
    public IReadOnlySet<long> OwnedProductIds() => _allGames.Select(game => game.Id).ToHashSet();

    /// <summary>Where games are installed; Settings changes it while the app runs.</summary>
    public string InstallRoot => _installRoot;

    /// <summary>Points the library at another folder and restates what is installed there. Running
    /// downloads keep the folder they started in.</summary>
    public void SetInstallRoot(string root)
    {
        if (root == _installRoot)
        {
            return;
        }

        _installRoot = root;
        _updateChecks.Clear();
        RefreshInstalledState();
        ApplyFilter();
        StartCheckingForUpdates();
    }

    /// <summary>Back to the grid from a game's page.</summary>
    public void CloseDetail()
    {
        Detail?.StopSlideshow();
        Detail?.Detach();
        Detail = null;
        SelectedGame = null;
    }

    /// <summary>Opens a game's page by product id, from outside the grid.</summary>
    public void OpenGame(long productId)
    {
        if (FindGame(productId) is { } game)
        {
            SelectedGame = null;
            SelectedGame = game;
        }
    }

    public bool IsEmpty => !IsLoading && Games.Count == 0;

    /// <summary>
    /// Syncs the library. The first time, the cached copy from the last run is shown straight away and
    /// GOG is asked only whether it changed — one request when it has not. The Refresh button always
    /// fetches in full, since pressing it says "show me what GOG has now".
    /// </summary>
    [RelayCommand]
    public async Task RefreshAsync()
    {
        IsLoading = true;
        Error = null;

        var userId = (await _tokens.LoadAsync())?.UserId;
        var cached = !_hasRefreshed && userId is not null ? await _cache.LoadAsync(userId) : null;
        var knownChecksum = _hasRefreshed ? null : _cache.ChecksumWorthTrusting(cached);
        _hasRefreshed = true;

        if (cached is not null)
        {
            Show(cached.Games, cached.AccountName);
            Status = $"{_allGames.Count} games · checking for changes…";
        }
        else
        {
            Status = "Syncing library…";
        }

        try
        {
            // Hidden games come too: they stay out of sight, but the Hidden filter lists them.
            var result = await _library.SyncAsync(knownChecksum, includeHidden: true);
            AccountName = result.AccountName ?? AccountName;

            if (result.Changed)
            {
                Show(result.Games, result.AccountName);

                if (userId is not null)
                {
                    await SaveToCacheAsync(userId, result);
                }
            }

            Status = $"{_allGames.Count} games";
        }
        // A rejected session also raises AuthService.SignInRequired, which takes the shell back to
        // sign-in; the message here only shows for the moment before it does, or for failures that
        // signing in again would not fix. A library shown from the cache stays on screen meanwhile.
        catch (Exception exception) when (exception is HttpRequestException or Core.Api.GogApiException
                                              or GogAuthException)
        {
            Error = exception.Message;
            Status = _allGames.Count > 0 ? $"{_allGames.Count} games" : null;
        }
        finally
        {
            IsLoading = false;
            OnPropertyChanged(nameof(IsEmpty));
        }
    }

    /// <summary>Replaces the library on screen.</summary>
    private void Show(IReadOnlyList<OwnedGame> games, string? accountName)
    {
        AccountName = accountName ?? AccountName;

        // GOG returns the library newest-purchase first; keeping the index preserves that
        // ordering, which would otherwise be lost the moment the grid sorts by title.
        _allGames.Clear();
        var hidden = _gameState.HiddenOverrides();
        _allGames.AddRange(games
            .Select((game, index) => new GameTileViewModel(game, _covers, _boxArt)
            {
                LibraryOrder = index,
                IsHidden = hidden.TryGetValue(game.Id, out var choice) ? choice : game.IsHidden,
            }));

        Categories.Clear();
        foreach (var category in _allGames
                     .Select(game => game.Category)
                     .OfType<string>()
                     .Distinct()
                     .OrderBy(name => name, StringComparer.CurrentCultureIgnoreCase))
        {
            Categories.Add(category);
        }

        RefreshInstalledState();
        ApplyFilter();
        StartCheckingForUpdates();
        OnPropertyChanged(nameof(PlayableCount));
        OnPropertyChanged(nameof(FavoriteCount));
        OnPropertyChanged(nameof(IsEmpty));

        StartLoadingCovers();
    }

    private async Task SaveToCacheAsync(string userId, LibrarySyncResult result)
    {
        try
        {
            await _cache.SaveAsync(userId, result);
        }
        catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
        {
            // The cache only makes the next launch faster; failing to write it costs nothing today.
        }
    }

    public int NotInstalledCount => _allGames.Count(game => !game.IsHidden) - InstalledCount;

    [RelayCommand]
    private void SetFilter(LibraryFilter filter) => Filter = filter;

    /// <summary>
    /// Works out which games are on disk. One directory listing of the library root — no manifests,
    /// no network — because the marker file GOG ships inside each install carries the product id.
    /// </summary>
    private GameTileViewModel? FindGame(long productId) => _allGames.Find(game => game.Id == productId);

    private static async Task FlushPlaytimeAsync(PlaytimeReporter playtime)
    {
        try
        {
            await playtime.FlushAsync();
        }
        catch (Exception exception) when (exception is GogApiException or GogAuthException or HttpRequestException
                                              or IOException or UnauthorizedAccessException)
        {
        }
    }

    private void StartCheckingForUpdates()
    {
        _updateChecking?.Cancel();
        _updateChecking?.Dispose();
        _updateChecking = new CancellationTokenSource();
        _ = CheckForUpdatesAsync(_updateChecking.Token);
    }

    /// <summary>One build-list request per installed game not yet checked at its current build.
    /// One at a time: installed games are few, and this is never urgent.</summary>
    private async Task CheckForUpdatesAsync(CancellationToken token)
    {
        foreach (var installed in new GameLibrary(_installRoot).Scan())
        {
            if (installed.BuildId is not { } buildId || FindGame(installed.ProductId) is not { } tile ||
                (_updateChecks.TryGetValue(installed.ProductId, out var known) && known.BuildId == buildId))
            {
                continue;
            }

            try
            {
                var status = await _manifests.CheckForUpdateAsync(
                    installed.ProductId, GameDetailViewModel.ChooseOs(tile.PlatformFlags), buildId, token);
                _updateChecks[installed.ProductId] = (buildId, status.IsUpdateAvailable);

                // Looked up again: a sync may have rebuilt the tiles meanwhile.
                if (FindGame(installed.ProductId) is { IsInstalled: true } current)
                {
                    current.HasUpdate = status.IsUpdateAvailable;
                }
            }
            catch (OperationCanceledException)
            {
                return;
            }
            catch (Exception exception) when (exception is GogApiException or GogAuthException or HttpRequestException)
            {
            }
        }
    }

    private void RefreshInstalledState()
    {
        var installed = new Dictionary<long, string?>();
        foreach (var game in new GameLibrary(_installRoot).Scan())
        {
            // An install that never completed has GOG's marker but not necessarily the game.
            if (!_unfinished.Contains(game.ProductId, game.InstallPath))
            {
                installed.TryAdd(game.ProductId, game.BuildId);
            }
        }

        foreach (var game in _allGames)
        {
            // GOG's marker file arrives early in a download, so a game still downloading is not
            // installed yet. Tiles are rebuilt by a sync, so the running job is handed over here too.
            game.Install = _installs.Find(game.Id);
            game.Install?.Cover ??= game.Cover;
            game.IsInstalled = game.Install is null && installed.ContainsKey(game.Id);
            game.HasUpdate = game.IsInstalled && installed[game.Id] is { } buildId &&
                             _updateChecks.TryGetValue(game.Id, out var check) && check.BuildId == buildId && check.HasUpdate;
        }

        InstalledCount = _allGames.Count(game => game.IsInstalled && !game.IsHidden);
        HiddenCount = _allGames.Count(game => game.IsHidden);
        OnPropertyChanged(nameof(NotInstalledCount));
    }

    partial void OnSearchChanged(string value) => ApplyFilter();

    partial void OnFilterChanged(LibraryFilter value) => ApplyFilter();

    partial void OnSortChanged(LibrarySort value) => ApplyFilter();

    partial void OnCategoryChanged(string? value) => ApplyFilter();

    [RelayCommand]
    private void SetSort(LibrarySort sort) => Sort = sort;

    [RelayCommand]
    private void ClearCategory() => Category = null;

    [RelayCommand]
    private void SetLayout(LibraryLayout layout) => Layout = layout;

    partial void OnLayoutChanged(LibraryLayout value)
    {
        if (value == LibraryLayout.List)
        {
            StartLoadingStats();
        }
    }

    partial void OnSelectedGameChanged(GameTileViewModel? value)
    {
        // Rebuilding the grid empties the ListBox, which drops its selection and writes null back
        // here. That is not the user leaving the game page.
        if (_isRebuildingGrid)
        {
            return;
        }

        if (value is null)
        {
            Detail?.Detach();
            Detail = null;
            return;
        }

        // Everything in the library is owned, which is exactly what depot filtering needs.
        var owned = OwnedProductIds();
        Detail?.StopSlideshow();
        Detail?.Detach();
        var detail = new GameDetailViewModel(
            value, _manifests, _installs, _cloudSaves, _sessions, _unfinished, _setup, _installRoot, owned, _embed, _covers, _stats, _tokens,
            _runnerPreferences, _catalog, _gameState, _galaxy, _problems);

        // Closed directly rather than through the selection, which may already be empty — the game
        // can drop out of the grid while its page is open (installing it under "Not installed").
        detail.BackRequested += (_, _) => CloseDetail();

        // Starting a game moves it to the front of "Recently played".
        detail.Played += (_, _) =>
        {
            if (Sort == LibrarySort.RecentlyPlayed)
            {
                ApplyFilter();
            }
        };

        detail.FavoriteChanged += (_, _) =>
        {
            OnPropertyChanged(nameof(FavoriteCount));
            ApplyFilter();
        };

        // Hiding a game takes it out of every filter but Hidden; its page stays open meanwhile.
        detail.HiddenChanged += (_, _) =>
        {
            RefreshInstalledState();
            OnPropertyChanged(nameof(PlayableCount));
            OnPropertyChanged(nameof(FavoriteCount));
            ApplyFilter();
        };

        // Installing or removing a game changes which filter it belongs in.
        detail.InstallStateChanged += (_, _) =>
        {
            RefreshInstalledState();
            ApplyFilter();
        };

        Detail = detail;

        // Resolving hits the network; the panel shows its own spinner while it does.
        _ = detail.LoadAsync();
    }

    /// <summary>
    /// Cancels the library-wide cover and stats loading. Called by the shell when this page is being
    /// left for sign-in, so hundreds of queued requests do not keep running against a session that
    /// is gone. Downloads belong to the home screen, which stops them itself.
    /// </summary>
    public void StopBackgroundWork()
    {
        _coverLoading?.Cancel();
        _statsLoading?.Cancel();
        _updateChecking?.Cancel();
    }

    private void ApplyFilter()
    {
        // Hidden games show only under Hidden, and nowhere else — search included.
        var matches = _allGames.Where(game => Filter == LibraryFilter.Hidden ? game.IsHidden : !game.IsHidden);
        matches = matches.Where(game => Filter switch
        {
            LibraryFilter.Installed => game.IsInstalled,
            LibraryFilter.NotInstalled => !game.IsInstalled,
            LibraryFilter.Playable => game.SupportsCurrentPlatform,
            LibraryFilter.Favorites => _gameState.IsFavorite(game.Id),
            _ => true,
        });

        if (Category is { Length: > 0 } category)
        {
            matches = matches.Where(game => game.Category == category);
        }

        if (Search.Trim() is { Length: > 0 } search)
        {
            matches = matches.Where(game => game.Matches(search));
        }

        var lastPlayed = Sort == LibrarySort.RecentlyPlayed ? _gameState.AllLastPlayed() : null;
        matches = Sort switch
        {
            LibrarySort.RecentlyAdded => matches.OrderBy(game => game.LibraryOrder),
            LibrarySort.RecentlyPlayed => matches
                .OrderByDescending(game => lastPlayed!.TryGetValue(game.Id, out var when) ? when : DateTimeOffset.MinValue)
                .ThenBy(game => game.LibraryOrder),
            LibrarySort.ReleaseDate => matches
                .OrderByDescending(game => game.ReleasedAt ?? DateTimeOffset.MinValue),
            _ => matches.OrderBy(game => game.Title, StringComparer.CurrentCultureIgnoreCase),
        };

        var selected = SelectedGame;
        _isRebuildingGrid = true;
        try
        {
            Games.Clear();
            foreach (var game in matches)
            {
                Games.Add(game);
            }

            // The open game keeps its highlight if it is still listed. Its page stays open either way.
            SelectedGame = selected is not null && Games.Contains(selected) ? selected : null;
        }
        finally
        {
            _isRebuildingGrid = false;
        }

        OnPropertyChanged(nameof(IsEmpty));
    }

    /// <summary>
    /// Covers arrive after the grid does. They are fetched for the whole library rather than only
    /// what is on screen — the cache throttles the requests, and a second launch reads from disk.
    /// </summary>
    private void StartLoadingCovers()
    {
        _coverLoading?.Cancel();
        _coverLoading?.Dispose();
        _coverLoading = new CancellationTokenSource();

        var token = _coverLoading.Token;

        foreach (var game in _allGames)
        {
            _ = LoadCoverAsync(game, token);
        }
    }

    private static async Task LoadCoverAsync(GameTileViewModel game, CancellationToken token)
    {
        try
        {
            await game.LoadCoverAsync(token);

            // A download restored after a restart joined the queue before covers existed.
            game.Install?.Cover ??= game.Cover;
        }
        catch (OperationCanceledException)
        {
            // A refresh replaced this load; nothing to do.
        }
    }

    /// <summary>
    /// Fetches achievement/playtime stats for the whole (filtered) library — but only once list
    /// view is actually opened (see <see cref="OnLayoutChanged"/>), unlike covers, which load
    /// unconditionally. Achievements/sessions are a per-product API call to an undocumented host,
    /// so this stays opt-in; the cache's throttle+TTL make repeat visits cheap, not the initial one.
    /// </summary>
    private void StartLoadingStats()
    {
        _statsLoading?.Cancel();
        _statsLoading?.Dispose();
        _statsLoading = new CancellationTokenSource();

        var token = _statsLoading.Token;

        _ = LoadStatsForLibraryAsync(token);
    }

    private async Task LoadStatsForLibraryAsync(CancellationToken token)
    {
        var tokens = await _tokens.LoadAsync(token);
        if (tokens?.UserId is not { } userId || !long.TryParse(userId, out var parsedUserId))
        {
            return;
        }

        // Fired concurrently, same as StartLoadingCovers — GameStatsCache's own throttle bounds
        // how many are actually in flight at once.
        foreach (var game in _allGames)
        {
            _ = LoadStatsAsync(game, _stats, parsedUserId, token);
        }
    }

    /// <summary>
    /// After a game exits, shows the achievements and play time it just earned rather than what the
    /// stats cache held from before. Unlocks reach GOG in the background — the last of them when the
    /// game disconnects — so this waits for those first, or GOG would answer with the old list.
    /// </summary>
    private async Task RefreshStatsAfterPlayAsync(long productId)
    {
        await _galaxy.WaitForPendingChangesAsync(TimeSpan.FromSeconds(10));
        _stats.Invalidate(productId);

        if (Detail is { } detail && detail.Tile.Id == productId)
        {
            detail.RefreshActivity();
        }

        if (Layout == LibraryLayout.List && FindGame(productId) is { } game)
        {
            var tokens = await _tokens.LoadAsync();
            if (tokens?.UserId is { } userId && long.TryParse(userId, out var parsedUserId))
            {
                await LoadStatsAsync(game, _stats, parsedUserId, CancellationToken.None);
            }
        }
    }

    private static async Task LoadStatsAsync(
        GameTileViewModel game,
        GameStatsCache stats,
        long userId,
        CancellationToken token)
    {
        try
        {
            await game.LoadStatsAsync(stats, userId, token);
        }
        catch (OperationCanceledException)
        {
            // A layout switch or refresh replaced this load; nothing to do.
        }
    }
}
