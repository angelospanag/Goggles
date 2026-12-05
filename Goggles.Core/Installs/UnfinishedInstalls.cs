using System.Text.Json;

namespace Goggles.Core.Installs;

/// <summary>
/// Installs and updates that started and have not completed, kept in Goggles' own data folder.
/// </summary>
/// <remarks>
/// <para>
/// A game counts as installed when GOG's <c>goggame-{productId}.info</c> marker is in its folder,
/// but the download engine sizes every file before fetching anything, and that small marker arrives
/// early — so an interrupted download used to read as installed, and Play started a game full of
/// zeros (Baldur's Gate II, an 18 MB executable of nothing). A marker written into the install would
/// fix that, and was rejected so installs stay exactly as GOG produces them; this record lives
/// beside the other app data instead.
/// </para>
/// <para>
/// Marked before the first byte is written and cleared only after the download — and, for an
/// update, the removal of old files — has completed, so a crash or quit at any point leaves it
/// marked. Installs made before this record existed are not covered.
/// </para>
/// </remarks>
public sealed class UnfinishedInstalls
{
    private static readonly JsonSerializerOptions JsonOptions = new() { PropertyNamingPolicy = JsonNamingPolicy.CamelCase };

    private readonly Lock _gate = new();

    public UnfinishedInstalls(string? path = null) => Path = path ?? DefaultPath();

    public string Path { get; }

    public static string DefaultPath() => System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "unfinished-installs.json");

    public void Mark(long productId, string installPath) =>
        Update(installs => installs[productId] = Normalise(installPath));

    public void Clear(long productId) => Update(installs => installs.Remove(productId));

    /// <summary>Whether the install of <paramref name="productId"/> at <paramref name="installPath"/>
    /// was started and never completed.</summary>
    public bool Contains(long productId, string installPath)
    {
        lock (_gate)
        {
            return Load().TryGetValue(productId, out var path) && path == Normalise(installPath);
        }
    }

    private void Update(Action<Dictionary<long, string>> change)
    {
        lock (_gate)
        {
            var installs = Load();
            change(installs);
            Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
            var temporary = Path + ".tmp";
            File.WriteAllText(temporary, JsonSerializer.Serialize(installs, JsonOptions));
            File.Move(temporary, Path, overwrite: true);
        }
    }

    private Dictionary<long, string> Load()
    {
        try
        {
            return File.Exists(Path)
                ? JsonSerializer.Deserialize<Dictionary<long, string>>(File.ReadAllText(Path), JsonOptions) ?? []
                : [];
        }
        catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
        {
            return [];
        }
    }

    private static string Normalise(string path) => System.IO.Path.TrimEndingDirectorySeparator(System.IO.Path.GetFullPath(path));
}
