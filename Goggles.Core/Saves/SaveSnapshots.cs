using System.Globalization;
using System.Security.Cryptography;
using System.Text.Json;

namespace Goggles.Core.Saves;

/// <summary>One file in a snapshot, named as in cloud storage: <c>{location name}/{relative path}</c>.</summary>
public sealed record SnapshotFile(string Name, long Size, string Sha256, long ModifiedUtcTicks);

/// <summary>A game's local saves as they were at one moment.</summary>
public sealed record SaveSnapshot
{
    /// <summary>Sortable and unique per game: <c>20261212-093518-007</c>.</summary>
    public required string Id { get; init; }

    public required DateTimeOffset TakenAt { get; init; }

    /// <summary>Why it was taken, in words for the restore list: "Before sync", "After sync", ….</summary>
    public required string Reason { get; init; }

    public IReadOnlyList<SnapshotFile> Files { get; init; } = [];

    public long Size => Files.Sum(file => file.Size);
}

/// <summary>
/// Keeps copies of a game's local saves so a sync — or a game — that ruins one can be undone. Taken
/// around every sync that changes anything, and before a restore, and pruned to the newest few.
/// </summary>
/// <remarks>
/// <para>
/// File contents are stored once each, by SHA-256, and a snapshot is a small JSON list of what was
/// where; a snapshot identical to the latest is not taken at all. So snapshotting on every sync costs
/// next to nothing for a game whose saves did not change, which is what makes doing it every time
/// affordable.
/// </para>
/// <para>
/// The cloud's previous version of a file needs no copy of its own: whatever this machine uploaded
/// was in the snapshot taken after that sync, and whatever it downloaded was in the snapshot taken
/// after that one. Saves another machine uploaded and this one never downloaded are not covered.
/// </para>
/// <para>
/// Restoring never deletes: files the snapshot does not have are left where they are, as a sync
/// leaves them. The next sync then sees the restored files as changed here and uploads them — or
/// asks, if the cloud changed too.
/// </para>
/// </remarks>
public sealed class SaveSnapshots
{
    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        WriteIndented = true,
    };

    private readonly string _root;
    private readonly TimeProvider _time;

    /// <param name="root">Usually <see cref="SaveSyncRecord.DefaultRoot"/>; snapshots go under
    /// <c>{userId}/snapshots/</c> there.</param>
    public SaveSnapshots(string root, TimeProvider? time = null)
    {
        _root = root;
        _time = time ?? TimeProvider.System;
    }

    /// <summary>
    /// Where one game's snapshots live: per user, per Galaxy client, and per <paramref name="scope"/>
    /// (the Wine prefix a Windows build's saves are in), since two bottles hold two sets of saves.
    /// </summary>
    public string DirectoryFor(string userId, string clientId, string? scope)
    {
        if (!IsDigits(userId) || !IsDigits(clientId))
        {
            throw new ArgumentException("User and client ids are numbers.");
        }

        return Path.Combine(_root, userId, "snapshots", clientId + SaveSyncRecord.ScopeSuffix(scope));
    }

    /// <summary>Snapshots of this game, newest first. Unreadable ones are skipped.</summary>
    public IReadOnlyList<SaveSnapshot> List(string userId, string clientId, string? scope)
    {
        var directory = DirectoryFor(userId, clientId, scope);
        if (!Directory.Exists(directory))
        {
            return [];
        }

        var snapshots = new List<SaveSnapshot>();
        foreach (var path in Directory.EnumerateFiles(directory, "*.json"))
        {
            try
            {
                if (JsonSerializer.Deserialize<SaveSnapshot>(File.ReadAllText(path), JsonOptions) is { } snapshot)
                {
                    snapshots.Add(snapshot);
                }
            }
            catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
            {
            }
        }

        return [.. snapshots.OrderByDescending(snapshot => snapshot.Id, StringComparer.Ordinal)];
    }

    /// <summary>
    /// Copies what is in <paramref name="folders"/> now, then keeps only the newest
    /// <paramref name="keep"/>. Null when there was nothing to keep, or nothing that differs from the
    /// latest snapshot.
    /// </summary>
    public SaveSnapshot? Take(
        string userId,
        string clientId,
        string? scope,
        IEnumerable<SaveFolder> folders,
        string reason,
        int keep)
    {
        var directory = DirectoryFor(userId, clientId, scope);
        var objects = Path.Combine(directory, "objects");
        var files = new List<SnapshotFile>();

        foreach (var local in folders.SelectMany(SaveSyncService.Scan).OrderBy(file => file.Name, StringComparer.Ordinal))
        {
            byte[] content;
            try
            {
                content = File.ReadAllBytes(local.Path);
            }
            catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
            {
                // A file the game holds open is skipped rather than failing the sync it protects.
                continue;
            }

            var hash = Convert.ToHexStringLower(SHA256.HashData(content));
            var stored = Path.Combine(objects, hash);
            if (!File.Exists(stored))
            {
                Directory.CreateDirectory(objects);
                File.WriteAllBytes(stored + ".tmp", content);
                File.Move(stored + ".tmp", stored, overwrite: true);
            }

            files.Add(new SnapshotFile(local.Name, content.Length, hash, local.ModifiedUtcTicks));
        }

        if (files.Count == 0 || List(userId, clientId, scope).FirstOrDefault() is { } latest && SameFiles(latest.Files, files))
        {
            return null;
        }

        var now = _time.GetUtcNow();
        var snapshot = new SaveSnapshot
        {
            Id = UniqueId(directory, now),
            TakenAt = now,
            Reason = reason,
            Files = files,
        };

        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, snapshot.Id + ".json");
        File.WriteAllText(path + ".tmp", JsonSerializer.Serialize(snapshot, JsonOptions));
        File.Move(path + ".tmp", path, overwrite: true);

        Prune(userId, clientId, scope, keep);
        return snapshot;
    }

    /// <summary>
    /// Puts the files of snapshot <paramref name="id"/> back into <paramref name="folders"/>, with
    /// their original modification times. What is there now is snapshotted first, so a restore can be
    /// undone too. Returns the number of files written.
    /// </summary>
    public int Restore(
        string userId,
        string clientId,
        string? scope,
        string id,
        IReadOnlyList<SaveFolder> folders,
        int keep)
    {
        var snapshot = List(userId, clientId, scope).FirstOrDefault(candidate => candidate.Id == id)
                       ?? throw new InvalidOperationException($"There is no save snapshot {id}.");
        var objects = Path.Combine(DirectoryFor(userId, clientId, scope), "objects");

        // Before writing anything: a missing piece fails the restore while nothing has changed yet.
        var plan = new List<(SnapshotFile File, string Target, string Source)>();
        foreach (var file in snapshot.Files)
        {
            if (SaveSyncService.FolderFor(folders, file.Name) is not { } folder)
            {
                continue;
            }

            var source = Path.Combine(objects, file.Sha256);
            if (!File.Exists(source))
            {
                throw new InvalidDataException($"The snapshot's copy of {file.Name} is missing.");
            }

            plan.Add((file, SaveSyncService.PathFor(folder, file.Name), source));
        }

        Take(userId, clientId, scope, folders, "Before restore", keep + 1);

        foreach (var (file, target, source) in plan)
        {
            Directory.CreateDirectory(Path.GetDirectoryName(target)!);
            var temporary = target + ".goggles-restore";
            File.Copy(source, temporary, overwrite: true);
            File.SetLastWriteTimeUtc(temporary, new DateTime(file.ModifiedUtcTicks, DateTimeKind.Utc));
            File.Move(temporary, target, overwrite: true);
        }

        return plan.Count;
    }

    /// <summary>Keeps the newest <paramref name="keep"/> snapshots and the contents they use.</summary>
    public void Prune(string userId, string clientId, string? scope, int keep)
    {
        var directory = DirectoryFor(userId, clientId, scope);
        var snapshots = List(userId, clientId, scope);
        foreach (var old in snapshots.Skip(Math.Max(keep, 1)))
        {
            File.Delete(Path.Combine(directory, old.Id + ".json"));
        }

        var objects = Path.Combine(directory, "objects");
        if (!Directory.Exists(objects))
        {
            return;
        }

        var used = snapshots.Take(Math.Max(keep, 1))
            .SelectMany(snapshot => snapshot.Files)
            .Select(file => file.Sha256)
            .ToHashSet(StringComparer.Ordinal);
        foreach (var path in Directory.EnumerateFiles(objects))
        {
            if (!used.Contains(Path.GetFileName(path)))
            {
                File.Delete(path);
            }
        }
    }

    private static bool SameFiles(IReadOnlyList<SnapshotFile> a, IReadOnlyList<SnapshotFile> b) =>
        a.Count == b.Count && a.Zip(b).All(pair => pair.First.Name == pair.Second.Name && pair.First.Sha256 == pair.Second.Sha256);

    /// <summary>Time-ordered, with a counter for two snapshots in the same millisecond.</summary>
    private static string UniqueId(string directory, DateTimeOffset now)
    {
        var id = now.UtcDateTime.ToString("yyyyMMdd-HHmmss-fff", CultureInfo.InvariantCulture);
        var candidate = id;
        for (var n = 2; File.Exists(Path.Combine(directory, candidate + ".json")); n++)
        {
            candidate = $"{id}-{n}";
        }

        return candidate;
    }

    private static bool IsDigits(string value) => value.Length > 0 && value.All(char.IsAsciiDigit);
}
