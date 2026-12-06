using Goggles.Core.Launching;
using Goggles.Core.Setup;

namespace Goggles.Core.Tests.Setup;

public class WineEnvironmentTests : IDisposable
{
    private readonly string _prefix = Directory.CreateTempSubdirectory("goggles-prefix").FullName;

    public void Dispose() => Directory.Delete(_prefix, recursive: true);

    [Fact]
    public void Maps_paths_through_the_most_specific_drive()
    {
        var environment = Prefix();

        Assert.Equal(@"C:\users\crossover\Documents", environment.ToWindowsPath(Path.Combine(_prefix, "drive_c", "users", "crossover", "Documents")));
        Assert.Equal($@"Y:\{Path.GetFileName(_prefix)}\game", environment.ToWindowsPath(Path.Combine(_prefix, "game")));
    }

    [Fact]
    public void Falls_back_to_z_for_paths_no_drive_covers()
    {
        var environment = Prefix(withDrives: false);

        Assert.Equal(@"Z:\opt\games\x.exe", environment.ToWindowsPath("/opt/games/x.exe"));
    }

    [Fact]
    public void A_prefix_with_syswow64_is_64_bit() => Assert.True(Prefix().Is64Bit);

    [Fact]
    public void Is_keyed_by_the_runner_so_each_bottle_is_set_up_separately() =>
        Assert.Equal("crossover:Games", Prefix().Id);

    /// <summary>
    /// A prefix laid out as a CrossOver bottle: c: inside it, y: the home folder, z: the root. Wine
    /// prefixes only exist off Windows, which also cannot name a file "c:".
    /// </summary>
    private WineEnvironment Prefix(bool withDrives = true)
    {
        Assert.SkipWhen(OperatingSystem.IsWindows(), "Wine prefixes exist only on macOS and Linux.");

        Directory.CreateDirectory(Path.Combine(_prefix, "drive_c", "windows", "syswow64"));
        if (withDrives)
        {
            var dosdevices = Directory.CreateDirectory(Path.Combine(_prefix, "dosdevices")).FullName;
            File.CreateSymbolicLink(Path.Combine(dosdevices, "c:"), "../drive_c");
            File.CreateSymbolicLink(Path.Combine(dosdevices, "y:"), Path.GetDirectoryName(_prefix)!);
            File.CreateSymbolicLink(Path.Combine(dosdevices, "z:"), "/");
            File.CreateSymbolicLink(Path.Combine(dosdevices, "d::"), "/dev/null");
        }

        return new WineEnvironment(new CrossOverRunner { AppPath = "/Applications/CrossOver.app", Bottle = "Games", BottlePath = _prefix });
    }
}
