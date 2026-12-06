using System.Globalization;
using System.Text.Json;

namespace Goggles.Core.Setup;

/// <summary>
/// A parsed <c>goggame-{productId}.script</c>: what Galaxy does to a Windows build after copying its
/// files — registry keys, INI settings, support files, helper programs.
/// </summary>
/// <remarks>
/// Undocumented. The shapes come from a survey of real scripts on 2026-12-06. GOG is inconsistent about
/// case (<c>ValueData</c>, <c>String</c>, <c>DWORD</c>) and about where <c>conditions</c> are a list or
/// an empty string, so parsing is lenient about both. An action Goggles does not know parses as
/// <see cref="UnknownOperation"/> rather than failing the script.
/// </remarks>
public sealed record GameScript
{
    public required long ProductId { get; init; }

    public IReadOnlyList<ScriptEntry> Entries { get; init; } = [];

    /// <exception cref="InvalidDataException">The JSON is not a script.</exception>
    public static GameScript Parse(string json)
    {
        try
        {
            using var document = JsonDocument.Parse(json);
            var root = document.RootElement;

            if (Property(root, "productId") is not { } productIdElement ||
                !long.TryParse(Text(productIdElement), CultureInfo.InvariantCulture, out var productId))
            {
                throw new InvalidDataException("The script has no productId.");
            }

            var entries = Property(root, "actions") is { ValueKind: JsonValueKind.Array } actions
                ? actions.EnumerateArray().Select(ParseEntry).ToList()
                : [];

            return new GameScript { ProductId = productId, Entries = entries };
        }
        catch (JsonException exception)
        {
            throw new InvalidDataException($"Could not read the script: {exception.Message}", exception);
        }
    }

    private static ScriptEntry ParseEntry(JsonElement entry, int index) => new()
    {
        Name = Property(entry, "name") is { } name ? Text(name) : $"#{index}",
        Languages = Strings(Property(entry, "languages")),
        OsBitness = Strings(Property(entry, "osBitness")),
        Install = Property(entry, "install") is { ValueKind: JsonValueKind.Object } install ? ParseOperation(install) : null,
        Uninstall = Property(entry, "uninstall") is { ValueKind: JsonValueKind.Object } uninstall ? ParseOperation(uninstall) : null,
    };

    private static ScriptOperation ParseOperation(JsonElement step)
    {
        var action = Property(step, "action") is { } actionElement ? Text(actionElement) : "";
        var arguments = Property(step, "arguments") is { ValueKind: JsonValueKind.Object } found ? found : default;

        string? Arg(string name) => arguments.ValueKind == JsonValueKind.Object && Property(arguments, name) is { } value
            ? Text(value)
            : null;
        string Required(string name) => Arg(name) is { Length: > 0 } value
            ? value
            : throw new InvalidDataException($"'{action}' has no {name}.");
        bool Flag(string name) => bool.TryParse(Arg(name), out var value) && value;

        var conditions = Conditions(arguments.ValueKind == JsonValueKind.Object ? Property(arguments, "conditions") : null);

        // One malformed entry is skipped and reported, not allowed to sink the rest of the script.
        try
        {
            return Known() with { Conditions = conditions };
        }
        catch (InvalidDataException exception)
        {
            return new UnknownOperation { Action = $"{action} ({exception.Message})", Conditions = conditions };
        }

        ScriptOperation Known() => action.ToLowerInvariant() switch
        {
            "setregistry" => new SetRegistry
            {
                Root = Root(Required("root")),
                Subkey = Required("subkey"),
                ValueName = Arg("valueName"),
                Type = Arg("valueType") is { } type ? ValueType(type) : null,
                Data = Arg("valueData"),
                DeleteSubkeys = Flag("deleteSubkeys"),
            },
            "delregistry" => new DeleteRegistry { Root = Root(Required("root")), Subkey = Required("subkey") },
            "setini" => new SetIni
            {
                File = Required("filename"),
                Section = Required("section"),
                Key = Required("keyName"),
                Value = Arg("keyValue") ?? "",
                Utf8 = Flag("utf8"),
            },
            "supportdata" => new SupportData
            {
                Source = Arg("source") is { Length: > 0 } source ? source : null,
                Target = Required("target"),
                IsFolder = !string.Equals(Arg("type"), "file", StringComparison.OrdinalIgnoreCase),
                Overwrite = Flag("overwrite"),
            },
            "deletedata" => new DeleteData
            {
                Target = Required("target"),
                IsFolder = string.Equals(Arg("type"), "folder", StringComparison.OrdinalIgnoreCase),
            },
            "savepath" => new SavePath { Path = Required("savePath") },
            "execute" => new Execute
            {
                Executable = Required("executable"),
                Arguments = Arg("argument") is { Length: > 0 } argument ? argument : null,
                WorkingDirectory = Arg("workingDir") is { Length: > 0 } directory ? directory : null,
                RunAsAdmin = Flag("runAsAdmin"),
            },
            "installsdb" => new InstallSdb { File = Required("sdbFile") },
            _ => new UnknownOperation { Action = action },
        };
    }

