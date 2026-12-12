using CommunityToolkit.Mvvm.ComponentModel;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Saves;
using Goggles.Core.Settings;

namespace Goggles.Desktop.Services;

/// <summary>
/// Cloud-save syncs for the whole library, owned by the library screen rather than a game's page: the
/// sync after a game exits must happen whether or not its page is still open, and a page reopened
/// later shows how it went.
/// </summary>
public sealed class CloudSaves(SaveSyncService service, AppSettingsStore settings)
{
    private readonly Dictionary<long, GameSaves> _games = [];

    /// <summary>The state of one game's saves; the same object every time, so a page can bind to it.</summary>
    public GameSaves For(long productId)
    {
        if (!_games.TryGetValue(productId, out var game))
        {
            game = new GameSaves();
            _games[productId] = game;
        }

        return game;
    }

    /// <summary>
    /// Syncs one game's saves; false when it could not, or left a conflict to settle. Waits for a sync
    /// already running for the same game rather than overlapping it. Call from the UI thread.
    /// </summary>
    public async Task<bool> SyncAsync(long productId, SaveSyncRequest request)
    {
        var game = For(productId);
        await game.Gate.WaitAsync();
        try
        {
            game.IsSyncing = true;
            game.Status = "Syncing saves…";
            var result = await service.SyncAsync(WithSettings(request));

            game.Request = request;
            game.HasConflict = result.Conflicts.Count > 0;
            game.Status = Describe(result);
            return result.Enabled && !game.HasConflict;
        }
        catch (Exception exception) when (exception is GogApiException or GogAuthException or HttpRequestException
                                              or IOException or InvalidDataException or UnauthorizedAccessException
                                              or ArgumentException)
        {
            game.Status = $"Saves could not sync: {exception.Message}";
            return false;
        }
        finally
        {
            game.IsSyncing = false;
            game.Gate.Release();
        }
    }

    /// <summary>The snapshots of a game's saves, newest first; empty when there are none yet.</summary>
    public IReadOnlyList<SaveSnapshot> ListSnapshots(SaveSyncRequest request, string userId)
    {
        try
        {
            return service.ListSnapshots(request, userId);
        }
        catch (Exception exception) when (exception is IOException or UnauthorizedAccessException or ArgumentException)
        {
            return [];
        }
    }

    /// <summary>
    /// Puts a snapshot back, waiting for any sync of the same game first so the two never interleave.
    /// Returns a sentence for the game page. Call from the UI thread.
    /// </summary>
    public async Task<string> RestoreAsync(long productId, SaveSyncRequest request, string userId, SaveSnapshot snapshot)
    {
        var game = For(productId);
        await game.Gate.WaitAsync();
        try
        {
            game.IsSyncing = true;
            var restored = await service.RestoreSnapshotAsync(WithSettings(request), userId, snapshot.Id);
            game.Status = $"Restored {Files(restored)} from {snapshot.TakenAt.ToLocalTime():d MMM, HH:mm}. " +
                          "They go up to the cloud at the next sync.";
            return game.Status;
        }
        catch (Exception exception) when (exception is GogApiException or HttpRequestException or IOException
                                              or InvalidDataException or InvalidOperationException
                                              or UnauthorizedAccessException or ArgumentException)
        {
            game.Status = $"Saves could not be restored: {exception.Message}";
            return game.Status;
        }
        finally
        {
            game.IsSyncing = false;
            game.Gate.Release();
        }
    }

    private SaveSyncRequest WithSettings(SaveSyncRequest request) =>
        request with { SnapshotsToKeep = settings.Load().SaveSnapshotsToKeep };

    /// <summary>Where a game keeps its saves; empty when GOG names nowhere or cannot be reached.</summary>
    public async Task<IReadOnlyList<SaveFolder>> GetSaveFoldersAsync(string clientId, string os, SaveLocationResolver locations)
    {
        try
        {
            return await service.GetSaveFoldersAsync(clientId, os, locations);
        }
        catch (Exception exception) when (exception is GogApiException or HttpRequestException)
        {
            return [];
        }
    }

    private static string Describe(SaveSyncResult result)
    {
        if (!result.Enabled)
        {
            return "GOG keeps no cloud saves for this game on this platform";
        }

        if (result.Conflicts.Count > 0)
        {
            return $"{Files(result.Conflicts.Count)} changed both here and in the cloud since the last sync. " +
                   "Choose which to keep.";
        }

        var parts = new List<string>();
        if (result.Uploaded.Count > 0)
        {
            parts.Add($"uploaded {Files(result.Uploaded.Count)}");
        }

        if (result.Downloaded.Count > 0)
        {
            parts.Add($"downloaded {Files(result.Downloaded.Count)}");
        }

        var summary = parts.Count == 0 ? "Saves are in sync" : "Saves synced: " + string.Join(", ", parts);
        if (result.UnresolvedLocations.Count > 0)
        {
            summary += $" ({result.UnresolvedLocations.Count} save location(s) have no folder on this computer)";
        }

        if (result.SnapshotBefore is not null)
        {
            summary += ". What it replaced can be brought back with Restore saves";
        }

        return summary;
    }

    private static string Files(int count) => count == 1 ? "1 file" : $"{count} files";
}

/// <summary>One game's cloud saves, as the game page shows them.</summary>
public sealed partial class GameSaves : ObservableObject
{
    internal SemaphoreSlim Gate { get; } = new(1, 1);

    /// <summary>The last sync's request, so a conflict can be settled from a reopened page.</summary>
    internal SaveSyncRequest? Request { get; set; }

    [ObservableProperty]
    public partial bool IsSyncing { get; internal set; }

    [ObservableProperty]
    public partial string? Status { get; internal set; }

    [ObservableProperty]
    public partial bool HasConflict { get; internal set; }
}
