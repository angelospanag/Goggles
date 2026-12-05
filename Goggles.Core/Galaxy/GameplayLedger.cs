using System.Text.Json;
using Goggles.Core.Api.Gameplay.Models;

namespace Goggles.Core.Galaxy;

/// <summary>
/// One game's achievements and stats for one user, as GOG last reported them plus what the game has
/// changed since, and which of those changes GOG has not been told about yet. Kept on disk, so an
/// unlock earned offline, or in a session that ended before it could be sent, is sent next time.
/// </summary>
/// <remarks>
/// <para>
/// Comet keeps the same thing in SQLite, with a <c>changed</c> column; the game is answered from it,
/// and a sync pushes the changed rows. A clear is a change like any other: it is sent as an unlock
/// with no date, which is how GOG takes one back.
/// </para>
/// <para>
/// Not thread-safe; <see cref="CommunicationHandler"/> serialises access to each game's ledger.
/// Unlike <c>library.json</c> this is a record rather than a cache — pending changes exist nowhere
/// else — but an unreadable file still reads as empty, since there is nothing better to do with it.
/// </para>
/// </remarks>
public sealed class GameplayLedger
{
    /// <summary>Bumped whenever the stored shape changes, so an old file is ignored rather than misread.</summary>
    private const int FormatVersion = 1;

    private static readonly JsonSerializerOptions JsonOptions = new() { PropertyNamingPolicy = JsonNamingPolicy.CamelCase };

    private readonly List<GalaxyAchievement> _achievements = [];
    private readonly List<GalaxyStat> _stats = [];
    private readonly HashSet<ulong> _pendingAchievements = [];
    private readonly HashSet<ulong> _pendingStats = [];

    private GameplayLedger(string? path) => Path = path;

    /// <summary>Where the ledger is saved; null for a game whose client id cannot name a file.</summary>
    public string? Path { get; }

    /// <summary>GOG's <c>achievements_mode</c>, passed through to the game.</summary>
    public string AchievementsMode { get; private set; } = "";

    /// <summary>Whether GOG has ever answered for this game's achievements, so an empty list means "none".</summary>
    public bool HasAchievements { get; private set; }

    /// <summary>Whether GOG has ever answered for this game's stats.</summary>
    public bool HasStats { get; private set; }

    public IReadOnlyList<GalaxyAchievement> Achievements => _achievements;

    public IReadOnlyList<GalaxyStat> Stats => _stats;

    public bool HasPendingChanges => _pendingAchievements.Count > 0 || _pendingStats.Count > 0;

