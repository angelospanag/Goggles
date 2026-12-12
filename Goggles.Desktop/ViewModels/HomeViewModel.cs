using System.Collections.Specialized;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Goggles.Core;
using Goggles.Core.Galaxy;
using Goggles.Core.Installs;
using Goggles.Core.Launching;
using Goggles.Core.Manifests;
using Goggles.Core.Settings;
using Goggles.Desktop.Services;

namespace Goggles.Desktop.ViewModels;

/// <summary>The three places the top bar switches between.</summary>
public enum HomeSection
{
    Library,
    Downloads,
    Settings,
}

/// <summary>
/// Everything after sign-in: the top bar, and the library, downloads and settings beneath it. Owns
/// what must outlive any one screen — the download queue, cloud-save syncs, play sessions — for as
/// long as the account is signed in.
/// </summary>
public partial class HomeViewModel : ViewModelBase
{
    private readonly InstallJobs _installs;

    [ObservableProperty]
    public partial HomeSection Section { get; set; } = HomeSection.Library;

    [ObservableProperty]
    public partial bool IsConfirmingSignOut { get; set; }

    public HomeViewModel(
        GogSession session,
        CoverImageCache covers,
        GalaxyServiceHost galaxy,
        AppSettingsStore settings,
        Problems problems)
    {
        var runnerPreferences = new RunnerPreferences();
        var cloudSaves = new CloudSaves(session.SaveSync, settings);
        var sessions = new PlaySessions(session.Playtime, cloudSaves);

        // A download restored after a restart knows its exact build and resolves it again; the owned
        // set filters out bundled DLC the account does not have, as it does for the game page.
        _installs = new InstallJobs(
            session.Downloads,
            session.UnfinishedInstalls,
            session.Setup,
            new DownloadQueueFile(),
            async (queued, token) =>
            {
                var owned = Library!.OwnedProductIds();
                return await session.Manifests.ResolveAsync(
                    queued.ProductId,
                    new ResolveOptions { Os = queued.Os, BuildId = queued.BuildId, OwnedProductIds = owned },
                    token);
            },
            problems);

        Library = new LibraryViewModel(
            session.Library,
            session.LibraryCache,
            session.Embed,
            covers,
            session.Stats,
            session.Tokens,
            session.Manifests,
            _installs,
            cloudSaves,
            sessions,
            session.Playtime,
            session.UnfinishedInstalls,
            session.Setup,
            session.Catalog,
            session.GameState,
            session.BoxArt,
            galaxy,
            runnerPreferences,
            problems,
            settings.Load().EffectiveLibraryRoot);
        Downloads = new DownloadsViewModel(_installs, this);
        Settings = new SettingsViewModel(settings, runnerPreferences, Library);

        _installs.Queue.CollectionChanged += OnQueueChanged;
        Library.PropertyChanged += (_, e) =>
        {
            if (e.PropertyName == nameof(LibraryViewModel.AccountName))
            {
                OnPropertyChanged(nameof(AccountInitial));
            }
        };
        _installs.Restore();
    }

    /// <summary>Raised when the user confirms signing out; the shell owns what happens next.</summary>
    public event EventHandler? SignOutRequested;

    public LibraryViewModel Library { get; }

    public DownloadsViewModel Downloads { get; }

    public SettingsViewModel Settings { get; }

    /// <summary>The account name's first letter, for the round badge in the top bar.</summary>
    public string AccountInitial =>
        Library.AccountName is { Length: > 0 } name ? char.ToUpperInvariant(name[0]).ToString() : "?";

    public bool IsLibrary => Section == HomeSection.Library;

    public bool IsDownloads => Section == HomeSection.Downloads;

    public bool IsSettings => Section == HomeSection.Settings;

    /// <summary>The number on the Downloads tab: what is waiting, downloading or paused.</summary>
    public int QueueCount => _installs.Queue.Count;

    public bool HasQueue => QueueCount > 0;

    partial void OnSectionChanged(HomeSection value)
    {
        OnPropertyChanged(nameof(IsLibrary));
        OnPropertyChanged(nameof(IsDownloads));
        OnPropertyChanged(nameof(IsSettings));
    }

    private void OnQueueChanged(object? sender, NotifyCollectionChangedEventArgs e)
    {
        OnPropertyChanged(nameof(QueueCount));
        OnPropertyChanged(nameof(HasQueue));
    }

    [RelayCommand]
    private void ShowLibrary()
    {
        // Pressing Library while a game's page is open goes back to the grid, as the tab promises.
        if (Section == HomeSection.Library)
        {
            Library.CloseDetail();
        }

        Section = HomeSection.Library;
    }

    [RelayCommand]
    private void ShowDownloads() => Section = HomeSection.Downloads;

    [RelayCommand]
    private void ShowSettings() => Section = HomeSection.Settings;

    /// <summary>Opens a game's page from elsewhere — a row in Downloads.</summary>
    public void OpenGame(long productId)
    {
        Section = HomeSection.Library;
        Library.OpenGame(productId);
    }

    [RelayCommand]
    private void ConfirmSignOut() => IsConfirmingSignOut = true;

    [RelayCommand]
    private void CancelSignOut() => IsConfirmingSignOut = false;

    /// <summary>Signing out only forgets the stored credentials — installed games stay where they are.</summary>
    [RelayCommand]
    private void SignOut()
    {
        IsConfirmingSignOut = false;
        SignOutRequested?.Invoke(this, EventArgs.Empty);
    }

    /// <summary>
    /// Stops background work and every download before the session goes away. An interrupted install
    /// stays recorded as unfinished, so its page offers to pick it up again.
    /// </summary>
    public void StopBackgroundWork()
    {
        Library.StopBackgroundWork();
        _installs.CancelAll();
    }
}
