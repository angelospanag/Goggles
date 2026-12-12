using System.Globalization;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.CloudStorage;
using Goggles.Core.Api.CloudStorage.Models;
using Goggles.Core.Api.RemoteConfig;

namespace Goggles.Core.Saves;

/// <summary>How to settle files that changed on both sides.</summary>
public enum SaveConflictChoice
{
    KeepLocal,
    KeepCloud,
}

public sealed record SaveSyncRequest
{
    /// <summary>The game's Galaxy client, from its build manifest — not its product id.</summary>
    public required string ClientId { get; init; }

    public required string ClientSecret { get; init; }

    /// <summary>The installed build's platform (<c>windows</c>, <c>osx</c>, <c>linux</c>), which picks
    /// the save locations: GOG configures them per platform.</summary>
    public required string Os { get; init; }

    public required SaveLocationResolver Locations { get; init; }

    /// <summary>Null leaves conflicts alone and reports them, so the user can be asked.</summary>
    public SaveConflictChoice? Conflicts { get; init; }

    /// <summary>How many <see cref="SaveSnapshots"/> of this game to keep.</summary>
    public int SnapshotsToKeep { get; init; } = Settings.AppSettings.DefaultSnapshotsToKeep;
}

public sealed record SaveSyncResult
{
    /// <summary>False when GOG keeps no cloud saves for this game on this platform.</summary>
    public bool Enabled { get; init; }

    public IReadOnlyList<string> Uploaded { get; init; } = [];

    public IReadOnlyList<string> Downloaded { get; init; } = [];

    /// <summary>Files that changed on both sides and were left alone; sync again with a choice.</summary>
    public IReadOnlyList<string> Conflicts { get; init; } = [];

    /// <summary>Location templates this platform has no folder for; their files were not synced.</summary>
    public IReadOnlyList<string> UnresolvedLocations { get; init; } = [];

    /// <summary>The local saves as they were before this sync, when it changed anything. Restoring it
    /// undoes a download over a local save.</summary>
    public SaveSnapshot? SnapshotBefore { get; init; }
}

/// <summary>
/// Syncs one game's saves with GOG's cloud storage, the way Galaxy does around a play session: run
/// it before the game starts and after it exits.
/// </summary>
/// <remarks>
/// <para>
/// Which way each file goes is <see cref="SaveSyncPlanner"/>'s decision, made against the
/// <see cref="SaveSyncRecord"/> of the last sync. Nothing is deleted on either side, and the local saves
/// are snapshotted (<see cref="SaveSnapshots"/>) before and after any sync that changes them, so no
/// sync can lose a save.
/// </para>
/// <para>
/// Not safe to run twice at once for the same game; callers serialise syncs per game.
/// </para>
/// </remarks>
public sealed class SaveSyncService
{
    private readonly AuthService _auth;
    private readonly RemoteConfigClient _remoteConfig;
    private readonly CloudStorageClient _storage;
    private readonly string _root;
    private readonly TimeProvider _time;

    /// <param name="root">Where sync records and snapshots go; defaults to <see cref="SaveSyncRecord.DefaultRoot"/>.</param>
    public SaveSyncService(
        AuthService auth,
        RemoteConfigClient remoteConfig,
        CloudStorageClient storage,
        string? root = null,
        TimeProvider? time = null)
    {
        _auth = auth;
        _remoteConfig = remoteConfig;
        _storage = storage;
        _root = root ?? SaveSyncRecord.DefaultRoot();
        _time = time ?? TimeProvider.System;
        Snapshots = new SaveSnapshots(_root, _time);
    }

    /// <summary>The copies of local saves taken around each sync.</summary>
    public SaveSnapshots Snapshots { get; }

    /// <summary>
    /// Snapshots of one game's saves in the place <paramref name="request"/> describes, newest first.
    /// Needs no network: <paramref name="userId"/> is the signed-in account's, which is the user id
    /// a game's own token carries too.
    /// </summary>
    public IReadOnlyList<SaveSnapshot> ListSnapshots(SaveSyncRequest request, string userId) =>
        Snapshots.List(userId, request.ClientId, request.Locations.Scope);

    /// <summary>
    /// Puts a snapshot's files back where the game keeps its saves, after snapshotting what is there
    /// now. The next sync uploads them, or asks if the cloud changed too. Returns how many files
    /// were written.
    /// </summary>
    public async Task<int> RestoreSnapshotAsync(
        SaveSyncRequest request,
        string userId,
        string snapshotId,
        CancellationToken cancellationToken = default)
    {
        var folders = await GetSaveFoldersAsync(request.ClientId, request.Os, request.Locations, cancellationToken)
            .ConfigureAwait(false);
        return Snapshots.Restore(userId, request.ClientId, request.Locations.Scope, snapshotId, folders, request.SnapshotsToKeep);
    }

