namespace Goggles.Core.Api.CloudStorage.Models;

/// <summary>One file in a game's cloud storage, as the listing describes it.</summary>
public sealed record CloudFile
{
    /// <summary>Prefixed with the save location's name: <c>saves/SaveGame.dat</c>.</summary>
    public required string Name { get; init; }

    /// <summary>MD5 of the stored object, which is the <em>gzipped</em> file, so it cannot be compared
    /// with a hash of the file on disk.</summary>
    public required string Hash { get; init; }

    /// <summary>Size of the stored (gzipped) object.</summary>
    public long Bytes { get; init; }

    /// <summary>When it was uploaded — not when the file itself last changed.</summary>
    public DateTimeOffset? Uploaded { get; init; }
}

/// <summary>A file fetched from cloud storage, inflated.</summary>
public sealed record CloudFileContent
{
    public required byte[] Content { get; init; }

    /// <summary>The modification time the uploader recorded, when it recorded one.</summary>
    public DateTimeOffset? LocalLastModified { get; init; }

    /// <summary>The stored object's hash (its ETag), as the listing would show it.</summary>
    public string? Hash { get; init; }
}
