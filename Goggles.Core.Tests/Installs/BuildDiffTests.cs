using Goggles.Core.Installs;
using Goggles.Core.Manifests;

namespace Goggles.Core.Tests.Installs;

public class BuildDiffTests
{
    [Fact]
    public void Files_are_sorted_into_added_changed_removed_and_unchanged()
    {
        var installed = Build(File("hercules.exe", "old"), File("winmm.dll", "w"), File("data/level1.dat", "l1"));
        var next = Build(File("hercules.exe", "new"), File("_inmm.dll", "i"), File("data/level1.dat", "l1"));

        var diff = BuildDiff.Compare(installed, next);

        Assert.Equal(["hercules.exe"], diff.Changed.Select(file => file.Path));
        Assert.Equal(["_inmm.dll"], diff.Added.Select(file => file.Path));
        Assert.Equal(["winmm.dll"], diff.Removed);
        Assert.Equal(1, diff.Unchanged);
    }

    [Fact]
    public void Support_files_are_never_removed_as_if_they_were_in_the_install()
    {
        var support = File("1/app/lure.ini", "s") with { Flags = ["support"] };

        var diff = BuildDiff.Compare(Build(File("game.exe", "g"), support), Build(File("game.exe", "g")));

        Assert.Empty(diff.Removed);
    }

    [Fact]
    public void A_path_that_only_changed_case_is_the_same_file()
    {
        var diff = BuildDiff.Compare(Build(File("Data/Level1.dat", "x")), Build(File("data/level1.dat", "x")));

        Assert.Empty(diff.Removed);
        Assert.Empty(diff.Added);
        Assert.Equal(1, diff.Unchanged);
    }

    [Fact]
    public void Without_whole_file_hashes_the_chunks_decide()
    {
        var a = File("game.bin", "same") with { Sha256 = null };
        var b = File("game.bin", "same") with { Sha256 = null };
        var c = File("game.bin", "different") with { Sha256 = null };

        Assert.Equal(1, BuildDiff.Compare(Build(a), Build(b)).Unchanged);
        Assert.Single(BuildDiff.Compare(Build(a), Build(c)).Changed);
    }

    [Fact]
    public void The_download_estimate_counts_only_what_is_new_or_changed()
    {
        var next = Build(File("changed.bin", "new", compressedSize: 100), File("added.bin", "a", compressedSize: 50), File("same.bin", "s", compressedSize: 1000));

        var diff = BuildDiff.Compare(Build(File("changed.bin", "old"), File("same.bin", "s", compressedSize: 1000)), next);

        Assert.Equal(150, diff.DownloadSize);
    }

    private static ResolvedBuild Build(params ResolvedFile[] files) =>
        new() { BuildId = "b", Platform = "windows", Files = files };

    private static ResolvedFile File(string path, string content, long compressedSize = 10) => new()
    {
        Path = path,
        ProductId = 1,
        Sha256 = "sha-" + content,
        Chunks = [new ResolvedChunk { CompressedMd5 = "c-" + content, Md5 = "m-" + content, Size = 64, CompressedSize = compressedSize }],
    };
}