    private static RegistryRoot Root(string value) => value.ToUpperInvariant() switch
    {
        "HKLM" or "HKEY_LOCAL_MACHINE" => RegistryRoot.LocalMachine,
        "HKCU" or "HKEY_CURRENT_USER" => RegistryRoot.CurrentUser,
        _ => throw new InvalidDataException($"Unknown registry root '{value}'."),
    };

    private static RegistryValueType ValueType(string value) => value.ToLowerInvariant() switch
    {
        "string" => RegistryValueType.String,
        "dword" => RegistryValueType.DWord,
        "binary" => RegistryValueType.Binary,
        _ => throw new InvalidDataException($"Unknown registry value type '{value}'."),
    };

    /// <summary><c>["onlyOnce"]</c>, or <c>""</c> for none — both have been seen.</summary>
    private static ScriptConditions Conditions(JsonElement? element)
    {
        var conditions = ScriptConditions.None;
        foreach (var name in Strings(element))
        {
            conditions |= name.ToLowerInvariant() switch
            {
                "onlyonce" => ScriptConditions.OnlyOnce,
                "onlanguagechange" => ScriptConditions.OnLanguageChange,
                "onversionchange" => ScriptConditions.OnVersionChange,
                _ => ScriptConditions.None,
            };
        }

        return conditions;
    }

    private static IReadOnlyList<string> Strings(JsonElement? element) =>
        element is { ValueKind: JsonValueKind.Array } array
            ? array.EnumerateArray().Select(Text).Where(text => text.Length > 0).ToList()
            : [];

    /// <summary>Case-insensitive, since GOG has written both <c>valueData</c> and <c>ValueData</c>.</summary>
    private static JsonElement? Property(JsonElement element, string name)
    {
        foreach (var property in element.EnumerateObject())
        {
            if (string.Equals(property.Name, name, StringComparison.OrdinalIgnoreCase))
            {
                return property.Value;
            }
        }

        return null;
    }

    private static string Text(JsonElement element) => element.ValueKind switch
    {
        JsonValueKind.String => element.GetString() ?? "",
        JsonValueKind.Null or JsonValueKind.Undefined => "",
        _ => element.GetRawText(),
    };
}

/// <summary>One named step of a script, with what to do on install and on uninstall.</summary>
public sealed record ScriptEntry
{
    public required string Name { get; init; }

    /// <summary>Language tags (<c>en-US</c>, <c>en</c>) or <c>*</c>; empty means every language.</summary>
    public IReadOnlyList<string> Languages { get; init; } = [];

    /// <summary><c>64</c> or <c>32</c>; empty means either.</summary>
    public IReadOnlyList<string> OsBitness { get; init; } = [];

    public ScriptOperation? Install { get; init; }

    public ScriptOperation? Uninstall { get; init; }

    /// <summary>Whether the entry is meant for this install's language and Windows bitness.</summary>
    public bool AppliesTo(string language, bool is64Bit) =>
        (Languages.Count == 0 || Languages.Any(tag => tag == "*" || SameLanguage(tag, language))) &&
        (OsBitness.Count == 0 || OsBitness.Contains(is64Bit ? "64" : "32"));

    /// <summary>Scripts tag languages <c>en-US</c> or plain <c>en</c>, depending on their age.</summary>
    private static bool SameLanguage(string tag, string language) =>
        string.Equals(tag, language, StringComparison.OrdinalIgnoreCase) ||
        string.Equals(tag.Split('-')[0], language.Split('-')[0], StringComparison.OrdinalIgnoreCase);
}

