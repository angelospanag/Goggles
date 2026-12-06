using Goggles.Core.Launching;
using Goggles.Core.Setup;

namespace Goggles.Core.Tests.Setup;

public class WineEnvironmentTests : IDisposable
{
    private readonly string _prefix = Directory.CreateTempSubdirectory("goggles-prefix").FullName;

    public WineEnvironmentTests()
    {
        // As a CrossOver bottle has them: c: inside the prefix, y: the home folder, z: the root.
        var dosdevices = Directory.CreateDirectory(Path.Combine(_prefix, "dosdevices")).FullName;
        Directory.CreateDirectory(Path.Combine(_prefix, "drive_c", "windows", "syswow64"));
        File.CreateSymbolicLink(Path.Combine(dosdevices, "c:"), "../drive_c");
        File.CreateSymbolicLink(Path.Combine(dosdevices, "y:"), Path.GetDirectoryName(_prefix)!);
        File.CreateSymbolicLink(Path.Combine(dosdevices, "z:"), "/");
        File.CreateSymbolicLink(Path.Combine(dosdevices, "d::"), "/dev/null");
    }

    private WineEnvironment Environment => new(new CrossOverRunner { AppPath = "/Applications/CrossOver.app", Bottle = "Games", BottlePath = _prefix });

    public void Dispose() => Directory.Delete(_prefix, recursive: true);

    [Fact]
    public void Maps_paths_through_the_most_specific_drive()
    {
        Assert.Equal(@"C:\users\crossover\Documents", Environment.ToWindowsPath(Path.Combine(_prefix, "drive_c", "users", "crossover", "Documents")));
        Assert.Equal($@"Y:\{Path.GetFileName(_prefix)}\game", Environment.ToWindowsPath(Path.Combine(_prefix, "game")));
    }

    [Fact]
    public void Falls_back_to_z_for_paths_no_drive_covers()
    {
        Directory.Delete(Path.Combine(_prefix, "dosdevices"), recursive: true);

        Assert.Equal(@"Z:\opt\games\x.exe", Environment.ToWindowsPath("/opt/games/x.exe"));
    }

    [Fact]
    public void A_prefix_with_syswow64_is_64_bit() => Assert.True(Environment.Is64Bit);

    [Fact]
    public void Is_keyed_by_the_runner_so_each_bottle_is_set_up_separately() =>
        Assert.Equal("crossover:Games", Environment.Id);
}
