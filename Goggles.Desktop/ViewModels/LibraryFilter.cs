namespace Goggles.Desktop.ViewModels;

/// <summary>Which slice of the library the grid shows.</summary>
public enum LibraryFilter
{
    All,
    Installed,
    NotInstalled,

    /// <summary>
    /// Games with a build for the platform Goggles is running on. Most of a GOG library is
    /// Windows-only, and none of that can be launched until Wine orchestration exists, so this is
    /// the filter that shows what is actually playable.
    /// </summary>
    Playable,

    /// <summary>Games marked with the heart on their page. Kept locally; GOG has no such list.</summary>
    Favorites,

    /// <summary>
    /// Games hidden on GOG's website or from their page here. Only this filter shows them, so a
    /// library of bundle leftovers can be kept out of sight without being lost.
    /// </summary>
    Hidden,
}
