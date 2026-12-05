using Goggles.Core.Installs;

namespace Goggles.Core.Tests.Installs;

public sealed class UnfinishedInstallsTests : IDisposable
{
    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-unfinished").FullName;

    public void Dispose() => Directory.Delete(_directory, recursive: true);

    private string RecordPath => Path.Combine(_directory, "unfinished-installs.json");

    [Fact]
    public void A_marked_install_is_unfinished_until_cleared_and_survives_a_restart()
    {
        var install = Path.Combine(_directory, "Games", "Baldur's Gate II");
        new UnfinishedInstalls(RecordPath).Mark(1207666373, install);

        var reloaded = new UnfinishedInstalls(RecordPath);
        Assert.True(reloaded.Contains(1207666373, install + Path.DirectorySeparatorChar));

        reloaded.Clear(1207666373);
        Assert.False(new UnfinishedInstalls(RecordPath).Contains(1207666373, install));
    }

    [Fact]
    public void Only_the_install_that_was_interrupted_counts()
    {
        var records = new UnfinishedInstalls(RecordPath);
        records.Mark(1, Path.Combine(_directory, "old-library", "Game"));

        Assert.False(records.Contains(1, Path.Combine(_directory, "new-library", "Game")));
        Assert.False(records.Contains(2, Path.Combine(_directory, "old-library", "Game")));
    }

    [Fact]
    public void An_unreadable_record_reads_as_nothing_unfinished()
    {
        File.WriteAllText(RecordPath, "{ not json");

        Assert.False(new UnfinishedInstalls(RecordPath).Contains(1, _directory));
    }
}
