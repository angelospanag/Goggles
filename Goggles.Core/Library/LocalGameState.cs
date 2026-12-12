using System.Text.Json;

namespace Goggles.Core.Library;

/// <summary>
/// What Goggles knows about games that GOG does not keep: which ones the user marked as favourites,
/// which they hid or brought back from GOG's hidden list, and when each was last started from here.
/// Stored as a small JSON file beside the tokens.
/// </summary>
/// <remarks>
/// GOG's sessions endpoint reports only a total (<c>{"time_sum": 571}</c>, confirmed live), so
/// "last played" can only come from launches Goggles itself made — the same as Heroic, which keeps
/// its own record too.
/// </remarks>
public sealed class LocalGameState
{
    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        WriteIndented = true,
    };

    private readonly Lock _gate = new();
    private readonly TimeProvider _time;
    private Stored? _cached;

    public LocalGameState(string? path = null, TimeProvider? timeProvider = null)
    {
        Path = path ?? DefaultPath();
        _time = timeProvider ?? TimeProvider.System;
    }

    public string Path { get; }

    public static string DefaultPath() => System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "games.json");

    public bool IsFavorite(long productId)
    {
        lock (_gate)
        {
            return Load().Favorites.Contains(productId);
        }
    }

    public IReadOnlySet<long> Favorites()
    {
        lock (_gate)
        {
            return Load().Favorites.ToHashSet();
        }
    }

    public void SetFavorite(long productId, bool favorite) => Update(stored =>
    {
        if (favorite)
        {
            stored.Favorites.Add(productId);
        }
        else
        {
            stored.Favorites.Remove(productId);
        }
    });

    public DateTimeOffset? LastPlayed(long productId)
    {
        lock (_gate)
        {
            return Load().LastPlayed.TryGetValue(productId, out var when) ? when : null;
        }
    }

    /// <summary>Every game started from Goggles and when, read once — for sorting a whole library.</summary>
    public IReadOnlyDictionary<long, DateTimeOffset> AllLastPlayed()
    {
        lock (_gate)
        {
            return new Dictionary<long, DateTimeOffset>(Load().LastPlayed);
        }
    }

    /// <summary>
    /// Whether <paramref name="productId"/> is hidden from the library: the user's own choice if they
    /// made one here, otherwise GOG's (<paramref name="hiddenOnGog"/>). Hiding is kept locally rather
    /// than sent to GOG, whose endpoint for it is undocumented; a game hidden on GOG's website arrives
    /// hidden, and can be shown here without touching the account.
    /// </summary>
    public bool IsHidden(long productId, bool hiddenOnGog)
    {
        lock (_gate)
        {
            return Load().Hidden.TryGetValue(productId, out var hidden) ? hidden : hiddenOnGog;
        }
    }

    /// <summary>Every choice made here, read once — for filtering a whole library.</summary>
    public IReadOnlyDictionary<long, bool> HiddenOverrides()
    {
        lock (_gate)
        {
            return new Dictionary<long, bool>(Load().Hidden);
        }
    }

    /// <summary>Hides or shows a game. Matching GOG's own flag forgets the override, so a later change
    /// on GOG's website is followed again.</summary>
    public void SetHidden(long productId, bool hidden, bool hiddenOnGog) => Update(stored =>
    {
        if (hidden == hiddenOnGog)
        {
            stored.Hidden.Remove(productId);
        }
        else
        {
            stored.Hidden[productId] = hidden;
        }
    });

    /// <summary>Records that <paramref name="productId"/> was started now.</summary>
    public void RecordPlayed(long productId) => Update(stored => stored.LastPlayed[productId] = _time.GetUtcNow());

    private void Update(Action<Stored> change)
    {
        lock (_gate)
        {
            var stored = Load();
            change(stored);

            try
            {
                Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
                var temporary = Path + ".tmp";
                File.WriteAllText(temporary, JsonSerializer.Serialize(stored, JsonOptions));
                File.Move(temporary, Path, overwrite: true);
            }
            catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
            {
                // Kept in memory for this run; a favourite that does not survive a restart is not
                // worth interrupting anyone over.
            }
        }
    }

    private Stored Load()
    {
        if (_cached is not null)
        {
            return _cached;
        }

        try
        {
            _cached = File.Exists(Path)
                ? JsonSerializer.Deserialize<Stored>(File.ReadAllText(Path), JsonOptions) ?? new Stored()
                : new Stored();
        }
        catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
        {
            _cached = new Stored();
        }

        return _cached;
    }

    private sealed class Stored
    {
        public HashSet<long> Favorites { get; set; } = [];

        public Dictionary<long, DateTimeOffset> LastPlayed { get; set; } = [];

        /// <summary>Only games whose state differs from GOG's: true hides one, false shows one GOG hides.</summary>
        public Dictionary<long, bool> Hidden { get; set; } = [];
    }
}
