using System.Globalization;
using System.Text.RegularExpressions;

namespace Goggles.Core.Setup;

/// <summary>
/// Expands a script's placeholders — <c>{app}</c>, <c>{supportDir}</c>, <c>{userdocs}</c>, … — either
/// to paths on this machine, for the files Goggles touches, or to Windows paths, for registry and
/// INI values the game reads.
/// </summary>
/// <remarks>
/// Scripts are GOG's input. A file path may use <c>..</c> (<c>{userdocs}/../Saved Games</c> is real),
/// but must end up inside the install, the support directory or the Windows user's profile.
/// Braces that are not a placeholder are left alone: registry subkeys hold GUIDs like
/// <c>{5146ab8c…}</c>.
/// </remarks>
public sealed partial class ScriptPaths
{
    private readonly IReadOnlyDictionary<string, string> _native;
    private readonly IReadOnlyDictionary<string, string> _windows;
    private readonly string[] _allowedRoots;

    /// <param name="installPath">The install directory: <c>{app}</c>.</param>
    /// <param name="supportPath">This product's support files: <c>{supportDir}</c>, also written <c>%SUPPORT%</c>.</param>
    /// <param name="productId">The script's product: <c>{productID}</c>.</param>
    /// <param name="environment">Where the profile is, and how paths look from inside.</param>
    public ScriptPaths(string installPath, string supportPath, long productId, IWindowsEnvironment environment)
    {
        InstallPath = Path.GetFullPath(installPath);
        SupportPath = Path.GetFullPath(supportPath);
        var profile = Path.GetFullPath(environment.UserProfile);

        _native = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase)
        {
            ["{app}"] = InstallPath,
            ["{supportDir}"] = SupportPath,
            ["%SUPPORT%"] = SupportPath,
            ["{userdocs}"] = Path.Combine(profile, "Documents"),
            ["{userappdata}"] = Path.Combine(profile, "AppData", "Roaming"),
            ["{localappdata}"] = Path.Combine(profile, "AppData", "Local"),
            ["{productID}"] = productId.ToString(CultureInfo.InvariantCulture),
        };
        _windows = _native.ToDictionary(
            pair => pair.Key,
            pair => pair.Key == "{productID}" ? pair.Value : environment.ToWindowsPath(pair.Value),
            StringComparer.OrdinalIgnoreCase);
        _allowedRoots = [InstallPath, SupportPath, profile];
    }

    public string InstallPath { get; }

    public string SupportPath { get; }

    /// <summary>A value for the game to read, with every placeholder as Windows sees it.</summary>
    public string Value(string template) =>
        Placeholder().Replace(template, match => _windows.GetValueOrDefault(match.Value, match.Value));

    /// <summary>A file or folder on this machine.</summary>
    /// <param name="relativeTo">Where a path with no placeholder is taken from; null refuses one.</param>
    /// <exception cref="InvalidDataException">
    /// The path ends up outside the install, the support directory and the profile, or has no anchor.
    /// </exception>
    public string File(string template, string? relativeTo = null)
    {
        var expanded = Placeholder().Replace(template, match => _native.TryGetValue(match.Value, out var root)
            ? root
            : throw new InvalidDataException($"'{template}' uses {match.Value}, which Goggles does not know."));
        expanded = expanded.Replace('\\', '/');

        if (!Path.IsPathRooted(expanded))
        {
            expanded = relativeTo is not null
                ? Path.Combine(relativeTo, expanded)
                : throw new InvalidDataException($"'{template}' does not say where it is.");
        }

        var full = Path.TrimEndingDirectorySeparator(Path.GetFullPath(expanded));
        if (!_allowedRoots.Any(root => full == root || full.StartsWith(root + Path.DirectorySeparatorChar, StringComparison.Ordinal)))
        {
            throw new InvalidDataException($"'{template}' resolves to {full}, outside the game's folders.");
        }

        return full;
    }

    /// <summary><c>{word}</c> or <c>%word%</c>.</summary>
    [GeneratedRegex(@"\{[A-Za-z]+\}|%[A-Za-z]+%")]
    private static partial Regex Placeholder();
}
