using Goggles.Core.Manifests;

namespace Goggles.Core.Installs;

/// <summary>
/// What changes between two builds of a game, file by file — what an update has to download, and
/// what it has to delete.
/// </summary>
/// <remarks>
/// Downloading the new build over the old one is already most of an update: the engine checks every
/// chunk already on disk and fetches only those that differ. What it cannot know is which files the
/// new build no longer has; those are <see cref="Removed"/>, and only a diff against the installed
/// build can name them.
/// </remarks>
public sealed record BuildDiff
{
    public IReadOnlyList<ResolvedFile> Added { get; init; } = [];

    public IReadOnlyList<ResolvedFile> Changed { get; init; } = [];

    public int Unchanged { get; init; }

    /// <summary>Paths, relative to the install directory, that only the old build has.</summary>
    public IReadOnlyList<string> Removed { get; init; } = [];

    /// <summary>Compressed bytes of every added or changed file — an upper bound, since a changed
    /// file usually keeps some of its chunks.</summary>
    public long DownloadSize => Added.Concat(Changed).Sum(file => file.DownloadSize);

    public static BuildDiff Compare(ResolvedBuild installed, ResolvedBuild next)
    {
        // Paths compare as the resolver de-duplicates them: case-insensitively, since Windows builds
        // are case-insensitive and macOS installs usually are too.
        // Support files are outside the install directory, so Removed (relative to it) cannot name
        // them; they are left for uninstall, which deletes the whole support directory.
        var old = installed.Files.Where(file => !file.IsSupport).ToDictionary(file => file.Path, StringComparer.OrdinalIgnoreCase);
        var added = new List<ResolvedFile>();
        var changed = new List<ResolvedFile>();
        var unchanged = 0;

        foreach (var file in next.Files.Where(file => !file.IsSupport))
        {
            if (!old.Remove(file.Path, out var previous))
            {
                added.Add(file);
            }
            else if (SameContent(previous, file))
            {
                unchanged++;
            }
            else
            {
                changed.Add(file);
            }
        }

        return new BuildDiff
        {
            Added = added,
            Changed = changed,
            Unchanged = unchanged,
            Removed = [.. old.Keys.Order(StringComparer.OrdinalIgnoreCase)],
        };
    }

    /// <summary>By whole-file hash when both builds give one, otherwise by the chunks' own hashes.</summary>
    private static bool SameContent(ResolvedFile a, ResolvedFile b) =>
        a.Sha256 is { Length: > 0 } left && b.Sha256 is { Length: > 0 } right
            ? string.Equals(left, right, StringComparison.OrdinalIgnoreCase)
            : a.Size == b.Size && a.Chunks.Select(chunk => chunk.Md5).SequenceEqual(b.Chunks.Select(chunk => chunk.Md5));
}
