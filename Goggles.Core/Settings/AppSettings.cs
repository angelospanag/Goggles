using System.Text.Json;
using System.Text.Json.Serialization;

namespace Goggles.Core.Settings;

/// <summary>How sizes and speeds are written.</summary>
public enum SizeUnits
{
    /// <summary>Powers of 1024 — MiB, GiB — which is what disks and the download engine count in.</summary>
    Binary,

    /// <summary>Powers of 1000 — MB, GB — which is what GOG's store and macOS's Finder show.</summary>
    Decimal,
}

/// <summary>Light, dark, or whatever the operating system is using.</summary>
public enum AppTheme
{
    System,
    Dark,
    Light,
}

/// <summary>The choices on the settings screen. Every value has a default, so a missing or older
/// file reads as the defaults for whatever it does not mention.</summary>
public sealed record AppSettings
{
    /// <summary>How many save snapshots each game keeps; the oldest go first.</summary>
    public const int DefaultSnapshotsToKeep = 10;

    /// <summary>Where games are installed. Null means <see cref="DefaultLibraryRoot"/>.</summary>
    public string? LibraryRoot { get; init; }

    public SizeUnits SizeUnits { get; init; } = SizeUnits.Binary;

    public AppTheme Theme { get; init; } = AppTheme.System;

    public int SaveSnapshotsToKeep { get; init; } = DefaultSnapshotsToKeep;

    /// <summary>Hidden games stay in the library but out of every filter except Hidden.</summary>
    public bool ShowHiddenGames { get; init; }

    /// <summary>The library root in effect: the chosen one, or the default.</summary>
    [JsonIgnore]
    public string EffectiveLibraryRoot => string.IsNullOrWhiteSpace(LibraryRoot) ? DefaultLibraryRoot() : LibraryRoot;

    /// <summary><c>~/Games/Goggles</c>, shared by the desktop app and the CLI.</summary>
    public static string DefaultLibraryRoot() => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.UserProfile),
        "Games",
        "Goggles");
}

/// <summary>
/// Reads and writes <see cref="AppSettings"/> as <c>settings.json</c> beside the other app data, so the
/// CLI installs into the same library folder the desktop app was told to use.
/// </summary>
public sealed class AppSettingsStore
{
    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        WriteIndented = true,
        Converters = { new JsonStringEnumConverter(JsonNamingPolicy.CamelCase) },
    };

    private readonly Lock _gate = new();
    private AppSettings? _cached;

    public AppSettingsStore(string? path = null) => Path = path ?? DefaultPath();

    public string Path { get; }

    public static string DefaultPath() => System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "settings.json");

    /// <summary>Raised after <see cref="Save"/>, on the thread that saved.</summary>
    public event EventHandler<AppSettings>? Changed;

    /// <summary>The stored settings, or the defaults when there are none or the file cannot be read —
    /// a broken settings file should cost the user their choices, not the app.</summary>
    public AppSettings Load()
    {
        lock (_gate)
        {
            if (_cached is not null)
            {
                return _cached;
            }

            try
            {
                _cached = File.Exists(Path)
                    ? JsonSerializer.Deserialize<AppSettings>(File.ReadAllText(Path), JsonOptions) ?? new AppSettings()
                    : new AppSettings();
            }
            catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException
                                                  or NotSupportedException)
            {
                _cached = new AppSettings();
            }

            return _cached;
        }
    }

    /// <summary>Stores <paramref name="settings"/>; kept for this run even if the file cannot be written.</summary>
    public void Save(AppSettings settings)
    {
        lock (_gate)
        {
            _cached = settings with { SaveSnapshotsToKeep = Math.Clamp(settings.SaveSnapshotsToKeep, 1, 100) };

            try
            {
                Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
                var temporary = Path + ".tmp";
                File.WriteAllText(temporary, JsonSerializer.Serialize(_cached, JsonOptions));
                File.Move(temporary, Path, overwrite: true);
            }
            catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
            {
            }
        }

        Changed?.Invoke(this, _cached);
    }

    /// <summary>Applies <paramref name="change"/> to the current settings and saves the result.</summary>
    public AppSettings Update(Func<AppSettings, AppSettings> change)
    {
        var updated = change(Load());
        Save(updated);
        return Load();
    }
}
