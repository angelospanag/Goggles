using Avalonia;
using Avalonia.Controls.ApplicationLifetimes;
using Avalonia.Markup.Xaml;
using Avalonia.Threading;
using Goggles.Core;
using Goggles.Core.Galaxy;
using Goggles.Core.Settings;
using Goggles.Desktop.Platform;
using Goggles.Desktop.Services;
using Goggles.Desktop.ViewModels;
using Goggles.Desktop.Views;

namespace Goggles.Desktop;

public partial class App : Application
{
    private GogSession? _session;
    private CoverImageCache? _covers;
    private GalaxyServiceHost? _galaxy;

    public override void Initialize()
    {
        AvaloniaXamlLoader.Load(this);
    }

    public override void OnFrameworkInitializationCompleted()
    {
        if (ApplicationLifetime is IClassicDesktopStyleApplicationLifetime desktop)
        {
            _session = GogSession.Create();
            _covers = new CoverImageCache();
            _galaxy = new GalaxyServiceHost(
                _session.Auth, _session.Embed, _session.GalaxyGameplay, GalaxyServiceHost.DefaultLogPath());

            // Before the window opens, so it never flashes in the wrong theme or units.
            var settings = new AppSettingsStore();
            SettingsViewModel.Apply(settings.Load());

            // Anything nobody caught reaches the error screen rather than ending the app: the
            // download queue and the Galaxy service keep running, and the user gets the details.
            var problems = new Problems();
            Dispatcher.UIThread.UnhandledException += (_, e) =>
            {
                problems.ReportUnexpected(e.Exception);
                e.Handled = true;
            };
            TaskScheduler.UnobservedTaskException += (_, e) =>
            {
                problems.ReportUnexpected(e.Exception.GetBaseException());
                e.SetObserved();
            };

            var shell = new MainViewModel(_session, _covers, _galaxy, settings, problems);

            desktop.MainWindow = new MainWindow { DataContext = shell };
            desktop.ShutdownRequested += (_, _) =>
            {
                // Before the session, whose clients it uses: achievements still on their way to GOG get a
                // few seconds to land, and anything left stays pending on disk for next time. Off the UI
                // thread, since shutdown cannot await.
                if (_galaxy is { } galaxy)
                {
                    Task.Run(() => galaxy.DisposeAsync().AsTask()).GetAwaiter().GetResult();
                }

                _session?.Dispose();
                _covers?.Dispose();
            };

            // After start-up, so Avalonia's menu bar already exists to be added to. Without an Edit
            // menu, ⌘V does nothing inside the embedded sign-in browser: macOS routes editing
            // shortcuts through the main menu before they reach the focused view.
            Dispatcher.UIThread.Post(MacEditMenu.Install, DispatcherPriority.Background);

            // Fire and forget: the window opens immediately and fills in as the library arrives.
            _ = shell.StartAsync();
        }

        base.OnFrameworkInitializationCompleted();
    }
}
