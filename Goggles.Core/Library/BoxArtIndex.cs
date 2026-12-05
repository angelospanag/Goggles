using System.Collections.Concurrent;
using System.Text.Json;
using Goggles.Core.Api.Catalog;

namespace Goggles.Core.Library;

/// <summary>
/// Where each game's portrait box art lives. The owned-library endpoints only carry the wide tile
/// art, and GOG has no bulk source for covers, so each one is looked up once in the store catalogue
/// and remembered in <c>boxart.json</c> — after the first launch the grid needs no lookups at all.
/// </summary>
/// <remarks>
/// Public catalogue data, so the file is not tied to an account and survives signing out. A game the
/// catalogue has no box art for is remembered as such, so it is not asked about on every launch.
/// </remarks>
public sealed class BoxArtIndex : IDisposable
{
    private const int MaxConcurrentLookups = 6;

    private static readonly JsonSerializerOptions JsonOptions = new() { WriteIndented = false };

    private readonly CatalogClient _catalog;
    private readonly SemaphoreSlim _throttle = new(MaxConcurrentLookups);
    private readonly Lock _gate = new();
    private ConcurrentDictionary<long, string>? _entries;

    public BoxArtIndex(CatalogClient catalog, string? path = null)
    {
        _catalog = catalog;
        Path = path ?? DefaultPath();
    }

    public string Path { get; }

    public static string DefaultPath() => System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "boxart.json");

    public void Dispose() => _throttle.Dispose();

    /// <summary>Answers from the file alone: the cover if known, and whether the game was looked up at all.</summary>
    public bool TryGetKnown(long productId, out Uri? boxArt)
    {
        boxArt = null;
        if (!Load().TryGetValue(productId, out var stored))
        {
            return false;
        }

        boxArt = stored.Length > 0 ? new Uri(stored) : null;
        return true;
    }

    /// <summary>
    /// The game's portrait cover, or null when the catalogue has none. Never throws for a failed
    /// lookup — a missing cover falls back to the tile art — and does not remember a failure, so the
    /// next launch tries again.
    /// </summary>
    public async Task<Uri?> GetAsync(long productId, CancellationToken cancellationToken = default)
    {
        if (TryGetKnown(productId, out var known))
        {
            return known;
        }

        await _throttle.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            if (TryGetKnown(productId, out known))
            {
                return known;
            }

            var product = await _catalog.GetProductAsync(productId, cancellationToken: cancellationToken).ConfigureAwait(false);
            var boxArt = product?.BoxArtImage;
            Remember(productId, boxArt);
            return boxArt;
        }
        catch (Exception exception) when (exception is HttpRequestException or Api.GogApiException
                                              or TaskCanceledException && !cancellationToken.IsCancellationRequested)
        {
            return null;
        }
        finally
        {
            _throttle.Release();
        }
    }

    private void Remember(long productId, Uri? boxArt)
    {
        var entries = Load();
        entries[productId] = boxArt?.ToString() ?? string.Empty;

        lock (_gate)
        {
            try
            {
                Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
                var temporary = Path + ".tmp";
                File.WriteAllText(temporary, JsonSerializer.Serialize(entries, JsonOptions));
                File.Move(temporary, Path, overwrite: true);
            }
            catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
            {
                // Kept in memory; the next launch simply looks it up again.
            }
        }
    }

    private ConcurrentDictionary<long, string> Load()
    {
        if (_entries is { } entries)
        {
            return entries;
        }

        lock (_gate)
        {
            if (_entries is null)
            {
                try
                {
                    _entries = File.Exists(Path)
                        ? JsonSerializer.Deserialize<ConcurrentDictionary<long, string>>(File.ReadAllText(Path), JsonOptions) ?? new()
                        : new();
                }
                catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
                {
                    _entries = new();
                }
            }

            return _entries;
        }
    }
}
