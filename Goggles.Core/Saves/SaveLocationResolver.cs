using Goggles.Core.Api.RemoteConfig.Models;

namespace Goggles.Core.Saves;

/// <summary>A save location resolved to a folder on this machine.</summary>
public sealed record SaveFolder(string Name, string Directory);

/// <summary>
/// Turns remote-config's save templates (<c>&lt;?APPLICATION_SUPPORT?&gt;/…</c>) into folders. One
/// instance per game and platform, since <c>&lt;?INSTALL?&gt;</c> is the game's own directory and a
/// Windows build under Wine keeps its saves inside the prefix rather than in the user's home.
/// </summary>
/// <remarks>
/// Only <c>&lt;?APPLICATION_SUPPORT?&gt;</c> and <c>&lt;?APPLICATION_DATA_LOCAL_LOW?&gt;</c> have been
/// seen in a live response; the rest are the names Heroic's gogdl resolves.
/// </remarks>
public sealed class SaveLocationResolver
{
    private readonly IReadOnlyDictionary<string, string> _roots;

    private SaveLocationResolver(IReadOnlyDictionary<string, string> roots, string? scope = null)
    {
        _roots = roots;
        Scope = scope;
    }

    /// <summary>
    /// Which copy of the game's saves this resolves to, when there can be more than one: the Windows
    /// profile, since each Wine prefix or CrossOver bottle holds its own. Null for a native build.
    /// The sync record is kept per scope, so moving a game between bottles cannot make one bottle's
    /// untouched saves look newer than the cloud's.
    /// </summary>
    public string? Scope { get; }

    /// <summary>
    /// The resolver for a build of <paramref name="os"/> started the way Goggles starts it: through
    /// <paramref name="runner"/>, whose prefix holds a Windows build's saves, or natively. Null when
    /// that cannot be mapped — a Windows build with no runner off Windows, or a runner whose prefix
    /// is not known.
    /// </summary>
    public static SaveLocationResolver? ForBuild(string os, string installPath, Launching.WindowsRunner? runner) =>
        runner is null
            ? ForNativeBuild(os, installPath)
            : os == "windows" && runner.UserProfile is { } profile ? ForWindows(installPath, profile) : null;

    /// <summary>The resolver for a build of <paramref name="os"/> running natively here, or null.</summary>
    public static SaveLocationResolver? ForNativeBuild(string os, string installPath) => os switch
    {
        "osx" when OperatingSystem.IsMacOS() => ForMac(installPath),
        "linux" when OperatingSystem.IsLinux() => ForLinux(installPath),
        "windows" when OperatingSystem.IsWindows() => ForWindows(
            installPath, Environment.GetFolderPath(Environment.SpecialFolder.UserProfile)),
        _ => null,
    };

    /// <summary>A native macOS build.</summary>
    public static SaveLocationResolver ForMac(string installPath, string? home = null)
    {
        home ??= Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        return new SaveLocationResolver(new Dictionary<string, string>
        {
            ["INSTALL"] = installPath,
            ["APPLICATION_SUPPORT"] = Path.Combine(home, "Library", "Application Support"),
            ["DOCUMENTS"] = Path.Combine(home, "Documents"),
        });
    }

    /// <summary>
    /// A Windows build, given the Windows user's profile folder: <c>C:\Users\name</c> natively, or
    /// <c>drive_c/users/name</c> inside a Wine prefix or CrossOver bottle.
    /// </summary>
    public static SaveLocationResolver ForWindows(string installPath, string userProfile)
    {
        var appData = Path.Combine(userProfile, "AppData");
        return new SaveLocationResolver(new Dictionary<string, string>
        {
            ["INSTALL"] = installPath,
            ["APPLICATION_DATA_ROAMING"] = Path.Combine(appData, "Roaming"),
            ["APPLICATION_DATA_LOCAL"] = Path.Combine(appData, "Local"),
            ["APPLICATION_DATA_LOCAL_LOW"] = Path.Combine(appData, "LocalLow"),
            ["DOCUMENTS"] = Path.Combine(userProfile, "Documents"),
            ["SAVED_GAMES"] = Path.Combine(userProfile, "Saved Games"),
        }, scope: userProfile);
    }

    /// <summary>A native Linux build. No Linux template has been seen, so only the install directory resolves.</summary>
    public static SaveLocationResolver ForLinux(string installPath) =>
        new(new Dictionary<string, string> { ["INSTALL"] = installPath });

    /// <summary>
    /// The folder <paramref name="location"/> names, or null when its template starts with a
    /// placeholder this platform does not know, or would climb out of it with <c>..</c> —
    /// the template is GOG's input, so it is not trusted to stay where it says.
    /// </summary>
    public SaveFolder? Resolve(CloudSaveLocation location)
    {
        var template = location.Template;
        var end = template.IndexOf("?>", StringComparison.Ordinal);
        if (!template.StartsWith("<?", StringComparison.Ordinal) || end < 0 ||
            !_roots.TryGetValue(template[2..end], out var root))
        {
            return null;
        }

        var segments = template[(end + 2)..].Split(['/', '\\'], StringSplitOptions.RemoveEmptyEntries);
        if (segments.Any(segment => segment is "." or ".."))
        {
            return null;
        }

        return new SaveFolder(location.Name, Path.Combine([root, .. segments]));
    }
}
