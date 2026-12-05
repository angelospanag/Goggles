namespace Goggles.Core.Api.Gameplay.Models;

/// <summary>
/// One achievement as a game's Galaxy SDK sees it: addressed by GOG's numeric id, which is what the
/// SDK unlocks by, rather than only by key like <see cref="Achievement"/>.
/// </summary>
public sealed record GalaxyAchievement
{
    public required ulong Id { get; init; }

    public string Key { get; init; } = "";

    public string Name { get; init; } = "";

    public string Description { get; init; } = "";

    public string ImageUrlLocked { get; init; } = "";

    public string ImageUrlUnlocked { get; init; } = "";

    public bool VisibleWhileLocked { get; init; }

    public DateTimeOffset? UnlockedAt { get; init; }

    public float Rarity { get; init; }

    public string RarityLevelDescription { get; init; } = "";

    public string RarityLevelSlug { get; init; } = "";
}

/// <summary>Every achievement of a game, and GOG's <c>achievements_mode</c> for it, passed to the SDK as is.</summary>
public sealed record GalaxyAchievements
{
    public string Mode { get; init; } = "";

    public IReadOnlyList<GalaxyAchievement> Items { get; init; } = [];
}

/// <summary>How a <see cref="GalaxyStat"/> is kept. Average-rate stats are floats on the wire.</summary>
public enum GalaxyStatType
{
    Int,
    Float,
    AverageRate,
}

/// <summary>
/// One of a game's stats — counters the game keeps on GOG, and from which some games derive their
/// achievements. Values are doubles here whatever the type: an int stat's range fits one exactly, and
/// it is narrowed again only at the protocol boundary.
/// </summary>
public sealed record GalaxyStat
{
    public required ulong Id { get; init; }

    public string Key { get; init; } = "";

    public GalaxyStatType Type { get; init; }

    public double Value { get; init; }

    public double? DefaultValue { get; init; }

    public double? MinValue { get; init; }

    public double? MaxValue { get; init; }

    public double? MaxChange { get; init; }

    public double? Window { get; init; }

    public bool IncrementOnly { get; init; }
}
