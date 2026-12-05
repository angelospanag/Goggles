namespace Goggles.Core.Api.RemoteConfig.Models;

/// <summary>Whether a game keeps cloud saves on one platform, and where they live on disk.</summary>
public sealed record CloudSaveSettings
{
    /// <summary>Set per platform: The Coma 2 enables cloud saves on Windows and not on macOS.</summary>
    public bool Enabled { get; init; }

    public IReadOnlyList<CloudSaveLocation> Locations { get; init; } = [];

    /// <summary>How much the game may store, in bytes; GOG has answered 200 MiB for every game seen.</summary>
    public long? Quota { get; init; }
}

/// <summary>
/// One save folder. <see cref="Name"/> prefixes every file name in cloud storage (<c>saves/…</c>);
/// <see cref="Template"/> is a path such as
/// <c>&lt;?APPLICATION_SUPPORT?&gt;/unity.Funselektor Labs Inc..Absolute Drift/GOG_cloud</c>.
/// </summary>
public sealed record CloudSaveLocation(string Name, string Template);
