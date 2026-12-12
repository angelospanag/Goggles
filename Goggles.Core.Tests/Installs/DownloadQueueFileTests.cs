using Goggles.Core.Installs;

namespace Goggles.Core.Tests.Installs;

public sealed class DownloadQueueFileTests : IDisposable
{
    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-queue-").FullName;

    public void Dispose() => Directory.Delete(_directory, recursive: true);

    private string FilePath => Path.Combine(_directory, "nested", "downloads.json");

    private static QueuedDownload Entry(long productId, bool paused = false) => new()
    {
        ProductId = productId,
        Title = $"Game {productId}",
        Os = "osx",
        BuildId = $"build-{productId}",
        InstallPath = $"/Games/{productId}",
        RemoveAfter = productId == 2 ? ["old.dll"] : [],
        IsPaused = paused,
    };

    [Fact]
    public void The_queue_comes_back_in_order_after_a_restart()
    {
        new DownloadQueueFile(FilePath).Save([Entry(3), Entry(1, paused: true), Entry(2)]);

        var queue = new DownloadQueueFile(FilePath).Load();

        Assert.Equal([3L, 1L, 2L], queue.Select(entry => entry.ProductId));
        Assert.True(queue[1].IsPaused);
        Assert.Equal(["old.dll"], queue[2].RemoveAfter);
        Assert.Equal("build-3", queue[0].BuildId);
    }

    [Fact]
    public void No_file_is_an_empty_queue()
    {
        Assert.Empty(new DownloadQueueFile(FilePath).Load());
    }

    [Fact]
    public void A_broken_file_is_an_empty_queue()
    {
        Directory.CreateDirectory(Path.GetDirectoryName(FilePath)!);
        File.WriteAllText(FilePath, "[{");

        Assert.Empty(new DownloadQueueFile(FilePath).Load());
    }
}
