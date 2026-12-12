using System.Collections.ObjectModel;
using System.Diagnostics;
using Avalonia;
using Avalonia.Styling;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Goggles.Core.Launching;
using Goggles.Core.Saves;
using Goggles.Core.Settings;
using Goggles.Desktop.Services;

namespace Goggles.Desktop.ViewModels;

/// <summary>
/// The Settings screen. Every change is saved and applied at once — there is no Save button to
/// forget — and the search box narrows the page to the sections that mention what was typed.
/// </summary>
public partial class SettingsViewModel : ViewModelBase
{
    /// <summary>Words each section answers to in the search box, beyond its visible text.</summary>
    private static readonly Dictionary<string, string> Keywords = new()
    {
        ["library"] = "library folder install location path directory games disk drive",
        ["downloads"] = "downloads units size speed mib mb gib gb bytes",
        ["appearance"] = "appearance theme dark light system colour color mode",
        ["saves"] = "cloud saves snapshots backup restore keep",
        ["windows"] = "windows runner crossover wine bottle prefix default",
        ["folders"] = "folders logs data files troubleshooting errors",
        ["about"] = "about version goggles",
    };

    private readonly AppSettingsStore _store;
    private readonly RunnerPreferences _runners;
    private readonly LibraryViewModel _library;
    private bool _isLoading;

    public SettingsViewModel(AppSettingsStore store, RunnerPreferences runners, LibraryViewModel library)
    {
        _store = store;
        _runners = runners;
        _library = library;

        _isLoading = true;
        var settings = store.Load();
        LibraryRoot = settings.EffectiveLibraryRoot;
        UseDecimalUnits = settings.SizeUnits == SizeUnits.Decimal;
        Theme = settings.Theme;
        SnapshotsToKeep = settings.SaveSnapshotsToKeep;
        _isLoading = false;
    }

    [ObservableProperty]
    public partial string Search { get; set; } = string.Empty;

    [ObservableProperty]
    public partial string LibraryRoot { get; set; }