    /// <summary>
    /// Where this game keeps its saves on this machine, whether or not anything is there yet. Empty
    /// when GOG names no cloud-save location for the platform — the only place Goggles learns of one.
    /// Needs no token: remote-config is public.
    /// </summary>
    public async Task<IReadOnlyList<SaveFolder>> GetSaveFoldersAsync(
        string clientId,
        string os,
        SaveLocationResolver locations,
        CancellationToken cancellationToken = default)
    {
        var settings = await _remoteConfig.GetCloudSaveSettingsAsync(clientId, os, cancellationToken).ConfigureAwait(false);
        return [.. settings.Locations
            .Select(locations.Resolve)
            .OfType<SaveFolder>()];
    }

    public async Task<SaveSyncResult> SyncAsync(SaveSyncRequest request, CancellationToken cancellationToken = default)
    {
        var settings = await _remoteConfig.GetCloudSaveSettingsAsync(request.ClientId, request.Os, cancellationToken)
            .ConfigureAwait(false);
        if (!settings.Enabled || settings.Locations.Count == 0)
        {
            return new SaveSyncResult { Enabled = false };
        }

        var folders = new List<SaveFolder>();
        var unresolved = new List<string>();
        foreach (var location in settings.Locations)
        {
            if (request.Locations.Resolve(location) is { } folder)
            {
                folders.Add(folder);
            }
            else
            {
                unresolved.Add(location.Template);
            }
        }

        // A 403 here means the account does not own the game; AuthService keeps that from signing out.
        var token = await _auth.GetTokenForClientAsync(request.ClientId, request.ClientSecret, cancellationToken: cancellationToken)
            .ConfigureAwait(false);
        if (token.UserId is not { Length: > 0 } userId)
        {
            throw new GogApiException($"The token for client {request.ClientId} carried no user id.");
        }

        var game = new GameContext(userId, request.ClientId, token.AccessToken);

        // Files under a location this machine cannot resolve are left alone, not downloaded somewhere.
        var cloud = (await _storage.ListAsync(userId, request.ClientId, token.AccessToken, cancellationToken).ConfigureAwait(false))
            .Where(file => FolderFor(folders, file.Name) is not null)
            .ToList();
        var local = folders.SelectMany(Scan).ToList();
        var record = await SaveSyncRecord.LoadAsync(_root, userId, request.ClientId, request.Locations.Scope, cancellationToken)
            .ConfigureAwait(false);

        var steps = SaveSyncPlanner.Plan(local, cloud, record.Files);
        var localByName = local.ToDictionary(file => file.Name, StringComparer.Ordinal);
        var cloudByName = cloud.ToDictionary(file => file.Name, StringComparer.Ordinal);
        var uploaded = new List<string>();
        var downloaded = new List<string>();
        var conflicts = new List<string>();

        // Before anything moves, so a download over a local save, or a choice of the cloud's side,
        // can be undone. Identical to the last snapshot, it costs nothing and is not kept.
        var before = steps.Count > 0
            ? Snapshots.Take(userId, request.ClientId, request.Locations.Scope, folders, "Before sync", request.SnapshotsToKeep)
            : null;

        try
        {
            foreach (var step in steps)
            {
                cancellationToken.ThrowIfCancellationRequested();
                var mine = localByName.GetValueOrDefault(step.Name);
                var theirs = cloudByName.GetValueOrDefault(step.Name);

                switch (step.Action)
                {
                    case SaveSyncAction.Upload:
                        await UploadAsync(game, mine!, record, cancellationToken).ConfigureAwait(false);
                        uploaded.Add(step.Name);
                        break;

                    case SaveSyncAction.Download:
                        var content = await DownloadAsync(game, step.Name, cancellationToken).ConfigureAwait(false);
                        Write(FolderFor(folders, step.Name)!, step.Name, theirs!, content, record);
                        downloaded.Add(step.Name);
                        break;

                    case SaveSyncAction.Conflict:
                        var cloudCopy = await DownloadAsync(game, step.Name, cancellationToken).ConfigureAwait(false);
                        var localCopy = await File.ReadAllBytesAsync(mine!.Path, cancellationToken).ConfigureAwait(false);

                        // Most "conflicts" on a first sync are the same save on both sides.
                        if (cloudCopy.Content.AsSpan().SequenceEqual(localCopy))
                        {
                            record.Set(step.Name, new SyncedFile(theirs!.Hash, mine.Size, mine.ModifiedUtcTicks));
                        }
                        else if (request.Conflicts == SaveConflictChoice.KeepLocal)
                        {
                            await UploadAsync(game, mine, record, cancellationToken).ConfigureAwait(false);
                            uploaded.Add(step.Name);
                        }
                        else if (request.Conflicts == SaveConflictChoice.KeepCloud)
                        {
                            Write(FolderFor(folders, step.Name)!, step.Name, theirs!, cloudCopy, record);
                            downloaded.Add(step.Name);
                        }
                        else
                        {
                            conflicts.Add(step.Name);
                        }

                        break;
                }
            }
        }
        finally
        {
            // What did transfer is recorded even if a later file failed, so it is not redone or
            // mistaken for a conflict next time.
            await record.SaveAsync(CancellationToken.None).ConfigureAwait(false);
        }

        // The saves as they now are on both sides: what a later upload from another machine, or this
        // one, would replace in the cloud.
        if (uploaded.Count > 0 || downloaded.Count > 0)
        {
            Snapshots.Take(userId, request.ClientId, request.Locations.Scope, folders, "After sync", request.SnapshotsToKeep);
        }

        return new SaveSyncResult
        {
            Enabled = true,
            Uploaded = uploaded,
            Downloaded = downloaded,
            Conflicts = conflicts,
            UnresolvedLocations = unresolved,
            SnapshotBefore = downloaded.Count > 0 ? before : null,
        };
    }

