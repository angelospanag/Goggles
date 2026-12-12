using System.Collections.ObjectModel;
using System.Diagnostics;
using System.Globalization;
using Avalonia.Media.Imaging;
using Avalonia.Threading;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Catalog;
using Goggles.Core.Api.Catalog.Models;
using Goggles.Core.Api.Embed;
using Goggles.Core.Api.Embed.Models;
using Goggles.Core.Api.Gameplay.Models;
using Goggles.Core.Downloads;
using Goggles.Core.Galaxy;
using Goggles.Core.Installs;
using Goggles.Core.Launching;
using Goggles.Core.Library;
using Goggles.Core.Manifests;
using Goggles.Core.Saves;
using Goggles.Core.Setup;
using Goggles.Desktop.Services;

namespace Goggles.Desktop.ViewModels;

/// <summary>Full-page detail view for the selected game: store text and screenshots, the install
/// itself, achievements, system requirements and goodies.</summary>
public partial class GameDetailViewModel : ViewModelBase
{
    /// <summary>Descriptions longer than this start folded, with "Show more".</summary>
    private const int LongDescription = 420;

    private const int CollapsedDescriptionLines = 5;

    /// <summary>Thumbnails are shown about 140 px wide; twice that keeps them sharp on a Retina screen.</summary>
    private const int ThumbnailDecodeWidth = 280;

    /// <summary>How long each screenshot stays up while the carousel plays.</summary>
    private static readonly TimeSpan SlideInterval = TimeSpan.FromSeconds(6);

    private readonly ManifestResolver _manifests;
    private readonly InstallJobs _installs;
    private readonly CloudSaves _cloudSaves;
    private readonly PlaySessions _sessions;
    private readonly UnfinishedInstalls _unfinished;
    private readonly GameSetup _setup;
    private readonly string _installRoot;
    private readonly EmbedClient _embed;
    private readonly CoverImageCache _covers;
    private readonly GameStatsCache _stats;
    private readonly ITokenStore _tokens;
    private readonly CatalogClient _catalog;
    private readonly LocalGameState _gameState;
    private readonly DispatcherTimer _slideTimer = new() { Interval = SlideInterval };

    /// <summary>The install this page is showing, if one is running; it outlives the page.</summary>
    private InstallJob? _job;
    private ResolvedBuild? _build;
    private LaunchTarget? _launchTarget;
    private readonly GalaxyServiceHost _galaxy;
    private readonly Problems _problems;
    private IReadOnlyList<Achievement> _allAchievementsRaw = [];

    [ObservableProperty]
    public partial DetailTab ActiveTab { get; set; } = DetailTab.Info;

    [ObservableProperty]
    public partial Bitmap? Hero { get; set; }

    [ObservableProperty]
    public partial bool IsLoadingActivity { get; set; }

    [ObservableProperty]
    public partial bool IsLoadingProgress { get; set; }

    [ObservableProperty]
    public partial int AchievementsUnlocked { get; set; }

    [ObservableProperty]
    public partial int AchievementsTotal { get; set; }

    public bool HasAnyAchievements => AchievementsTotal > 0;

    partial void OnAchievementsTotalChanged(int value) => OnPropertyChanged(nameof(HasAnyAchievements));

    [ObservableProperty]
    public partial bool IsResolving { get; set; }

    [ObservableProperty]
    public partial bool IsDownloading { get; set; }

    [ObservableProperty]
    public partial bool IsInstalled { get; set; }

    [ObservableProperty]
    public partial string? Error { get; set; }

    [ObservableProperty]
    public partial double Progress { get; set; }

    [ObservableProperty]
    public partial string? ProgressText { get; set; }

    [ObservableProperty]
    public partial bool CanPlay { get; set; }

    /// <summary>Name of the play task, shown beside the button rather than on it.</summary>
    [ObservableProperty]
    public partial string? PlayLabel { get; set; }

    [ObservableProperty]
    public partial bool IsConfirmingUninstall { get; set; }

    [ObservableProperty]
    public partial string? InstalledSize { get; set; }

    private readonly IReadOnlySet<long> _ownedProductIds;
    private readonly RunnerPreferences _runnerPreferences;

    /// <summary>Set while the runner list is being filled, so preselecting one is not mistaken
    /// for the user choosing it.</summary>
    private bool _isLoadingRunners;

    [ObservableProperty]
    public partial WindowsRunner? SelectedRunner { get; set; }

    public GameDetailViewModel(
        GameTileViewModel tile,
        ManifestResolver manifests,
        InstallJobs installs,
        CloudSaves cloudSaves,
        PlaySessions sessions,
        UnfinishedInstalls unfinished,
        GameSetup setup,
        string installRoot,
        IReadOnlySet<long> ownedProductIds,
        EmbedClient embed,
        CoverImageCache covers,
        GameStatsCache stats,
        ITokenStore tokens,
        RunnerPreferences runnerPreferences,
        CatalogClient catalog,
        LocalGameState gameState,
        GalaxyServiceHost galaxy,
        Problems problems)
    {
        _galaxy = galaxy;
        _problems = problems;
        _catalog = catalog;
        _gameState = gameState;
        _slideTimer.Tick += (_, _) => NextScreenshot();
        Tile = tile;
        _manifests = manifests;
        _installs = installs;
        _cloudSaves = cloudSaves;
        _sessions = sessions;
        _unfinished = unfinished;
        _setup = setup;
        Saves = cloudSaves.For(tile.Id);

        // Opening the page of a game that is still downloading picks the download back up.
        if (installs.Find(tile.Id) is { } job)
        {
            Attach(job);
        }
        _installRoot = installRoot;
        _ownedProductIds = ownedProductIds;
        _embed = embed;
        _covers = covers;
        _stats = stats;
        _tokens = tokens;
        _runnerPreferences = runnerPreferences;
    }

    /// <summary>Raised when the game is started, so the library's "Recently played" order can follow.</summary>
    public event EventHandler? Played;

    /// <summary>Raised when the heart is toggled, so the library's Favourites filter can follow.</summary>
    public event EventHandler? FavoriteChanged;

    /// <summary>Raised when the game is hidden or shown, so the library's filters can follow.</summary>
    public event EventHandler? HiddenChanged;

    /// <summary>Raised after an install or an uninstall, so the library can restate what is on disk.</summary>
    public event EventHandler? InstallStateChanged;

    /// <summary>Raised when the back arrow is pressed; the library owns returning to itself
    /// (same event-based pattern as <see cref="InstallStateChanged"/> and
    /// <see cref="LibraryViewModel.SignOutRequested"/>).</summary>
    public event EventHandler? BackRequested;

    public GameTileViewModel Tile { get; }

    public string Title => Tile.Title;

    public string? RatingStars => Tile.RatingStars;

    public string? RatingTooltip => Tile.RatingTooltip;

    public ObservableCollection<AchievementActivityGroup> ActivityGroups { get; } = [];

    /// <summary>The Achievements tab's full list — locked and unlocked. Built lazily the first time
    /// that tab is opened (see <see cref="OnActiveTabChanged"/>), not alongside the Info tab's
    /// activity feed: fetching every achievement's icon (not just unlocked ones) is real extra cost
    /// that shouldn't be paid unless the tab is actually viewed.</summary>
    public ObservableCollection<AchievementProgressItem> AllAchievements { get; } = [];

    partial void OnActiveTabChanged(DetailTab value)
    {
        if (value == DetailTab.Achievements && AllAchievements.Count == 0 && _allAchievementsRaw.Count > 0)
        {
            _ = BuildProgressListAsync();
        }
    }