    [ObservableProperty]
    public partial bool UseDecimalUnits { get; set; }

    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(IsSystemTheme), nameof(IsDarkTheme), nameof(IsLightTheme))]
    public partial AppTheme Theme { get; set; }

    /// <summary>A decimal because that is what NumericUpDown binds to; kept whole and within bounds by the store.</summary>
    [ObservableProperty]
    public partial decimal? SnapshotsToKeep { get; set; }

    /// <summary>CrossOver bottles and Wine prefixes found on this computer.</summary>
    public ObservableCollection<WindowsRunner> Runners { get; } = [];

    [ObservableProperty]
    public partial WindowsRunner? DefaultRunner { get; set; }

    public bool HasRunners => Runners.Count > 0;

    /// <summary>Windows games need a runner only off Windows.</summary>
    public bool OffersRunners => !OperatingSystem.IsWindows();

    public bool IsDefaultLibraryRoot => LibraryRoot == AppSettings.DefaultLibraryRoot();

    public string Version => typeof(SettingsViewModel).Assembly.GetName().Version?.ToString(3) ?? "dev";

    public string SizeExample => ByteSize.Format(4_294_967_296);

    public bool IsSystemTheme
    {
        get => Theme == AppTheme.System;
        set
        {
            if (value)
            {
                Theme = AppTheme.System;
            }
        }
    }

    public bool IsDarkTheme
    {
        get => Theme == AppTheme.Dark;
        set
        {
            if (value)
            {
                Theme = AppTheme.Dark;
            }
        }
    }

    public bool IsLightTheme
    {
        get => Theme == AppTheme.Light;
        set
        {
            if (value)
            {
                Theme = AppTheme.Light;
            }
        }
    }

    public bool ShowLibrary => Matches("library", "Library folder");

    public bool ShowDownloads => Matches("downloads", "Downloads sizes");

    public bool ShowAppearance => Matches("appearance", "Appearance");

    public bool ShowSaves => Matches("saves", "Cloud saves");

    public bool ShowWindows => OffersRunners && Matches("windows", "Windows games");

    public bool ShowFolders => Matches("folders", "Folders");

    public bool ShowAbout => Matches("about", "About");

    public bool HasNoMatches => !(ShowLibrary || ShowDownloads || ShowAppearance || ShowSaves || ShowWindows || ShowFolders || ShowAbout);

    /// <summary>Applies what is stored to the running app: theme and units. Call once at start-up.</summary>
    public static void Apply(AppSettings settings)
    {
        ByteSize.Units = settings.SizeUnits;
        ApplyTheme(settings.Theme);
    }

    /// <summary>Finds the runners when the screen is shown, since one may have been installed since.</summary>
    public void LoadRunners()
    {
        if (!OffersRunners)
        {
            return;
        }

        _isLoading = true;
        Runners.Clear();
        foreach (var runner in WindowsRunnerDiscovery.Find())
        {
            Runners.Add(runner);
        }

        DefaultRunner = _runners.Default(Runners);
        _isLoading = false;
        OnPropertyChanged(nameof(HasRunners));
    }

    /// <summary>From the folder picker in the view.</summary>
    public void SetLibraryRoot(string path) => LibraryRoot = path;

    [RelayCommand]
    private void ResetLibraryRoot() => LibraryRoot = AppSettings.DefaultLibraryRoot();

    [RelayCommand]
    private void ClearSearch() => Search = string.Empty;

    [RelayCommand]
    private void OpenLibrary() => Open(LibraryRoot, create: true);

    [RelayCommand]
    private static void OpenLogs() => Open(AppPaths.LogsDirectory, create: true);

    [RelayCommand]
    private static void OpenData() => Open(AppPaths.DataDirectory, create: true);

    [RelayCommand]
    private static void OpenSnapshots() => Open(SaveSyncRecord.DefaultRoot(), create: true);

    partial void OnSearchChanged(string value)
    {
        foreach (var name in new[]
                 {
                     nameof(ShowLibrary), nameof(ShowDownloads), nameof(ShowAppearance), nameof(ShowSaves),
                     nameof(ShowWindows), nameof(ShowFolders), nameof(ShowAbout), nameof(HasNoMatches),
                 })
        {
            OnPropertyChanged(name);
        }
    }

    partial void OnLibraryRootChanged(string value)
    {
        OnPropertyChanged(nameof(IsDefaultLibraryRoot));
        if (_isLoading || string.IsNullOrWhiteSpace(value))
        {
            return;
        }

        // The default is stored as no choice at all, so it follows the default if that ever moves.
        var root = value == AppSettings.DefaultLibraryRoot() ? null : value;
        var saved = _store.Update(settings => settings with { LibraryRoot = root });
        _library.SetInstallRoot(saved.EffectiveLibraryRoot);
    }

    partial void OnUseDecimalUnitsChanged(bool value)
    {
        if (_isLoading)
        {
            return;
        }

        var saved = _store.Update(settings => settings with { SizeUnits = value ? SizeUnits.Decimal : SizeUnits.Binary });
        ByteSize.Units = saved.SizeUnits;
        OnPropertyChanged(nameof(SizeExample));
    }

    partial void OnThemeChanged(AppTheme value)
    {
        if (_isLoading)
        {
            return;
        }

        _store.Update(settings => settings with { Theme = value });
        ApplyTheme(value);
    }

    partial void OnSnapshotsToKeepChanged(decimal? value)
    {
        if (_isLoading || value is not { } keep)
        {
            return;
        }

        _store.Update(settings => settings with { SaveSnapshotsToKeep = (int)keep });
    }

    partial void OnDefaultRunnerChanged(WindowsRunner? value)
    {
        if (!_isLoading && value is not null)
        {
            _runners.SetDefault(value);
        }
    }

    private bool Matches(string section, string title)
    {
        var search = Search.Trim();
        return search.Length == 0 ||
               title.Contains(search, StringComparison.CurrentCultureIgnoreCase) ||
               Keywords[section].Contains(search, StringComparison.CurrentCultureIgnoreCase);
    }

    private static void ApplyTheme(AppTheme theme)
    {
        if (Application.Current is { } app)
        {
            app.RequestedThemeVariant = theme switch
            {
                AppTheme.Dark => ThemeVariant.Dark,
                AppTheme.Light => ThemeVariant.Light,
                _ => ThemeVariant.Default,
            };
        }
    }

    private static void Open(string? path, bool create = false)
    {
        if (path is null)
        {
            return;
        }

        if (create)
        {
            Directory.CreateDirectory(path);
        }

        if (Directory.Exists(path))
        {
            Process.Start(new ProcessStartInfo(path) { UseShellExecute = true })?.Dispose();
        }
    }
}