    private async Task UploadAsync(GameContext game, LocalSaveFile file, SaveSyncRecord record, CancellationToken cancellationToken)
    {
        var content = await File.ReadAllBytesAsync(file.Path, cancellationToken).ConfigureAwait(false);
        var hash = await _storage.UploadAsync(
                game.UserId, game.ClientId, file.Name, content,
                new DateTimeOffset(file.ModifiedUtcTicks, TimeSpan.Zero), game.AccessToken, cancellationToken)
            .ConfigureAwait(false);

        // The size and time from the scan, not from the bytes just read: if the game wrote the file in
        // between, the next sync sees it as changed and uploads it again, rather than losing the write.
        record.Set(file.Name, new SyncedFile(hash, file.Size, file.ModifiedUtcTicks));
    }

    private Task<CloudFileContent> DownloadAsync(GameContext game, string name, CancellationToken cancellationToken) =>
        _storage.DownloadAsync(game.UserId, game.ClientId, name, game.AccessToken, cancellationToken);

    /// <summary>
    /// Writes a downloaded save beside its target and renames it into place, with the modification
    /// time the uploader recorded, so the game sees the save's own age rather than the download's.
    /// </summary>
    private void Write(
        SaveFolder folder,
        string name,
        CloudFile theirs,
        CloudFileContent content,
        SaveSyncRecord record)
    {
        var path = PathFor(folder, name);
        Directory.CreateDirectory(Path.GetDirectoryName(path)!);

        var temporary = path + ".goggles-download";
        File.WriteAllBytes(temporary, content.Content);
        File.SetLastWriteTimeUtc(temporary, (content.LocalLastModified ?? _time.GetUtcNow()).UtcDateTime);
        File.Move(temporary, path, overwrite: true);

        // Read back: file systems round modification times, and the next comparison is against disk.
        record.Set(name, new SyncedFile(theirs.Hash, content.Content.Length, File.GetLastWriteTimeUtc(path).Ticks));
    }

    internal static IEnumerable<LocalSaveFile> Scan(SaveFolder folder)
    {
        if (!Directory.Exists(folder.Directory))
        {
            yield break;
        }

        var options = new EnumerationOptions
        {
            RecurseSubdirectories = true,

            // Hidden files can be saves; links are skipped so a sync never follows one out of the folder.
            AttributesToSkip = FileAttributes.ReparsePoint,
            IgnoreInaccessible = true,
        };

        foreach (var path in Directory.EnumerateFiles(folder.Directory, "*", options))
        {
            // Finder's folder settings, not the game's; Galaxy on another machine has no use for them.
            if (Path.GetFileName(path) == ".DS_Store")
            {
                continue;
            }

            var info = new FileInfo(path);
            var relative = Path.GetRelativePath(folder.Directory, path).Replace(Path.DirectorySeparatorChar, '/');
            yield return new LocalSaveFile($"{folder.Name}/{relative}", path, info.Length, info.LastWriteTimeUtc.Ticks);
        }
    }

    internal static SaveFolder? FolderFor(IEnumerable<SaveFolder> folders, string name) =>
        folders.FirstOrDefault(folder => name.StartsWith(folder.Name + "/", StringComparison.Ordinal));

    /// <summary>Where a cloud file goes on disk. Names are GOG's input, so one that climbs out is refused.</summary>
    internal static string PathFor(SaveFolder folder, string name)
    {
        var segments = name[(folder.Name.Length + 1)..].Split('/');
        if (segments.Any(segment => segment is "" or "." or ".."))
        {
            throw new InvalidDataException($"Cloud save name {name} does not name a file inside its folder.");
        }

        return Path.Combine([folder.Directory, .. segments]);
    }

    private sealed record GameContext(string UserId, string ClientId, string AccessToken);
}