    [ObservableProperty]
    public partial bool HasActivity { get; set; }

    /// <summary>Goodies for this game and for any DLC of it the account owns.</summary>
    public ObservableCollection<GameExtraItem> Extras { get; } = [];

    /// <summary>Titles of the DLC the account owns — gameDetails lists no others.</summary>
    public ObservableCollection<string> OwnedDlcs { get; } = [];

    [ObservableProperty]
    public partial bool IsLoadingDetails { get; set; }

    [ObservableProperty]
    public partial bool HasExtras { get; set; }

    [ObservableProperty]
    public partial bool HasOwnedDlcs { get; set; }

    [ObservableProperty]
    public partial Uri? ForumLink { get; set; }

    /// <summary>Where goodies are saved: one folder per game under the user's Downloads, since the
    /// library root holds exactly what GOG's builds produce and nothing else.</summary>
    public string ExtrasDirectory => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.UserProfile),
        "Downloads",
        "Goggles",
        string.Concat(Title.Select(c => Path.GetInvalidFileNameChars().Contains(c) ? '_' : c)).Trim());

    [RelayCommand]
    private void Back()
    {
        StopSlideshow();
        BackRequested?.Invoke(this, EventArgs.Empty);
    }

    [RelayCommand]
    private void SetTab(DetailTab tab) => ActiveTab = tab;

    /// <summary>Opens the game's real GOG store page in the system's default browser — same
    /// pattern <see cref="LoginViewModel"/> already uses to open the sign-in URL.</summary>
    [RelayCommand]
    private void OpenStorePage()
    {
        if (Tile.Slug is not { Length: > 0 } slug)
        {
            return;
        }

        var url = $"https://www.gog.com/game/{slug}";
        Process.Start(new ProcessStartInfo(url) { UseShellExecute = true })?.Dispose();
    }

    [RelayCommand]
    private void OpenForum()
    {
        if (ForumLink is { } link)
        {
            Process.Start(new ProcessStartInfo(link.ToString()) { UseShellExecute = true })?.Dispose();
        }
    }

    // ---- Store text, people and dates, from the public catalogue ----

    [ObservableProperty]
    public partial string? Description { get; set; }

    [ObservableProperty]
    public partial bool IsDescriptionExpanded { get; set; }

    public bool HasLongDescription => Description is { Length: > LongDescription };

    /// <summary>0 means unlimited, which is how Avalonia spells "expanded".</summary>
    public int DescriptionMaxLines => HasLongDescription && !IsDescriptionExpanded ? CollapsedDescriptionLines : 0;

    public string DescriptionToggleText => IsDescriptionExpanded ? "Show less" : "Show more";

    partial void OnDescriptionChanged(string? value)
    {
        OnPropertyChanged(nameof(HasLongDescription));
        OnPropertyChanged(nameof(DescriptionMaxLines));
    }

    partial void OnIsDescriptionExpandedChanged(bool value)
    {
        OnPropertyChanged(nameof(DescriptionMaxLines));
        OnPropertyChanged(nameof(DescriptionToggleText));
    }

    [RelayCommand]
    private void ToggleDescription() => IsDescriptionExpanded = !IsDescriptionExpanded;

    public ObservableCollection<string> Genres { get; } = [];

    [ObservableProperty]
    public partial string? Developer { get; set; }

    [ObservableProperty]
    public partial string? Publisher { get; set; }

    [ObservableProperty]
    public partial string? ReleaseDate { get; set; }

    [ObservableProperty]
    public partial string? Features { get; set; }

    [ObservableProperty]
    public partial string? TimePlayed { get; set; }

    [ObservableProperty]
    public partial string? LastPlayed { get; set; }

    /// <summary>The platform of the build this page installs, as people write it.</summary>
    public string PlatformName => TargetOs switch
    {
        "osx" => "macOS",
        "linux" => "Linux",
        _ => "Windows",
    };

    // ---- System requirements ----

    public ObservableCollection<RequirementGroup> Requirements { get; } = [];

    [ObservableProperty]
    public partial bool HasRequirements { get; set; }

    [ObservableProperty]
    public partial bool IsLoadingCatalog { get; set; }

    // ---- Screenshot carousel ----

    public ObservableCollection<ScreenshotItem> Screenshots { get; } = [];

    [ObservableProperty]
    public partial bool HasScreenshots { get; set; }

    [ObservableProperty]
    public partial ScreenshotItem? SelectedScreenshot { get; set; }

    /// <summary>The selected screenshot at full size; its thumbnail stands in until that arrives.</summary>
    [ObservableProperty]
    public partial Bitmap? LargeScreenshot { get; set; }

    [ObservableProperty]
    public partial bool IsSlideshowPlaying { get; set; } = true;

    public string SlideshowGlyph => IsSlideshowPlaying ? "❚❚" : "▶";

    public string SlideshowTip => IsSlideshowPlaying ? "Pause" : "Play slideshow";

    partial void OnIsSlideshowPlayingChanged(bool value)
    {
        OnPropertyChanged(nameof(SlideshowGlyph));
        OnPropertyChanged(nameof(SlideshowTip));
        RestartSlideTimer();
    }

    partial void OnSelectedScreenshotChanged(ScreenshotItem? value)
    {
        LargeScreenshot = value?.Thumbnail;

        // A choice made by hand gets the full interval before the carousel moves on.
        RestartSlideTimer();

        if (value is not null)
        {
            _ = LoadLargeScreenshotAsync(value);
        }
    }

    [RelayCommand]
    private void ToggleSlideshow() => IsSlideshowPlaying = !IsSlideshowPlaying;

    /// <summary>Stops the carousel's timer; called when the page is left, so a closed page does not
    /// keep fetching screenshots in the background.</summary>
    public void StopSlideshow()
    {
        _isClosed = true;
        _slideTimer.Stop();
    }

    private bool _isClosed;

    /// <summary>Set once the catalogue's background is showing, so gameDetails' blurrier copy
    /// arriving later does not replace it.</summary>
    private bool _hasCatalogHero;

    private void RestartSlideTimer()
    {
        _slideTimer.Stop();

        if (IsSlideshowPlaying && Screenshots.Count > 1 && !_isClosed)
        {
            _slideTimer.Start();
        }
    }

    private void NextScreenshot()
    {
        if (Screenshots.Count == 0)
        {
            return;
        }

        var index = SelectedScreenshot is null ? -1 : Screenshots.IndexOf(SelectedScreenshot);
        SelectedScreenshot = Screenshots[(index + 1) % Screenshots.Count];
    }

    private async Task LoadLargeScreenshotAsync(ScreenshotItem item)
    {
        var large = await _covers.LoadRawAsync(item.Screenshot.At(Screenshot.Large));

        // The carousel may have moved on while this was downloading.
        if (large is not null && ReferenceEquals(SelectedScreenshot, item))
        {
            LargeScreenshot = large;
        }
    }

    // ---- Favourite ----

    [ObservableProperty]
    public partial bool IsFavorite { get; set; }

    public string FavoriteGlyph => IsFavorite ? "♥" : "♡";

    public string FavoriteTip => IsFavorite ? "Remove from favourites" : "Add to favourites";

    partial void OnIsFavoriteChanged(bool value)
    {
        OnPropertyChanged(nameof(FavoriteGlyph));
        OnPropertyChanged(nameof(FavoriteTip));
    }

    [RelayCommand]
    private void ToggleFavorite()
    {
        IsFavorite = !IsFavorite;
        _gameState.SetFavorite(Tile.Id, IsFavorite);
        FavoriteChanged?.Invoke(this, EventArgs.Empty);
    }

    // ---- Hidden ----

    public bool IsHidden => Tile.IsHidden;

    public string HideMenuText => IsHidden ? "Show in library" : "Hide from library";

    /// <summary>Kept here rather than sent to GOG; see <see cref="LocalGameState.IsHidden"/>.</summary>
    [RelayCommand]
    private void ToggleHidden()
    {
        Tile.IsHidden = !Tile.IsHidden;
        _gameState.SetHidden(Tile.Id, Tile.IsHidden, Tile.IsHiddenOnGog);
        OnPropertyChanged(nameof(IsHidden));
        OnPropertyChanged(nameof(HideMenuText));
        HiddenChanged?.Invoke(this, EventArgs.Empty);
    }

    // ---- Screenshot viewer ----

    /// <summary>The screenshot shown full-window, or null when the viewer is closed.</summary>
    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(IsViewerOpen), nameof(ViewerPosition))]
    [NotifyCanExecuteChangedFor(nameof(NextInViewerCommand), nameof(PreviousInViewerCommand))]
    public partial ScreenshotItem? ViewerScreenshot { get; set; }

    [ObservableProperty]
    public partial Bitmap? ViewerImage { get; set; }

    public bool IsViewerOpen => ViewerScreenshot is not null;

    /// <summary>"3 / 12".</summary>
    public string? ViewerPosition => ViewerScreenshot is null
        ? null
        : $"{Screenshots.IndexOf(ViewerScreenshot) + 1} / {Screenshots.Count}";

    private bool _wasPlayingBeforeViewer;

    [RelayCommand]
    private void OpenViewer()
    {
        if (SelectedScreenshot is not { } shown)
        {
            return;
        }

        // The carousel would otherwise change what is behind the viewer, and the viewer's own
        // position, while it is open.
        _wasPlayingBeforeViewer = IsSlideshowPlaying;
        IsSlideshowPlaying = false;
        ShowInViewer(shown);
    }

    [RelayCommand]
    private void CloseViewer()
    {
        if (ViewerScreenshot is null)
        {
            return;
        }

        SelectedScreenshot = ViewerScreenshot;
        ViewerScreenshot = null;
        ViewerImage = null;
        IsSlideshowPlaying = _wasPlayingBeforeViewer;
    }

    // Only while the viewer is open, so the arrow keys are not taken from the rest of the page.
    [RelayCommand(CanExecute = nameof(IsViewerOpen))]
    private void NextInViewer() => StepViewer(+1);

    [RelayCommand(CanExecute = nameof(IsViewerOpen))]
    private void PreviousInViewer() => StepViewer(-1);

    private void StepViewer(int step)
    {
        if (ViewerScreenshot is not { } shown || Screenshots.Count == 0)
        {
            return;
        }

        var index = (Screenshots.IndexOf(shown) + step + Screenshots.Count) % Screenshots.Count;
        ShowInViewer(Screenshots[index]);
    }

    private void ShowInViewer(ScreenshotItem item)
    {
        ViewerScreenshot = item;
        ViewerImage = item.Thumbnail;
        _ = LoadViewerImageAsync(item);
    }

    /// <summary>The 1600 px rendition, the largest GOG offers; the thumbnail stands in meanwhile.</summary>
    private async Task LoadViewerImageAsync(ScreenshotItem item)
    {
        var large = await _covers.LoadRawAsync(item.Screenshot.At(Screenshot.Large));
        if (large is not null && ReferenceEquals(ViewerScreenshot, item))
        {
            ViewerImage = large;
        }
    }

    // ---- Rosetta ----

    /// <summary>Set when this game needs Rosetta on an Apple Silicon Mac that does not have it.</summary>
    [ObservableProperty]
    public partial string? RosettaWarning { get; set; }

    public string RosettaCommand => Rosetta.InstallCommand;

    private void UpdateRosettaWarning()
    {
        RosettaWarning = _launchTarget is { } target && !Rosetta.IsInstalled() &&
                         Rosetta.IsNeededFor(target, NeedsRunner ? SelectedRunner : null)
            ? NeedsRunner
                ? "CrossOver and Wine run on Intel code, which this Mac needs Rosetta for, and Rosetta is not installed."
                : "This game is built for Intel Macs only, which needs Rosetta, and Rosetta is not installed."
            : null;
    }

    [RelayCommand]
    private async Task CopyRosettaCommandAsync()
    {
        if (Avalonia.Application.Current?.ApplicationLifetime is
            Avalonia.Controls.ApplicationLifetimes.IClassicDesktopStyleApplicationLifetime { MainWindow.Clipboard: { } clipboard })
        {
            await Avalonia.Input.Platform.ClipboardExtensions.SetTextAsync(clipboard, Rosetta.InstallCommand);
            ProgressText = "Copied. Paste it into Terminal; macOS asks to confirm.";
        }
    }

    // ---- Restore saves ----

    /// <summary>The snapshots offered by "Restore saves…", newest first; empty while it is closed.</summary>
    public ObservableCollection<SaveSnapshotItem> Snapshots { get; } = [];

    [ObservableProperty]
    public partial bool IsRestoreOpen { get; set; }

    /// <summary>The snapshot waiting for "Restore" to be confirmed.</summary>
    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(IsConfirmingRestore))]
    public partial SaveSnapshotItem? PendingRestore { get; set; }

    public bool IsConfirmingRestore => PendingRestore is not null;

    public bool HasNoSnapshots => Snapshots.Count == 0;

    [RelayCommand]
    private async Task OpenRestoreAsync()
    {
        Snapshots.Clear();
        PendingRestore = null;
        if (SaveRequest() is { } request && (await _tokens.LoadAsync())?.UserId is { } userId)
        {
            foreach (var snapshot in _cloudSaves.ListSnapshots(request, userId))
            {
                Snapshots.Add(new SaveSnapshotItem(snapshot));
            }
        }

        OnPropertyChanged(nameof(HasNoSnapshots));
        IsRestoreOpen = true;
    }

    [RelayCommand]
    private void CloseRestore()
    {
        IsRestoreOpen = false;
        PendingRestore = null;
    }

    [RelayCommand]
    private void AskRestore(SaveSnapshotItem item) => PendingRestore = item;

    [RelayCommand]
    private void CancelRestore() => PendingRestore = null;

    [RelayCommand]
    private async Task RestoreAsync()
    {
        if (PendingRestore is not { } item || SaveRequest() is not { } request ||
            (await _tokens.LoadAsync())?.UserId is not { } userId)
        {
            return;
        }

        PendingRestore = null;
        IsRestoreOpen = false;
        await _cloudSaves.RestoreAsync(Tile.Id, request, userId, item.Snapshot);
    }

    // ---- Installation tab ----

    [ObservableProperty]
    public partial string? VersionName { get; set; }

    [ObservableProperty]
    public partial string? BuildId { get; set; }

    [ObservableProperty]
    public partial string? DownloadSize { get; set; }

    [ObservableProperty]
    public partial string? FileCount { get; set; }

    /// <summary>Installed size when on disk, otherwise what installing will take.</summary>
    public string? SizeText => InstalledSize ?? (_build is null ? null : $"{Bytes(_build.TotalSize)} when installed");

    partial void OnInstalledSizeChanged(string? value) => OnPropertyChanged(nameof(SizeText));

    /// <summary>"CrossOver" or "Wine" — what a Windows build will be started through.</summary>
    public string? RunnerKind => SelectedRunner switch
    {
        CrossOverRunner => "CrossOver",
        WineRunner => "Wine",
        _ => null,
    };

    public string? RunnerBottleLabel => SelectedRunner switch
    {
        CrossOverRunner => "CrossOver bottle",
        WineRunner => "Wine prefix",
        _ => null,
    };

    public string? RunnerBottle => SelectedRunner switch
    {
        CrossOverRunner crossOver => crossOver.Bottle,
        WineRunner wine => wine.Prefix,
        _ => null,
    };

    [RelayCommand]
    private void RevealInstall()
    {
        if (InstallPath is { } path && Directory.Exists(path))
        {
            Reveal(path);
        }
    }

    // ---- Play with logs ----

    /// <summary>Where "Play with logs" writes, one file per game, replaced on each such launch.</summary>
    public string LogPath => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "logs",
        $"{Tile.Id}.log");

    [ObservableProperty]
    public partial bool HasLog { get; set; }

    /// <summary>What the last setup in a bottle did, step by step; replaced each time setup runs.</summary>
    public string SetupLogPath => Path.ChangeExtension(LogPath, null) + "-setup.log";

    /// <summary>The language builds are resolved for, and so the one scripts are applied for.</summary>
    private static readonly string Language = new ResolveOptions().Language;

    [RelayCommand]
    private void OpenLog()
    {
        if (File.Exists(LogPath))
        {
            Process.Start(new ProcessStartInfo(LogPath) { UseShellExecute = true })?.Dispose();
        }
    }

    /// <summary>Opens a folder in the system file manager. A macOS bundle is a folder too, and
    /// <c>open</c> on it would start the game, so it is revealed instead.</summary>
    private static void Reveal(string path)
    {
        if (OperatingSystem.IsMacOS())
        {
            var open = new ProcessStartInfo("open") { UseShellExecute = false };
            open.ArgumentList.Add("-R");
            open.ArgumentList.Add(path);
            Process.Start(open)?.Dispose();
        }
        else
        {
            Process.Start(new ProcessStartInfo(path) { UseShellExecute = true })?.Dispose();
        }
    }

    public string? InstallPath { get; private set; }

    /// <summary>This game's cloud saves; shared with the library, so a sync after the game exits shows here.</summary>
    public GameSaves Saves { get; }

    /// <summary>Where the game keeps its saves on this computer, as GOG names them for cloud saves.</summary>
    public ObservableCollection<SaveFolderItem> SaveFolders { get; } = [];

    public bool HasOneSaveFolder => SaveFolders.Count == 1;

    /// <summary>Several locations get a submenu, one entry per location name.</summary>
    public bool HasManySaveFolders => SaveFolders.Count > 1;

    private async Task LoadSaveFoldersAsync(ResolvedBuild build, string installPath)
    {
        SaveFolders.Clear();
        if (build.ClientId is { } clientId &&
            SaveLocationResolver.ForBuild(TargetOs, installPath, NeedsRunner ? SelectedRunner : null) is { } locations)
        {
            foreach (var folder in await _cloudSaves.GetSaveFoldersAsync(clientId, TargetOs, locations))
            {
                SaveFolders.Add(new SaveFolderItem(folder, OpenSaveFolder));
            }
        }

        OnPropertyChanged(nameof(HasOneSaveFolder));
        OnPropertyChanged(nameof(HasManySaveFolders));
    }

    [RelayCommand]
    private void OpenFirstSaveFolder()
    {
        if (SaveFolders.FirstOrDefault() is { } first)
        {
            OpenSaveFolder(first.Directory);
        }
    }

    /// <summary>Opened rather than revealed, so the saves themselves are what Finder shows.</summary>
    private void OpenSaveFolder(string directory)
    {
        if (!Directory.Exists(directory))
        {
            Error = $"No saves yet: {directory} appears once the game first saves.";
            return;
        }

        Error = null;
        Process.Start(new ProcessStartInfo(directory) { UseShellExecute = true })?.Dispose();
    }

    /// <summary>
    /// Whether Goggles can sync this game's saves: installed, natively or with a runner whose prefix
    /// is known (a Windows build keeps its saves in there), and a manifest with Galaxy credentials.
    /// Whether GOG keeps cloud saves for it at all is only known after the first sync.
    /// </summary>
    public bool CanSyncSaves => IsInstalled && SaveRequest() is not null;

    partial void OnIsInstalledChanged(bool value)
    {
        OnPropertyChanged(nameof(CanSyncSaves));
        SyncSavesCommand.NotifyCanExecuteChanged();
    }

    /// <summary>
    /// Whether the game was already on disk when this panel opened — distinct from
    /// <see cref="IsInstalled"/>, which also becomes true the moment an install finishes.
    /// </summary>
    public bool WasInstalledBefore { get; private set; }

    /// <summary>
    /// GOG serves a build per platform. Prefer the one this machine can actually run; fall back to
    /// Windows, which is downloadable even though Goggles cannot launch it yet.
    /// </summary>
    public string TargetOs { get; private set; } = "windows";

    /// <summary>
    /// A Windows build on macOS or Linux, which only starts through Wine or CrossOver.
    /// </summary>
    public bool NeedsRunner => TargetOs == "windows" && !OperatingSystem.IsWindows();

    /// <summary>The Wine and CrossOver setups found on this machine.</summary>
    public ObservableCollection<WindowsRunner> Runners { get; } = [];

    /// <summary>A Windows build with nothing installed to run it.</summary>
    public bool HasNoRunner => NeedsRunner && Runners.Count == 0;

    /// <summary>Resolves the build so the panel can say what installing would cost.</summary>
    public async Task LoadAsync()
    {
        IsResolving = true;
        Error = null;
        ActiveTab = DetailTab.Info;
        Description = null;
        IsDescriptionExpanded = false;
        Genres.Clear();
        Developer = null;
        Publisher = null;
        ReleaseDate = null;
        Features = null;
        TimePlayed = null;
        Requirements.Clear();
        HasRequirements = false;
        Screenshots.Clear();
        HasScreenshots = false;
        SelectedScreenshot = null;
        _hasCatalogHero = false;
        IsFavorite = _gameState.IsFavorite(Tile.Id);
        LastPlayed = _gameState.LastPlayed(Tile.Id) is { } lastPlayed ? RelativeTime.Format(lastPlayed) : null;
        HasLog = File.Exists(LogPath);
        Hero = null;
        ActivityGroups.Clear();
        HasActivity = false;
        AllAchievements.Clear();
        _allAchievementsRaw = [];
        AchievementsUnlocked = 0;
        AchievementsTotal = 0;
        Extras.Clear();
        OwnedDlcs.Clear();
        HasExtras = false;
        HasOwnedDlcs = false;
        ForumLink = null;

        // Independent of the build resolve below, and of each other — a slow/failing details fetch
        // must never prevent the activity feed from loading, or vice versa.
        TargetOs = ChooseOs(Tile.PlatformFlags);
        OnPropertyChanged(nameof(PlatformName));

        _ = LoadDetailsAsync();
        _ = LoadActivityAsync();
        _ = LoadCatalogAsync();

        try
        {
            LoadRunners();
            _build = await _manifests.ResolveAsync(
                Tile.Id,
                new ResolveOptions { Os = TargetOs, OwnedProductIds = _ownedProductIds });

            var installPath = new GameLibrary(_installRoot).InstallPathFor(Tile.Id, _build.InstallDirectory);

            InstallPath = installPath;
            // GOG's marker file can arrive early in a download, so a running install is not one yet.
            IsInstalled = _job is null && GameLibrary.Contains(installPath, Tile.Id) &&
                          !_unfinished.Contains(Tile.Id, installPath);
            if (_job is null && _unfinished.Contains(Tile.Id, installPath))
            {
                ProgressText = "The last install did not finish. Install picks up where it stopped.";
            }
            WasInstalledBefore = IsInstalled;

            await RefreshLaunchTargetAsync();
            _ = LoadSaveFoldersAsync(_build, installPath);
            _ = CheckForUpdateAsync(installPath);

            BuildId = _build.BuildId;
            VersionName = _build.VersionName;
            DownloadSize = Bytes(_build.TotalDownloadSize);
            FileCount = $"{_build.Files.Count:N0}";
            OnPropertyChanged(nameof(SizeText));

            OnPropertyChanged(nameof(InstallPath));
            OnPropertyChanged(nameof(WasInstalledBefore));
            OnPropertyChanged(nameof(CanSyncSaves));
            SyncSavesCommand.NotifyCanExecuteChanged();
            InstallCommand.NotifyCanExecuteChanged();
        }
        // LoadAsync runs fire-and-forget, so anything not caught here is lost silently. A rejected
        // session lands here too: it shows as an error while AuthService.SignInRequired takes the
        // shell back to sign-in.
        catch (Exception exception) when (exception is GogApiException or GogAuthException
                                              or HttpRequestException or NotSupportedException
                                              or InvalidDataException)
        {
            Error = exception.Message;
        }
        finally
        {
            IsResolving = false;
        }
    }

    private bool CanInstall => _build is not null && !IsDownloading;

    private UpdateStatus? _update;

    /// <summary>The version an update would bring, or null when there is none.</summary>
    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(HasUpdate))]
    [NotifyCanExecuteChangedFor(nameof(UpdateCommand))]
    public partial string? UpdateVersion { get; set; }

    public bool HasUpdate => UpdateVersion is not null;

    /// <summary>Compares the installed build (from GOG's own marker file) with the newest on its branch.</summary>
    private async Task CheckForUpdateAsync(string installPath)
    {
        _update = null;
        UpdateVersion = null;
        if (!IsInstalled || await GameLauncher.ReadInfoAsync(installPath, Tile.Id) is not { BuildId: { } installedBuildId })
        {
            return;
        }

        try
        {
            var status = await _manifests.CheckForUpdateAsync(Tile.Id, TargetOs, installedBuildId);
            if (status.IsUpdateAvailable && status.Latest is { } latest)
            {
                _update = status;
                UpdateVersion = latest.VersionName ?? latest.BuildId;
            }
        }
        catch (Exception exception) when (exception is GogApiException or GogAuthException or HttpRequestException)
        {
            // An update check that fails says nothing; the game still plays.
        }
    }

    private bool CanUpdate => HasUpdate && !IsDownloading;

    /// <summary>
    /// Downloads the new build over the installed one — the engine keeps every chunk that has not
    /// changed — and then deletes the files the new build dropped.
    /// </summary>
    [RelayCommand(CanExecute = nameof(CanUpdate))]
    private async Task UpdateAsync()
    {
        if (_update is not { Latest.BuildId: { } latestBuildId } update || InstallPath is not { } installPath)
        {
            return;
        }

        Error = null;
        IsResolving = true;
        try
        {
            var options = new ResolveOptions { Os = TargetOs, OwnedProductIds = _ownedProductIds };
            var next = latestBuildId == _build?.BuildId
                ? _build
                : await _manifests.ResolveAsync(Tile.Id, options with { BuildId = latestBuildId });

            // Updating in place only makes sense where the new build expects to be.
            if (new GameLibrary(_installRoot).InstallPathFor(Tile.Id, next.InstallDirectory) != installPath)
            {
                Error = $"This update installs to '{next.InstallDirectory}' rather than where the game is now. " +
                        "Uninstall and install it again instead.";
                return;
            }

            // What to delete comes from comparing with the installed build. One GOG no longer lists
            // still updates; the files only it had are left behind.
            IReadOnlyList<string> removed = [];
            try
            {
                var current = await _manifests.ResolveAsync(Tile.Id, options with { BuildId = update.InstalledBuildId });
                removed = BuildDiff.Compare(current, next).Removed;
            }
            catch (GogApiException)
            {
            }

            _update = null;
            UpdateVersion = null;

            // Mid-update the files are a mix of two builds: not something to start.
            IsInstalled = false;
            Attach(_installs.Start(Tile.Id, Title, TargetOs, next, installPath, removed));
        }
        catch (Exception exception) when (exception is GogApiException or GogAuthException or HttpRequestException
                                              or NotSupportedException or InvalidDataException)
        {
            Error = $"Could not prepare the update: {exception.Message}";
        }
        finally
        {
            IsResolving = false;
        }
    }

    [RelayCommand(CanExecute = nameof(CanInstall))]
    private void Install()
    {
        if (_build is null || InstallPath is not { } installPath)
        {
            return;
        }

        Error = null;
        Attach(_installs.Start(Tile.Id, Title, TargetOs, _build, installPath));
    }

    private void Attach(InstallJob job)
    {
        Detach();
        _job = job;
        job.PropertyChanged += OnJobChanged;
        IsDownloading = job.IsRunning;
        IsPaused = job.IsPaused;
        Progress = job.Progress;
        ProgressText = job.ProgressText;
        SpeedText = job.SpeedText;
    }

    /// <summary>The download is in the queue but paused; Resume continues it.</summary>
    [ObservableProperty]
    public partial bool IsPaused { get; set; }

    /// <summary>Speed and time left while downloading.</summary>
    [ObservableProperty]
    public partial string? SpeedText { get; set; }

    [RelayCommand]
    private void Pause()
    {
        if (_job is { } job)
        {
            _installs.Pause(job);
        }
    }

    [RelayCommand]
    private void Resume()
    {
        if (_job is { } job)
        {
            _installs.Resume(job);
        }
    }

    /// <summary>
    /// Lets go of the running install, which carries on without this page. Called when the page is
    /// closed, so a long download does not keep a discarded page alive.
    /// </summary>
    public void Detach()
    {
        _job?.PropertyChanged -= OnJobChanged;
        _job = null;
    }

    private void OnJobChanged(object? sender, System.ComponentModel.PropertyChangedEventArgs e)
    {
        if (sender is not InstallJob job)
        {
            return;
        }

        switch (e.PropertyName)
        {
            case nameof(InstallJob.Progress):
                Progress = job.Progress;
                break;
            case nameof(InstallJob.ProgressText):
                ProgressText = job.ProgressText;
                break;
            case nameof(InstallJob.SpeedText):
                SpeedText = job.SpeedText;
                break;
            case nameof(InstallJob.IsPaused):
                IsPaused = job.IsPaused;
                break;
            case nameof(InstallJob.IsRunning) when !job.IsRunning:
                Detach();
                Error = job.Error;
                IsDownloading = false;
                IsPaused = false;
                SpeedText = null;
                if (job.Succeeded)
                {
                    IsInstalled = true;
                    _ = RefreshLaunchTargetAsync();
                }
                break;
        }
    }

    [RelayCommand]
    private void Cancel()
    {
        if (_job is { } job)
        {
            _installs.Cancel(job);
        }
    }

    [RelayCommand(CanExecute = nameof(CanSyncSaves))]
    private Task SyncSavesAsync() => SaveRequest() is { } request ? _cloudSaves.SyncAsync(Tile.Id, request) : Task.CompletedTask;

    [RelayCommand]
    private Task KeepLocalSavesAsync() => SettleConflictAsync(SaveConflictChoice.KeepLocal);

    /// <summary>Local files that would be replaced are copied aside first; the status says where.</summary>
    [RelayCommand]
    private Task KeepCloudSavesAsync() => SettleConflictAsync(SaveConflictChoice.KeepCloud);

    private Task SettleConflictAsync(SaveConflictChoice choice) =>
        SaveRequest(choice) is { } request ? _cloudSaves.SyncAsync(Tile.Id, request) : Task.CompletedTask;

    private SaveSyncRequest? SaveRequest(SaveConflictChoice? conflicts = null)
    {
        if (_build is not { ClientId: { } clientId, ClientSecret: { } clientSecret } || InstallPath is not { } installPath ||
            SaveLocationResolver.ForBuild(TargetOs, installPath, NeedsRunner ? SelectedRunner : null) is not { } locations)
        {
            return null;
        }

        return new SaveSyncRequest
        {
            ClientId = clientId,
            ClientSecret = clientSecret,
            Os = TargetOs,
            Locations = locations,
            Conflicts = conflicts,
        };
    }

    [RelayCommand]
    private Task PlayAsync() => LaunchAsync(withLog: false);

    /// <summary>Starts the game with everything it and its runner print written to <see cref="LogPath"/>.</summary>
    [RelayCommand]
    private Task PlayWithLogsAsync() => LaunchAsync(withLog: true);

    private async Task LaunchAsync(bool withLog)
    {
        if (_launchTarget is null)
        {
            return;
        }

        Error = null;

        try
        {
            // Off the UI thread: starting a process can block briefly, and the window should not.
            var target = _launchTarget;
            var runner = NeedsRunner ? SelectedRunner : null;
            var logPath = withLog ? LogPath : null;

            // Bring the cloud's saves down first. A conflict stops here: the game would overwrite one
            // side or the other, so the user chooses before it runs. A sync that fails (offline, say)
            // does not stop the game — Galaxy lets it run too.
            await SetUpAsync(runner);

            var saves = SaveRequest();
            if (saves is not null && !await _cloudSaves.SyncAsync(Tile.Id, saves) && Saves.HasConflict)
            {
                return;
            }

            // Before the game starts, since its Galaxy SDK connects early and gives up after a few
            // retries. If Galaxy or Comet already holds the port, the game talks to that instead.
            await _galaxy.EnsureStartedAsync();
            var process = await Task.Run(() => new GameLauncher().Launch(target, runner, logPath));

            // Playtime and the after-game save sync both wait for the game to exit.
            if (process is not null)
            {
                _sessions.Watch(Tile.Id, process, saves);
            }

            _gameState.RecordPlayed(Tile.Id);
            LastPlayed = RelativeTime.Format(DateTimeOffset.UtcNow);
            Played?.Invoke(this, EventArgs.Empty);

            if (withLog)
            {
                HasLog = true;
                ProgressText = $"Logging to {LogPath}";
            }
        }
        catch (Exception exception) when (exception is FileNotFoundException or InvalidOperationException
                                              or System.ComponentModel.Win32Exception)
        {
            Error = $"Could not start the game: {exception.Message}";
            _problems.Report(
                $"{Title} would not start",
                exception.Message,
                exception.ToString(),
                withLog && File.Exists(LogPath) ? LogPath : null);
        }
    }

    /// <summary>
    /// Applies a Windows build's install script in the environment it is about to run in, the first
    /// time and after an update or a change of bottle. Problems are shown but do not stop the game:
    /// most scripts only tidy up, and the log says which step failed.
    /// </summary>
    private async Task SetUpAsync(WindowsRunner? runner)
    {
        if (InstallPath is not { } installPath || GameSetup.EnvironmentFor(TargetOs, runner) is not { } environment)
        {
            return;
        }

        // Synchronized because helper programs' output arrives on other threads; the text is read
        // back from the StringWriter itself, since the wrapper's ToString is only its type name.
        var buffer = new StringWriter();
        var log = TextWriter.Synchronized(buffer);
        try
        {
            var report = await Task.Run(() => _setup.InstallAsync(Tile.Id, installPath, Language, environment, log));
            if (!report.Ran)
            {
                return;
            }

            await File.WriteAllTextAsync(SetupLogPath, buffer.ToString());
            ProgressText = report.Problems.Count == 0
                ? $"Set up in {runner?.DisplayName ?? "Windows"}"
                : $"Set up, but {report.Problems.Count} step(s) did not work. See {SetupLogPath}";
        }
        catch (Exception exception) when (exception is InvalidDataException or IOException or UnauthorizedAccessException)
        {
            Error = $"Could not set up the game: {exception.Message}";
            _problems.Report($"{Title} could not be set up", exception.Message, exception.ToString(),
                File.Exists(SetupLogPath) ? SetupLogPath : null);
        }
    }

    /// <summary>
    /// Finds the installed runners and preselects this game's remembered one — or the last one
    /// picked anywhere, so a library of Windows games does not ask the same question every time.
    /// </summary>
    private void LoadRunners()
    {
        _isLoadingRunners = true;
        try
        {
            Runners.Clear();

            if (NeedsRunner)
            {
                foreach (var runner in WindowsRunnerDiscovery.Find())
                {
                    Runners.Add(runner);
                }
            }

            SelectedRunner = NeedsRunner ? _runnerPreferences.Choose(Tile.Id, Runners) : null;
        }
        finally
        {
            _isLoadingRunners = false;
        }

        OnPropertyChanged(nameof(NeedsRunner));
        OnPropertyChanged(nameof(HasNoRunner));
        UpdateCanPlay();
    }

    partial void OnSelectedRunnerChanged(WindowsRunner? value)
    {
        if (value is not null && !_isLoadingRunners)
        {
            _runnerPreferences.Remember(Tile.Id, value);
        }

        UpdateCanPlay();
        UpdateRosettaWarning();

        // A Windows build's saves live in the runner's prefix, so another bottle means other saves.
        OnPropertyChanged(nameof(CanSyncSaves));
        SyncSavesCommand.NotifyCanExecuteChanged();
        if (!_isLoadingRunners && _build is not null && InstallPath is { } installPath)
        {
            _ = LoadSaveFoldersAsync(_build, installPath);
        }

        OnPropertyChanged(nameof(RunnerKind));
        OnPropertyChanged(nameof(RunnerBottleLabel));
        OnPropertyChanged(nameof(RunnerBottle));
    }

    /// <summary>Play needs a resolved play task, and for a Windows build, something to run it with.</summary>
    private void UpdateCanPlay() =>
        CanPlay = _launchTarget is not null && (!NeedsRunner || SelectedRunner is not null);

    [RelayCommand]
    private void ConfirmUninstall() => IsConfirmingUninstall = true;

    [RelayCommand]
    private void CancelUninstall() => IsConfirmingUninstall = false;

    /// <summary>
    /// Deletes the install. Guarded in <see cref="GameUninstaller"/> rather than here, so the CLI
    /// gets the same protection.
    /// </summary>
    [RelayCommand]
    private async Task UninstallAsync()
    {
        IsConfirmingUninstall = false;

        if (InstallPath is null)
        {
            return;
        }

        try
        {
            // The script's uninstall steps read the install, so they go first. They never hold the
            // uninstall back: a bottle that has gone, say, only leaves its registry keys behind.
            var installPath = InstallPath;
            var environment = GameSetup.EnvironmentFor(TargetOs, NeedsRunner ? SelectedRunner : null);
            try
            {
                await Task.Run(() => _setup.UninstallAsync(Tile.Id, installPath, Language, environment));
            }
            catch (Exception exception) when (exception is InvalidDataException or IOException or UnauthorizedAccessException)
            {
            }

            var result = await Task.Run(
                () => new GameUninstaller().Uninstall(_installRoot, InstallPath, Tile.Id));
            _unfinished.Clear(Tile.Id);

            IsInstalled = false;
            WasInstalledBefore = false;
            CanPlay = false;
            PlayLabel = null;
            _launchTarget = null;
            Progress = 0;
            InstalledSize = null;
            ProgressText = result.Removed ? $"Uninstalled — freed {Bytes(result.BytesFreed)}" : "Nothing to remove";

            OnPropertyChanged(nameof(WasInstalledBefore));
            InstallStateChanged?.Invoke(this, EventArgs.Empty);
        }
        catch (Exception exception) when (exception is InvalidOperationException or IOException
                                              or UnauthorizedAccessException)
        {
            Error = $"Could not uninstall: {exception.Message}";
        }
    }

    /// <summary>
    /// Reads the play tasks GOG ships inside the install. Absent or unreadable ones only cost the
    /// Play button, so they are not surfaced as errors.
    /// </summary>
    private async Task RefreshLaunchTargetAsync()
    {
        _launchTarget = null;
        CanPlay = false;
        PlayLabel = null;

        if (!IsInstalled || InstallPath is not { } installPath)
        {
            InstalledSize = null;
            return;
        }

        try
        {
            _launchTarget = await GameLauncher.ResolveTargetAsync(installPath, Tile.Id);
            UpdateCanPlay();
            UpdateRosettaWarning();
            PlayLabel = _launchTarget?.Name;
            InstalledSize = Bytes(await Task.Run(() => GameUninstaller.Measure(installPath)));
        }
        catch (Exception exception) when (exception is InvalidDataException or IOException)
        {
            CanPlay = false;
        }
    }

    /// <summary>
    /// Fetches gameDetails once and fills everything that comes from it: the hero image, the
    /// goodies, owned DLC and the forum link. Independent of <see cref="LoadActivityAsync"/> and the
    /// install/build resolve in <see cref="LoadAsync"/> — never surfaces its own errors, since none
    /// of this is a reason to block the rest of the page. The catch-all is deliberate: this runs
    /// unawaited (see <see cref="LoadAsync"/>), so any exception that escaped here would simply
    /// vanish as an unobserved task exception, leaving the page in its correct empty state.
    /// </summary>
    private async Task LoadDetailsAsync()
    {
        IsLoadingDetails = true;
        try
        {
            var details = await _embed.GetGameDetailsAsync(Tile.Id);
            if (details is null)
            {
                return;
            }

            ForumLink = GogLink(details.ForumLink);

            foreach (var extra in details.Extras)
            {
                AddExtra(extra, from: null);
            }

            foreach (var dlc in details.Dlcs)
            {
                if (dlc.Title is { Length: > 0 } dlcTitle)
                {
                    OwnedDlcs.Add(dlcTitle);
                }

                foreach (var extra in dlc.Extras)
                {
                    AddExtra(extra, from: dlc.Title);
                }
            }

            HasExtras = Extras.Count > 0;
            HasOwnedDlcs = OwnedDlcs.Count > 0;

            if (details.BackgroundImage is { Length: > 0 } backgroundImage &&
                Uri.TryCreate(NormalizeImageUrl(backgroundImage) + ".jpg", UriKind.Absolute, out var heroUri))
            {
                var hero = await _covers.LoadRawAsync(heroUri);

                // The catalogue's sharper copy may have arrived first.
                if (!_hasCatalogHero)
                {
                    Hero = hero;
                }
            }
        }
        catch (Exception exception)
        {
            // Logged rather than fully silent, since this runs unawaited and would otherwise
            // vanish untraceably.
            Console.Error.WriteLine($"[GameDetailViewModel] game details failed for {Tile.Id}: {exception}");
        }
        finally
        {
            IsLoadingDetails = false;
        }
    }

    private void AddExtra(GameExtra extra, string? from)
    {
        if (extra.ManualUrl is { Length: > 0 })
        {
            Extras.Add(new GameExtraItem(_embed, extra, from, ExtrasDirectory));
        }
    }

    /// <summary>A link from GOG's JSON, accepted only if it is https and stays on gog.com — it is
    /// handed to the system to open.</summary>
    private static Uri? GogLink(string? link) =>
        Uri.TryCreate(link, UriKind.Absolute, out var uri) && uri.Scheme == Uri.UriSchemeHttps &&
        (uri.Host == "gog.com" || uri.Host.EndsWith(".gog.com", StringComparison.OrdinalIgnoreCase))
            ? uri
            : null;

    /// <summary>
    /// Makes GOG's protocol-relative image URLs usable — the same fix
    /// <c>LibrarySyncService.NormaliseImageUrl</c> applies to tile art, needed again here since
    /// <c>GameDetails.BackgroundImage</c> comes from the same embed.gog.com dialect but isn't routed
    /// through that mapper. Confirmed live: without this, <see cref="Uri.TryCreate"/> silently
    /// resolves a leading "//" to the "file" scheme instead of failing cleanly, and the fetch dies
    /// with "The 'file' scheme is not supported." <see cref="LoadDetailsAsync"/> also appends ".jpg" to
    /// the result — despite looking like a complete URL, BackgroundImage is just as extension-less
    /// as tile art, and GOG's image CDN 404s a bare hash with no suffix at all (confirmed live); an
    /// unqualified ".jpg" with no size token serves the image at its full native resolution.
    /// </summary>
    private static string NormalizeImageUrl(string image) =>
        image.StartsWith("//", StringComparison.Ordinal) ? $"https:{image}" : image;

    /// <summary>Re-reads achievements and play time, after the game has been played and the cache
    /// invalidated.</summary>
    public void RefreshActivity() => _ = LoadActivityAsync();

    /// <summary>
    /// Fetches the achievement-unlock activity feed. Independent of <see cref="LoadDetailsAsync"/> —
    /// see its remarks for why the catch-all here is deliberate too.
    /// </summary>
    private async Task LoadActivityAsync()
    {
        IsLoadingActivity = true;
        try
        {
            var tokens = await _tokens.LoadAsync();
            if (tokens?.UserId is not { } userId || !long.TryParse(userId, out var parsedUserId))
            {
                return;
            }

            var stats = await _stats.GetStatsAsync(Tile.Id, parsedUserId);
            TimePlayed = stats.HasPlaytime ? FormatPlaytime(stats.PlaytimeMinutes) : null;

            // Empty on first load; on a refresh, cleared only now so the page is never blank while it waits.
            ActivityGroups.Clear();
            AllAchievements.Clear();
            await BuildActivityGroupsAsync(stats.UnlockedAchievements);
            HasActivity = ActivityGroups.Count > 0;

            _allAchievementsRaw = stats.AllAchievements;
            AchievementsUnlocked = stats.AchievementsUnlocked;
            AchievementsTotal = stats.AchievementsTotal;

            // The user may already be sitting on the Progress tab (e.g. switched there while this
            // was still loading) — OnActiveTabChanged only fires on a *change*, so build it here too.
            if (ActiveTab == DetailTab.Achievements && AllAchievements.Count == 0)
            {
                await BuildProgressListAsync();
            }
        }
        catch (Exception exception)
        {
            // No activity feed this session; the page still works without one. Logged rather than
            // fully silent, since this runs unawaited and would otherwise vanish untraceably.
            Console.Error.WriteLine($"[GameDetailViewModel] activity feed failed for {Tile.Id}: {exception}");
        }
        finally
        {
            IsLoadingActivity = false;
        }
    }

    private async Task BuildActivityGroupsAsync(IReadOnlyList<Achievement> unlocked)
    {
        var groups = unlocked
            .Where(a => a.UnlockedAt is not null)
            .GroupBy(a => RelativeTime.DateKey(a.UnlockedAt!.Value))
            .OrderByDescending(group => group.Key);

        foreach (var group in groups)
        {
            var items = await Task.WhenAll(group.Select(async achievement =>
            {
                Bitmap? icon = null;
                if (achievement.ImageUrlUnlocked is { Length: > 0 } iconUrl &&
                    Uri.TryCreate(iconUrl, UriKind.Absolute, out var iconUri))
                {
                    icon = await _covers.LoadRawAsync(iconUri);
                }

                return new AchievementActivityItem(achievement.Name ?? achievement.Key, icon);
            }));

            var count = items.Length;
            var summary = $"Earned {count} achievement{(count == 1 ? "" : "s")}";
            var relative = RelativeTime.Format(group.First().UnlockedAt!.Value);

            ActivityGroups.Add(new AchievementActivityGroup(summary, relative, items));
        }
    }

    /// <summary>
    /// Builds the Achievements tab's full achievement list, fetching an icon for every entry —
    /// not just unlocked ones, unlike <see cref="BuildActivityGroupsAsync"/>. Never surfaces its
    /// own errors, for the same reason <see cref="LoadDetailsAsync"/>/<see cref="LoadActivityAsync"/>
    /// don't: it runs unawaited from <see cref="OnActiveTabChanged"/>.
    /// </summary>
    private async Task BuildProgressListAsync()
    {
        IsLoadingProgress = true;
        try
        {
            var items = await Task.WhenAll(_allAchievementsRaw.Select(async achievement =>
            {
                var unlocked = achievement.UnlockedAt is not null;
                var secret = !unlocked && !achievement.Visible;

                if (secret)
                {
                    return new AchievementProgressItem(
                        Name: "Hidden achievement",
                        Description: null,
                        Icon: null,
                        IsUnlocked: false,
                        IsSecret: true,
                        RelativeUnlockedAt: null,
                        RarityText: RarityText(achievement));
                }

                var iconUrl = unlocked ? achievement.ImageUrlUnlocked : achievement.ImageUrlLocked;
                Bitmap? icon = null;
                if (iconUrl is { Length: > 0 } && Uri.TryCreate(iconUrl, UriKind.Absolute, out var iconUri))
                {
                    icon = await _covers.LoadRawAsync(iconUri);
                }

                return new AchievementProgressItem(
                    Name: achievement.Name ?? achievement.Key,
                    Description: achievement.Description,
                    Icon: icon,
                    IsUnlocked: unlocked,
                    IsSecret: false,
                    RelativeUnlockedAt: unlocked ? RelativeTime.Format(achievement.UnlockedAt!.Value) : null,
                    RarityText: RarityText(achievement));
            }));

            foreach (var item in items)
            {
                AllAchievements.Add(item);
            }
        }
        catch (Exception exception)
        {
            Console.Error.WriteLine($"[GameDetailViewModel] progress list failed for {Tile.Id}: {exception}");
        }
        finally
        {
            IsLoadingProgress = false;
        }
    }

    /// <summary>
    /// Fetches the store's description, people, genres, screenshots and system requirements.
    /// Independent of everything else on the page, and silent on failure for the same reason as
    /// <see cref="LoadDetailsAsync"/>: the page works without any of it.
    /// </summary>
    private async Task LoadCatalogAsync()
    {
        IsLoadingCatalog = true;
        try
        {
            if (await _catalog.GetProductAsync(Tile.Id) is not { } product)
            {
                return;
            }

            Description = product.Description;

            // Galaxy's own background is the same art as gameDetails' but far less compressed; it
            // replaces the one LoadDetailsAsync may already have shown.
            if (product.BackgroundImage is { } background && await _covers.LoadRawAsync(background) is { } sharper)
            {
                _hasCatalogHero = true;
                Hero = sharper;
            }

            Developer = product.Developers.Count > 0 ? string.Join(", ", product.Developers) : null;
            Publisher = product.Publisher;
            Features = product.Features.Count > 0 ? string.Join(", ", product.Features) : null;

            // The original release in the publisher's zone; its calendar day is what the store
            // shows, so it is not converted to local time.
            ReleaseDate = product.ReleasedAt?.DateTime.ToString("MMMM d, yyyy", CultureInfo.CurrentCulture);

            foreach (var genre in product.Genres)
            {
                Genres.Add(genre);
            }

            if (product.RequirementsFor(TargetOs) is { } requirements)
            {
                foreach (var set in requirements.Sets)
                {
                    var title = set.Type switch
                    {
                        "minimum" => "Minimum",
                        "recommended" => "Recommended",
                        var other => CultureInfo.CurrentCulture.TextInfo.ToTitleCase(other),
                    };
                    Requirements.Add(new RequirementGroup(title, set.Items));
                }
            }

            HasRequirements = Requirements.Count > 0;

            foreach (var screenshot in product.Screenshots)
            {
                Screenshots.Add(new ScreenshotItem(screenshot));
            }

            HasScreenshots = Screenshots.Count > 0;
            if (HasScreenshots)
            {
                SelectedScreenshot = Screenshots[0];
            }

            // Thumbnails load together, throttled by the image cache; each appears as it lands.
            await Task.WhenAll(Screenshots.Select(async item =>
            {
                item.Thumbnail = await _covers.LoadRawAsync(
                    item.Screenshot.At(Screenshot.Card),
                    decodeWidth: ThumbnailDecodeWidth);

                if (ReferenceEquals(item, SelectedScreenshot) && LargeScreenshot is null)
                {
                    LargeScreenshot = item.Thumbnail;
                }
            }));
        }
        catch (Exception exception)
        {
            Console.Error.WriteLine($"[GameDetailViewModel] catalogue failed for {Tile.Id}: {exception}");
        }
        finally
        {
            IsLoadingCatalog = false;
        }
    }

    /// <summary>"Uncommon · 18.9%", from GOG's own banding of how many players have it.</summary>
    private static string? RarityText(Achievement achievement) => (achievement.RarityLevel, achievement.Rarity) switch
    {
        ({ Length: > 0 } level, { } percent) => $"{level} · {percent.ToString("0.#", CultureInfo.CurrentCulture)}%",
        ({ Length: > 0 } level, null) => level,
        (_, { } percent) => $"{percent.ToString("0.#", CultureInfo.CurrentCulture)}%",
        _ => null,
    };

    private static string FormatPlaytime(int minutes) => minutes switch
    {
        < 1 => "Less than a minute",
        1 => "1 minute",
        < 60 => $"{minutes} minutes",
        _ => $"{(minutes / 60.0).ToString("0.#", CultureInfo.CurrentCulture)} hours",
    };

    internal static string ChooseOs(GamePlatforms platforms)
    {
        if (OperatingSystem.IsMacOS() && platforms.HasFlag(GamePlatforms.Mac))
        {
            return "osx";
        }

        if (OperatingSystem.IsLinux() && platforms.HasFlag(GamePlatforms.Linux))
        {
            return "linux";
        }

        return platforms.HasFlag(GamePlatforms.Windows) ? "windows"
            : platforms.HasFlag(GamePlatforms.Mac) ? "osx"
            : "linux";
    }

    internal static string Bytes(long value) => ByteSize.Format(value);

    partial void OnIsDownloadingChanged(bool value)
    {
        InstallCommand.NotifyCanExecuteChanged();
        UpdateCommand.NotifyCanExecuteChanged();
    }

}
