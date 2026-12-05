namespace Goggles.Core.Installs;

/// <summary>
/// The part of an update the download engine cannot do: deleting what the new build no longer has.
/// </summary>
/// <remarks>
/// The paths come from GOG's manifests, so each one is checked as <see cref="GameUninstaller"/> checks
/// an install: it must resolve strictly inside the install directory, and it is never followed
/// through a link. A file that is not there is fine — it may never have finished downloading.
/// </remarks>
public static class GameUpdater
{
    /// <summary>Deletes <paramref name="relativePaths"/> under <paramref name="installDirectory"/>,
    /// then any folders that leaves empty. Returns how many files were deleted.</summary>
    public static int RemoveFiles(string installDirectory, IEnumerable<string> relativePaths)
    {
        var root = Path.TrimEndingDirectorySeparator(Path.GetFullPath(installDirectory));
        var deleted = 0;
        var folders = new HashSet<string>(StringComparer.Ordinal);

        foreach (var relative in relativePaths)
        {
            var path = Path.GetFullPath(Path.Combine(root, relative));
            if (!path.StartsWith(root + Path.DirectorySeparatorChar, StringComparison.Ordinal))
            {
                throw new InvalidOperationException($"Refusing to delete {relative}: it is outside {root}.");
            }

            if (IsUnderLink(root, path))
            {
                continue;
            }

            var info = new FileInfo(path);
            if (info.Exists)
            {
                info.Delete();
                deleted++;
                folders.Add(Path.GetDirectoryName(path)!);
            }
        }

        // Deepest first, stopping at the install directory itself, which is never removed here.
        foreach (var folder in folders.OrderByDescending(folder => folder.Length))
        {
            for (var current = folder;
                 current.Length > root.Length && Directory.Exists(current) && !Directory.EnumerateFileSystemEntries(current).Any();
                 current = Path.GetDirectoryName(current)!)
            {
                Directory.Delete(current);
            }
        }

        return deleted;
    }

    /// <summary>Whether the file, or any folder between it and the root, is a link — which could
    /// point anywhere, so nothing behind one is deleted.</summary>
    private static bool IsUnderLink(string root, string path)
    {
        for (var current = path; current.Length > root.Length; current = Path.GetDirectoryName(current)!)
        {
            var info = new FileInfo(current);
            if ((info.Exists || Directory.Exists(current)) && info.LinkTarget is not null)
            {
                return true;
            }
        }

        return false;
    }
}
