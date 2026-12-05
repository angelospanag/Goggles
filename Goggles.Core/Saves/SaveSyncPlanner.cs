using Goggles.Core.Api.CloudStorage.Models;

namespace Goggles.Core.Saves;

/// <summary>A save file on disk, named as cloud storage names it (<c>saves/SaveGame.dat</c>).</summary>
public sealed record LocalSaveFile(string Name, string Path, long Size, long ModifiedUtcTicks);

public enum SaveSyncAction
{
    Upload,
    Download,

    /// <summary>Both sides changed since the last sync, or there is no last sync to tell by.</summary>
    Conflict,
}

public sealed record SaveSyncStep(string Name, SaveSyncAction Action);

/// <summary>
/// Decides, file by file, which way a sync goes. Pure: it only compares the two sides with the
/// <see cref="SaveSyncRecord"/>.
/// </summary>
/// <remarks>
/// Nothing is ever deleted. A file missing on one side is copied from the other, even if it was
/// deleted on purpose — a save slot can come back, but a save is never lost to a sync.
/// </remarks>
public static class SaveSyncPlanner
{
    public static IReadOnlyList<SaveSyncStep> Plan(
        IReadOnlyCollection<LocalSaveFile> local,
        IReadOnlyCollection<CloudFile> cloud,
        IReadOnlyDictionary<string, SyncedFile> record)
    {
        var localByName = local.ToDictionary(file => file.Name, StringComparer.Ordinal);
        var cloudByName = cloud.ToDictionary(file => file.Name, StringComparer.Ordinal);
        var steps = new List<SaveSyncStep>();

        foreach (var name in localByName.Keys.Union(cloudByName.Keys).Order(StringComparer.Ordinal))
        {
            var mine = localByName.GetValueOrDefault(name);
            var theirs = cloudByName.GetValueOrDefault(name);
            record.TryGetValue(name, out var synced);

            SaveSyncAction? action = (mine, theirs) switch
            {
                (not null, null) => SaveSyncAction.Upload,
                (null, not null) => SaveSyncAction.Download,

                // On both sides with nothing recorded: a first sync, or a record that was lost. The
                // service settles the ones whose contents match without asking.
                (not null, not null) when synced is null => SaveSyncAction.Conflict,
                (not null, not null) => (LocalChanged(mine, synced!), theirs.Hash != synced!.CloudHash) switch
                {
                    (true, true) => SaveSyncAction.Conflict,
                    (true, false) => SaveSyncAction.Upload,
                    (false, true) => SaveSyncAction.Download,
                    _ => null,
                },
                _ => null,
            };

            if (action is { } chosen)
            {
                steps.Add(new SaveSyncStep(name, chosen));
            }
        }

        return steps;
    }

    private static bool LocalChanged(LocalSaveFile file, SyncedFile synced) =>
        file.Size != synced.Size || file.ModifiedUtcTicks != synced.ModifiedUtcTicks;
}
