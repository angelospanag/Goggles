using System.Text.Json;

namespace Goggles.Core.Saves;

/// <summary>
/// What one game's saves looked like at its last sync, on both sides: for each file, the cloud
/// object's hash and the local file's size and modification time. A side has changed when it no
/// longer matches.
/// </summary>
/// <remarks>
/// This record is the only way to tell. The cloud hash covers gzip output, which differs between
/// compressors, so it can never be compared with a hash of the file on disk; and the listing's
/// <c>last_modified</c> is the upload time, not the file's. Heroic keeps a single last-sync time per
/// game for the same reason.
/// </remarks>
public sealed class SaveSyncRecord
{
    /// <summary>Bumped whenever the stored shape changes, so an old file is ignored rather than misread.</summary>
    private const int FormatVersion = 1;

    private static readonly JsonSerializerOptions JsonOptions = new() { PropertyNamingPolicy = JsonNamingPolicy.CamelCase };

    private readonly Dictionary<string, SyncedFile> _files = [with(StringComparer.Ordinal)];

    private SaveSyncRecord(string? path) => Path = path;

    /// <summary>Where the record is saved; null for one held in memory only.</summary>
    public string? Path { get; }

    public IReadOnlyDictionary<string, SyncedFile> Files => _files;

    public static string DefaultRoot() => System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "saves");

    /// <summary>An empty record that is never written, for tests and one-off use.</summary>
    public static SaveSyncRecord InMemory() => new(null);

    /// <summary>
    /// What tells one <see cref="SaveLocationResolver.Scope"/> from another in a file name: a scope is
    /// a path, so it names files only through a hash of it. Empty for no scope.
    /// </summary>
    internal static string ScopeSuffix(string? scope) => scope is null
        ? ""
        : "-" + Convert.ToHexStringLower(System.Security.Cryptography.SHA256.HashData(System.Text.Encoding.UTF8.GetBytes(scope)))[..12];

    /// <summary>
    /// Reads the record for <paramref name="clientId"/> under <paramref name="root"/> — one per
    /// <paramref name="scope"/> (see <see cref="SaveLocationResolver.Scope"/>) — or starts an empty
    /// one. An unreadable file reads as empty, which costs only a conflict prompt per file: with
    /// nothing recorded, files on both sides that differ cannot be told apart from a real conflict.
    /// </summary>
    public static async Task<SaveSyncRecord> LoadAsync(
        string root,
        string userId,
        string clientId,
        string? scope = null,
        CancellationToken cancellationToken = default)
    {
        if (!IsDigits(userId) || !IsDigits(clientId))
        {
            return InMemory();
        }

        var record = new SaveSyncRecord(System.IO.Path.Combine(root, userId, clientId + ScopeSuffix(scope) + ".json"));
        if (!File.Exists(record.Path))
        {
            return record;
        }

        try
        {
            await using var stream = File.OpenRead(record.Path);
            var stored = await JsonSerializer.DeserializeAsync<Stored>(stream, JsonOptions, cancellationToken)
                .ConfigureAwait(false);
            if (stored is { Version: FormatVersion })
            {
                foreach (var (name, file) in stored.Files)
                {
                    record._files[name] = file;
                }
            }
        }
        catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
        {
        }

        return record;
    }

    public void Set(string name, SyncedFile file) => _files[name] = file;

    /// <summary>Writes the record, replacing the old file only once the new one is complete.</summary>
    public async Task SaveAsync(CancellationToken cancellationToken = default)
    {
        if (Path is null)
        {
            return;
        }

        Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
        var temporary = Path + ".tmp";
        await using (var stream = File.Create(temporary))
        {
            await JsonSerializer.SerializeAsync(
                stream, new Stored { Version = FormatVersion, Files = _files }, JsonOptions, cancellationToken)
                .ConfigureAwait(false);
        }

        File.Move(temporary, Path, overwrite: true);
    }

    private static bool IsDigits(string value) => value.Length > 0 && value.All(char.IsAsciiDigit);

    private sealed record Stored
    {
        public int Version { get; init; }

        public Dictionary<string, SyncedFile> Files { get; init; } = [];
    }
}

/// <summary>One file as it stood after a sync.</summary>
/// <param name="CloudHash">The stored object's hash.</param>
/// <param name="Size">The local file's size.</param>
/// <param name="ModifiedUtcTicks">The local file's modification time, as the file system reports it.</param>
public sealed record SyncedFile(string CloudHash, long Size, long ModifiedUtcTicks);
