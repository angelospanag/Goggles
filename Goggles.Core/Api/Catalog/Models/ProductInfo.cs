namespace Goggles.Core.Api.Catalog.Models;

/// <summary>
/// What the store says about a product — the text, people, genres, screenshots and system
/// requirements a game's page shows. Public catalogue data: nothing here depends on the account.
/// </summary>
public sealed record ProductInfo
{
    public required long Id { get; init; }

    public string? Title { get; init; }

    /// <summary>The store description as plain text; GOG publishes it as HTML.</summary>
    public string? Description { get; init; }

    public IReadOnlyList<string> Developers { get; init; } = [];

    public string? Publisher { get; init; }

    /// <summary>Genre and theme tags, broadest first ("Strategy", "Turn-based", …).</summary>
    public IReadOnlyList<string> Genres { get; init; } = [];

    /// <summary>Store features such as "Single-player" or "Cloud saves".</summary>
    public IReadOnlyList<string> Features { get; init; } = [];

    /// <summary>The original release, not the date the game arrived on GOG.</summary>
    public DateTimeOffset? ReleasedAt { get; init; }

    public IReadOnlyList<Screenshot> Screenshots { get; init; } = [];

    /// <summary>
    /// The art Galaxy shows behind a game's page. Same 2560×670 as the store's background but
    /// compressed far less (662 KB against 330 KB for OCTOPATH TRAVELER II), which shows once it is
    /// stretched across a window.
    /// </summary>
    public Uri? BackgroundImage { get; init; }

    /// <summary>Portrait box art, 342×482 — the cover Galaxy and Heroic show in their library grids.</summary>
    public Uri? BoxArtImage { get; init; }

    /// <summary>One entry per operating system the store lists.</summary>
    public IReadOnlyList<SystemRequirements> Requirements { get; init; } = [];

    /// <summary>The requirements for <paramref name="os"/> ("windows", "osx", "linux"), if listed.</summary>
    public SystemRequirements? RequirementsFor(string os) =>
        Requirements.FirstOrDefault(entry => string.Equals(entry.Os, os, StringComparison.OrdinalIgnoreCase));
}

/// <summary>
/// A screenshot, served in several renditions. GOG publishes a URL template with a
/// <c>{formatter}</c> placeholder rather than one URL.
/// </summary>
public sealed record Screenshot(string Template)
{
    /// <summary>The 748 px wide rendition the store's product cards use — right for thumbnails.</summary>
    public const string Card = "product_card_screenshot_748";

    /// <summary>The largest rendition offered, 1600 px wide.</summary>
    public const string Large = "1600";

    public Uri At(string formatter) => new(Template.Replace("{formatter}", formatter, StringComparison.Ordinal));
}

public sealed record SystemRequirements
{
    /// <summary>"windows", "osx" or "linux" — the same names the content system uses.</summary>
    public required string Os { get; init; }

    /// <summary>Minimum first, then recommended, when both are listed.</summary>
    public IReadOnlyList<RequirementSet> Sets { get; init; } = [];
}

public sealed record RequirementSet
{
    /// <summary>"minimum" or "recommended".</summary>
    public required string Type { get; init; }

    public IReadOnlyList<Requirement> Items { get; init; } = [];
}

/// <param name="Id">Stable key, e.g. "processor" or "memory".</param>
/// <param name="Name">Display label, without GOG's trailing colon.</param>
/// <param name="Value">What is required, e.g. "2 GB RAM".</param>
public sealed record Requirement(string Id, string Name, string Value);
