using System.Text.Json;

namespace Goggles.Core.Setup;

/// <summary>
/// Which builds' scripts have been applied, per game and per Windows environment:
/// <c>&lt;app data&gt;/Goggles/setup/{productId}.json</c>.
/// </summary>
/// <remarks>
/// Kept per environment because each bottle or prefix has its own registry: moving a game to another
/// bottle has to apply its script there too. A corrupt or missing file only means setup runs again.
/// </remarks>
public sealed class SetupRecord
{
    private static readonly JsonSerializerOptions JsonOptions = new() { PropertyNamingPolicy = JsonNamingPolicy.CamelCase };

    private readonly Lock _gate = new();

    public SetupRecord(string? directory = null) => Directory = directory ?? DefaultDirectory();

    public string Directory { get; }

    public static string DefaultDirectory() => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "setup");

    /// <summary>The last setup in <paramref name="environmentId"/>, or null if there has been none.</summary>
    public SetupState? Read(long productId, string environmentId)
    {
        lock (_gate)
        {
            return Load(productId).GetValueOrDefault(environmentId);
        }
    }

    public void Write(long productId, string environmentId, SetupState state)
    {
        lock (_gate)
        {
            var states = Load(productId);
            states[environmentId] = state;
            System.IO.Directory.CreateDirectory(Directory);
            var path = PathFor(productId);
            File.WriteAllText(path + ".tmp", JsonSerializer.Serialize(states, JsonOptions));
            File.Move(path + ".tmp", path, overwrite: true);
        }
    }

    /// <summary>Forgets the game everywhere, for uninstall.</summary>
    public void Forget(long productId)
    {
        lock (_gate)
        {
            File.Delete(PathFor(productId));
        }
    }

    private Dictionary<string, SetupState> Load(long productId)
    {
        try
        {
            var path = PathFor(productId);
            return File.Exists(path)
                ? JsonSerializer.Deserialize<Dictionary<string, SetupState>>(File.ReadAllText(path), JsonOptions) ?? []
                : [];
        }
        catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
        {
            return [];
        }
    }

    private string PathFor(long productId) => Path.Combine(Directory, $"{productId}.json");
}

/// <summary>One environment's last setup of a game.</summary>
public sealed record SetupState
{
    /// <summary>
    /// The build whose script was applied in full; null when steps failed, so the next setup retries.
    /// </summary>
    public string? BuildId { get; init; }

    public required string Language { get; init; }

    /// <summary><c>{productId}:{entry name}</c> of every <see cref="ScriptConditions.OnlyOnce"/> entry done.</summary>
    public IReadOnlyList<string> DoneOnce { get; init; } = [];
}