    public static string DefaultRoot() => System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "gameplay");

    /// <summary>
    /// Reads the ledger for <paramref name="clientId"/> under <paramref name="root"/>, or starts an empty
    /// one. The client id comes from the game, so one that is not purely digits — every real one is —
    /// gets a ledger that lives in memory only rather than becoming part of a path.
    /// </summary>
    public static async Task<GameplayLedger> LoadAsync(
        string root,
        ulong userId,
        string clientId,
        CancellationToken cancellationToken = default)
    {
        var path = clientId.Length > 0 && clientId.All(char.IsAsciiDigit)
            ? System.IO.Path.Combine(root, userId.ToString(System.Globalization.CultureInfo.InvariantCulture), clientId + ".json")
            : null;

        var ledger = new GameplayLedger(path);
        if (path is null || !File.Exists(path))
        {
            return ledger;
        }

        try
        {
            await using var stream = File.OpenRead(path);
            var stored = await JsonSerializer.DeserializeAsync<Stored>(stream, JsonOptions, cancellationToken)
                .ConfigureAwait(false);
            if (stored is { Version: FormatVersion })
            {
                ledger.AchievementsMode = stored.AchievementsMode;
                ledger.HasAchievements = stored.HasAchievements;
                ledger.HasStats = stored.HasStats;
                ledger._achievements.AddRange(stored.Achievements);
                ledger._stats.AddRange(stored.Stats);
                ledger._pendingAchievements.UnionWith(stored.PendingAchievements);
                ledger._pendingStats.UnionWith(stored.PendingStats);
            }
        }
        catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
        {
        }

        return ledger;
    }

    /// <summary>Writes the ledger, replacing the old file only once the new one is complete.</summary>
    public async Task SaveAsync(CancellationToken cancellationToken = default)
    {
        if (Path is null)
        {
            return;
        }

        Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
        var stored = new Stored
        {
            Version = FormatVersion,
            AchievementsMode = AchievementsMode,
            HasAchievements = HasAchievements,
            HasStats = HasStats,
            Achievements = _achievements,
            Stats = _stats,
            PendingAchievements = [.. _pendingAchievements],
            PendingStats = [.. _pendingStats],
        };

        var temporary = Path + ".tmp";
        await using (var stream = File.Create(temporary))
        {
            await JsonSerializer.SerializeAsync(stream, stored, JsonOptions, cancellationToken).ConfigureAwait(false);
        }

        File.Move(temporary, Path, overwrite: true);
    }

    /// <summary>
    /// Takes GOG's achievements as the truth, except where a change GOG has not heard about yet is
    /// newer: those keep their local unlock state.
    /// </summary>
    public void ReplaceAchievements(GalaxyAchievements online)
    {
        var local = _achievements.ToDictionary(achievement => achievement.Id);
        _achievements.Clear();
        foreach (var achievement in online.Items)
        {
            _achievements.Add(_pendingAchievements.Contains(achievement.Id) && local.TryGetValue(achievement.Id, out var mine)
                ? achievement with { UnlockedAt = mine.UnlockedAt }
                : achievement);
        }

        // A pending change to an achievement GOG no longer lists can never be sent.
        _pendingAchievements.IntersectWith(_achievements.Select(achievement => achievement.Id));
        AchievementsMode = online.Mode;
        HasAchievements = true;
    }

    /// <summary>As <see cref="ReplaceAchievements"/>, for stats: pending values survive.</summary>
    public void ReplaceStats(IReadOnlyList<GalaxyStat> online)
    {
        var local = _stats.ToDictionary(stat => stat.Id);
        _stats.Clear();
        foreach (var stat in online)
        {
            _stats.Add(_pendingStats.Contains(stat.Id) && local.TryGetValue(stat.Id, out var mine)
                ? stat with { Value = mine.Value }
                : stat);
        }

        _pendingStats.IntersectWith(_stats.Select(stat => stat.Id));
        HasStats = true;
    }

    /// <summary>
    /// Records an unlock; false if it was already unlocked, which keeps the original date as GOG
    /// would. An id not seen yet — a game that unlocks before it has asked for the list — is still
    /// recorded, since sending it needs nothing but the id.
    /// </summary>
    public bool Unlock(ulong achievementId, DateTimeOffset unlockedAt)
    {
        var index = _achievements.FindIndex(achievement => achievement.Id == achievementId);
        if (index < 0)
        {
            _achievements.Add(new GalaxyAchievement { Id = achievementId, UnlockedAt = unlockedAt });
        }
        else if (_achievements[index].UnlockedAt is not null)
        {
            return false;
        }
        else
        {
            _achievements[index] = _achievements[index] with { UnlockedAt = unlockedAt };
        }

        _pendingAchievements.Add(achievementId);
        return true;
    }

    /// <summary>Takes an unlock back; false if there was nothing to clear.</summary>
    public bool Clear(ulong achievementId)
    {
        var index = _achievements.FindIndex(achievement => achievement.Id == achievementId);
        if (index < 0 || _achievements[index].UnlockedAt is null)
        {
            return false;
        }

        _achievements[index] = _achievements[index] with { UnlockedAt = null };
        _pendingAchievements.Add(achievementId);
        return true;
    }

    /// <summary>Sets a stat; false if it already had that value.</summary>
    public bool UpdateStat(ulong statId, GalaxyStatType type, double value)
    {
        var index = _stats.FindIndex(stat => stat.Id == statId);
        if (index < 0)
        {
            _stats.Add(new GalaxyStat { Id = statId, Type = type, Value = value });
        }
        else if (_stats[index].Value.Equals(value))
        {
            return false;
        }
        else
        {
            _stats[index] = _stats[index] with { Value = value };
        }

        _pendingStats.Add(statId);
        return true;
    }

    /// <summary>The achievements whose state GOG has not been told about yet.</summary>
    public IReadOnlyList<GalaxyAchievement> PendingAchievements() =>
        _achievements.Where(achievement => _pendingAchievements.Contains(achievement.Id)).ToList();

    /// <summary>The stats whose value GOG has not been told about yet.</summary>
    public IReadOnlyList<GalaxyStat> PendingStats() =>
        _stats.Where(stat => _pendingStats.Contains(stat.Id)).ToList();

    /// <summary>
    /// Marks what was sent as sent — unless the game changed it again while it was on its way, in
    /// which case the newer value is still pending.
    /// </summary>
    public void MarkSent(IEnumerable<GalaxyAchievement> achievements, IEnumerable<GalaxyStat> stats)
    {
        foreach (var sent in achievements)
        {
            if (_achievements.Find(achievement => achievement.Id == sent.Id) is { } current
                && current.UnlockedAt == sent.UnlockedAt)
            {
                _pendingAchievements.Remove(sent.Id);
            }
        }

        foreach (var sent in stats)
        {
            if (_stats.Find(stat => stat.Id == sent.Id) is { } current && current.Value.Equals(sent.Value))
            {
                _pendingStats.Remove(sent.Id);
            }
        }
    }

    private sealed record Stored
    {
        public int Version { get; init; }

        public string AchievementsMode { get; init; } = "";

        public bool HasAchievements { get; init; }

        public bool HasStats { get; init; }

        public List<GalaxyAchievement> Achievements { get; init; } = [];

        public List<GalaxyStat> Stats { get; init; } = [];

        public List<ulong> PendingAchievements { get; init; } = [];

        public List<ulong> PendingStats { get; init; } = [];
    }
}
