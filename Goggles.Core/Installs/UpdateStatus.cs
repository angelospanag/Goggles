using Goggles.Core.Api.ContentSystem.Models;

namespace Goggles.Core.Installs;

/// <summary>Whether an installed build is the newest on its branch.</summary>
public sealed record UpdateStatus
{
    public required string InstalledBuildId { get; init; }

    /// <summary>The newest build on the installed branch; null when GOG lists none Goggles can install.</summary>
    public Build? Latest { get; init; }

    public bool IsUpdateAvailable { get; init; }

    /// <summary>
    /// Works out the installed build's branch from GOG's list — <c>goggame-{id}.info</c> records the
    /// build id but not its branch — and compares it with the newest build there.
    /// </summary>
    /// <remarks>
    /// GOG lists builds newest first across every branch. An installed build missing from the list
    /// (withdrawn, or on a private branch this account cannot see) is compared with the default
    /// branch, the only one Goggles installs from. Only generation 2 builds count, since nothing else
    /// can be installed.
    /// </remarks>
    public static UpdateStatus Check(BuildList builds, string installedBuildId)
    {
        var items = builds.Items.Where(build => build.Generation == 2 && build.BuildId is not null).ToList();
        var installedAt = items.FindIndex(build => build.BuildId == installedBuildId);
        var branch = installedAt >= 0 ? items[installedAt].Branch : null;
        var latestAt = items.FindIndex(build => build.Branch == branch);
        var latest = latestAt >= 0 ? items[latestAt] : null;

        return new UpdateStatus
        {
            InstalledBuildId = installedBuildId,
            Latest = latest,

            // Newest first: a latest listed before the installed build is newer than it.
            IsUpdateAvailable = latest is not null && latest.BuildId != installedBuildId &&
                                (installedAt < 0 || latestAt < installedAt),
        };
    }
}
