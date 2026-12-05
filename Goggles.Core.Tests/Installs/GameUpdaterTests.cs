using Goggles.Core.Installs;

namespace Goggles.Core.Tests.Installs;

public sealed class GameUpdaterTests : IDisposable
{
    private readonly string _install = Directory.CreateTempSubdirectory("goggles-update").FullName;

    public void Dispose() => Directory.Delete(_install, recursive: true);

    [Fact]
    public void Removed_files_go_and_so_do_the_folders_they_leave_empty()
    {
        Touch("winmm.dll");
        Touch(Path.Combine("old", "deep", "level.dat"));
        Touch(Path.Combine("data", "kept.dat"));
        Touch(Path.Combine("data", "gone.dat"));

        var deleted = GameUpdater.RemoveFiles(_install, ["winmm.dll", "old/deep/level.dat", "data/gone.dat", "never-downloaded.bin"]);

        Assert.Equal(3, deleted);
        Assert.False(File.Exists(Path.Combine(_install, "winmm.dll")));
        Assert.False(Directory.Exists(Path.Combine(_install, "old")));
        Assert.True(File.Exists(Path.Combine(_install, "data", "kept.dat")));
        Assert.True(Directory.Exists(_install));
    }

    [Fact]
    public void A_path_outside_the_install_is_refused()
    {
        var outside = Path.Combine(Path.GetDirectoryName(_install)!, Path.GetFileName(_install) + "-outside.txt");
        File.WriteAllText(outside, "keep me");
        try
        {
            Assert.Throws<InvalidOperationException>(() =>
                GameUpdater.RemoveFiles(_install, [Path.Combine("..", Path.GetFileName(outside))]));
            Assert.True(File.Exists(outside));
        }
        finally
        {
            File.Delete(outside);
        }
    }

    [Fact]
    public void Nothing_is_deleted_through_a_link()
    {
        if (OperatingSystem.IsWindows())
        {
            return;
        }

        var elsewhere = Directory.CreateTempSubdirectory("goggles-elsewhere").FullName;
        try
        {
            File.WriteAllText(Path.Combine(elsewhere, "precious.dat"), "keep me");
            Directory.CreateSymbolicLink(Path.Combine(_install, "linked"), elsewhere);

            var deleted = GameUpdater.RemoveFiles(_install, ["linked/precious.dat"]);

            Assert.Equal(0, deleted);
            Assert.True(File.Exists(Path.Combine(elsewhere, "precious.dat")));
        }
        finally
        {
            Directory.Delete(elsewhere, recursive: true);
        }
    }

    private void Touch(string relative)
    {
        var path = Path.Combine(_install, relative);
        Directory.CreateDirectory(Path.GetDirectoryName(path)!);
        File.WriteAllText(path, relative);
    }
}
