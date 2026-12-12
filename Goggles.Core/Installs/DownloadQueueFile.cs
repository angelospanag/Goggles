using System.Text.Json;

namespace Goggles.Core.Installs;

/// <summary>A download waiting, paused or running, as it is kept across restarts.</summary>
public sealed record QueuedDownload
{
    public required long ProductId { get; init; }

    public required string Title { get; init; }

    /// <summary><c>windows</c>, <c>osx</c> or <c>linux</c>: which platform's build.</summary>
    public required string Os { get; init; }

    /// <summary>The exact build, so resuming after a restart fetches what was started, not whatever
    /// GOG has published since.</summary>
    public required string BuildId { get; init; }

    public required string InstallPath { get; init; }

    /// <summary>For an update: files the new build no longer has, deleted once it is complete.</summary>
    public IReadOnlyList<string> RemoveAfter { get; init; } = [];

    /// <summary>Paused by the user, rather than waiting its turn.</summary>
    public bool IsPaused { get; init; }
}

/// <summary>
/// The download queue in order, as <c>downloads.json</c> in the app data folder. The files on disk
/// need no record of their own — the engine resumes by re-hashing what is there — so this only
/// remembers what to download, where, and in which order.
/// </summary>
public sealed class DownloadQueueFile
{
    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        WriteIndented = true,
    };

    private readonly Lock _gate = new();

    public DownloadQueueFile(string? path = null) => Path = path ?? DefaultPath();

    public string Path { get; }

    public static string DefaultPath() => System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "downloads.json");

    /// <summary>The queue, first to download first. Empty when there is none or it cannot be read.</summary>
    public IReadOnlyList<QueuedDownload> Load()
    {
        lock (_gate)
        {
            try
            {
                return File.Exists(Path)
                    ? JsonSerializer.Deserialize<List<QueuedDownload>>(File.ReadAllText(Path), JsonOptions) ?? []
                    : [];
            }
            catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
            {
                return [];
            }
        }
    }

    /// <summary>Replaces the stored queue. A queue that cannot be written still runs; it just will
    /// not come back after a restart.</summary>
    public void Save(IEnumerable<QueuedDownload> queue)
    {
        lock (_gate)
        {
            try
            {
                Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
                var temporary = Path + ".tmp";
                File.WriteAllText(temporary, JsonSerializer.Serialize(queue.ToList(), JsonOptions));
                File.Move(temporary, Path, overwrite: true);
            }
            catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
            {
            }
        }
    }
}