/// <summary>When an entry runs again after the first install.</summary>
[Flags]
public enum ScriptConditions
{
    /// <summary>Every time setup runs: install, update, language change, another bottle.</summary>
    None = 0,

    /// <summary>Only the first time in a given Windows environment.</summary>
    OnlyOnce = 1,

    /// <summary>First time, and when the install's language changes.</summary>
    OnLanguageChange = 2,

    /// <summary>First time, and when the installed build changes.</summary>
    OnVersionChange = 4,
}

public enum RegistryRoot
{
    LocalMachine,
    CurrentUser,
}

public enum RegistryValueType
{
    String,
    DWord,
    Binary,
}

/// <summary>An install or uninstall step. Paths and values may hold placeholders — see <see cref="ScriptPaths"/>.</summary>
public abstract record ScriptOperation
{
    public ScriptConditions Conditions { get; init; }
}

/// <summary>
/// <c>setRegistry</c>: sets a value, or with no <see cref="ValueName"/> creates the key. An empty
/// name is the key's default value.
/// </summary>
public sealed record SetRegistry : ScriptOperation
{
    public required RegistryRoot Root { get; init; }

    /// <summary>Separated by <c>\</c> or <c>/</c>; GOG uses both.</summary>
    public required string Subkey { get; init; }

    public string? ValueName { get; init; }

    public RegistryValueType? Type { get; init; }

    /// <summary>
    /// The value as text: a string, a dword (decimal, or hex after <c>$</c>), or base64 binary —
    /// see <see cref="RegistryFile"/>.
    /// </summary>
    public string? Data { get; init; }

    /// <summary>Delete the key, subkeys included, before setting anything.</summary>
    public bool DeleteSubkeys { get; init; }
}

/// <summary><c>delRegistry</c>: deletes a key and its subkeys.</summary>
public sealed record DeleteRegistry : ScriptOperation
{
    public required RegistryRoot Root { get; init; }

    public required string Subkey { get; init; }
}

/// <summary><c>setIni</c>: sets one key in an INI file, creating the file or section if needed.</summary>
public sealed record SetIni : ScriptOperation
{
    public required string File { get; init; }

    public required string Section { get; init; }

    public required string Key { get; init; }

    public required string Value { get; init; }

    /// <summary>Write UTF-8 rather than the ANSI code page.</summary>
    public bool Utf8 { get; init; }
}

/// <summary>
/// <c>supportData</c>: copies a file or folder (usually from <c>{supportDir}</c>) to
/// <see cref="Target"/>, or with no source just creates the target folder.
/// </summary>
public sealed record SupportData : ScriptOperation
{
    public string? Source { get; init; }

    public required string Target { get; init; }

    public bool IsFolder { get; init; }

    /// <summary>Replace files already there; otherwise they are kept.</summary>
    public bool Overwrite { get; init; }
}

/// <summary><c>deleteData</c>: deletes a file or folder.</summary>
public sealed record DeleteData : ScriptOperation
{
    public required string Target { get; init; }

    public bool IsFolder { get; init; }
}

/// <summary><c>savePath</c>: where the game keeps its saves. Informational; nothing is installed.</summary>
public sealed record SavePath : ScriptOperation
{
    public required string Path { get; init; }
}

/// <summary>
/// <c>execute</c>: runs a program and waits for it. A bare name is looked up in <c>{supportDir}</c>,
/// then in <c>{app}</c> — the <c>galaxy_*.exe</c> helpers are support files, <c>directplay.cmd</c> is not.
/// </summary>
public sealed record Execute : ScriptOperation
{
    public required string Executable { get; init; }

    /// <summary>A Windows command line.</summary>
    public string? Arguments { get; init; }

    public string? WorkingDirectory { get; init; }

    public bool RunAsAdmin { get; init; }
}

/// <summary><c>installSDB</c>: installs a Windows application-compatibility database.</summary>
public sealed record InstallSdb : ScriptOperation
{
    public required string File { get; init; }
}

/// <summary>An action Goggles does not know; skipped and reported.</summary>
public sealed record UnknownOperation : ScriptOperation
{
    public required string Action { get; init; }
}
