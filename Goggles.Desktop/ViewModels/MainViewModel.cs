using Avalonia.Threading;
using CommunityToolkit.Mvvm.ComponentModel;
using Goggles.Core;
using Goggles.Core.Galaxy;
using Goggles.Core.Settings;
using Goggles.Desktop.Services;

namespace Goggles.Desktop.ViewModels;

/// <summary>
/// The shell: shows sign-in until there are credentials, then the home screen; and the error screen
/// over either when something goes wrong.
/// </summary>
public partial class MainViewModel : ViewModelBase
{
    private const string SessionExpiredMessage = "Your GOG session has expired. Sign in again to continue.";

    private readonly GogSession _session;
    private readonly CoverImageCache _covers;
    private readonly GalaxyServiceHost _galaxy;
    private readonly AppSettingsStore _settings;

    /// <summary>
    /// Set while a sign-out is in progress, so the burst of <see cref="Core.Api.Auth.AuthService.SignInRequired"/>
    /// events that in-flight requests raise as the session goes away cannot start a second one.
    /// </summary>
    private bool _isSigningOut;

    [ObservableProperty]
    public partial ViewModelBase? CurrentPage { get; set; }

    /// <summary>The error screen's state, shown over whichever page is current.</summary>
    public Problems Problems { get; }

    public MainViewModel(
        GogSession session,
        CoverImageCache covers,
        GalaxyServiceHost galaxy,
        AppSettingsStore settings,
        Problems problems)
    {
        _session = session;
        _covers = covers;
        _galaxy = galaxy;
        _settings = settings;
        Problems = problems;

        // One subscription for the whole app, rather than every screen catching its own auth
        // failures: whichever request first finds the session rejected, the answer is the same.
        _session.Auth.SignInRequired += OnSignInRequired;
    }

    /// <summary>
    /// Decides the opening screen. Stored credentials are trusted enough to show the library — an
    /// expired token refreshes itself, and one GOG rejects sends the user back here to sign in.
    /// </summary>
    public async Task StartAsync()
    {
        if (await _session.Tokens.LoadAsync() is not null)
        {
            await ShowLibraryAsync();
            return;
        }

        ShowLogin();
    }

    private void ShowLogin(string? message = null)
    {
        var login = new LoginViewModel(_session.Auth) { Error = message };
        login.SignedIn += async (_, _) => await ShowLibraryAsync();

        CurrentPage = login;
    }

    private async Task ShowLibraryAsync()
    {
        var home = new HomeViewModel(_session, _covers, _galaxy, _settings, Problems);
        home.SignOutRequested += async (_, _) => await SignOutAsync();
        CurrentPage = home;

        // Through the command rather than RefreshAsync directly, so the Refresh button stays
        // disabled until this first sync finishes instead of starting a second one alongside it.
        await home.Library.RefreshCommand.ExecuteAsync(null);
    }

    /// <summary>
    /// Raised from whichever thread noticed, possibly many times for one expiry, and possibly by a
    /// request still finishing after the user already signed out — so it is marshalled to the UI
    /// thread and ignored unless the library is actually showing.
    /// </summary>
    private void OnSignInRequired(object? sender, EventArgs e) =>
        Dispatcher.UIThread.Post(async () =>
        {
            if (_isSigningOut || CurrentPage is not HomeViewModel)
            {
                return;
            }

            await SignOutAsync(SessionExpiredMessage);
        });

    /// <summary>
    /// Forgets the stored credentials and returns to sign-in. Installed games are left alone —
    /// signing out of an account is not a reason to delete someone's downloads.
    /// </summary>
    private async Task SignOutAsync(string? message = null)
    {
        if (_isSigningOut)
        {
            return;
        }

        _isSigningOut = true;
        try
        {
            if (CurrentPage is HomeViewModel home)
            {
                home.StopBackgroundWork();
            }

            // The service answers games as the signed-in user; the next account must not inherit it.
            await _galaxy.StopAsync();
            await _session.Auth.SignOutAsync();

            // The cache lists what this account owns; like the tokens, it does not outlive sign-out.
            _session.LibraryCache.Clear();
            ShowLogin(message);
        }
        finally
        {
            _isSigningOut = false;
        }
    }
}
