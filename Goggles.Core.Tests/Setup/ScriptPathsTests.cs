using Goggles.Core.Setup;
using Goggles.Core.Tests.TestDoubles;

namespace Goggles.Core.Tests.Setup;

public class ScriptPathsTests
{
    private static readonly string Root = Path.Combine(Path.GetTempPath(), "goggles-paths");
    private static readonly FakeWindowsEnvironment Windows = new(Path.Combine(Root, "bottle"));
    private static readonly ScriptPaths Paths = new(Path.Combine(Root, "game"), Path.Combine(Root, "support", "7"), 7, Windows);

    [Fact]
    public void Expands_placeholders_to_paths_on_this_machine() =>
        Assert.Equal(Path.Combine(Root, "game", "System", "game.ini"), Paths.File("{app}\\System\\game.ini"));

    [Fact]
    public void Allows_climbing_within_the_profile()
    {
        // Dishonored 2: saves are beside Documents, not in it.
        Assert.Equal(
            Path.Combine(Windows.UserProfile, "Saved Games", "Arkane"),
            Paths.File("{userdocs}/../Saved Games/Arkane"));
    }

    [Theory]
    [InlineData("{app}/../../etc/passwd")]
    [InlineData("{userdocs}/../../../outside")]
    [InlineData("/etc/passwd")]
    public void Refuses_paths_outside_the_games_folders(string template) =>
        Assert.Throws<InvalidDataException>(() => Paths.File(template));

    [Fact]
    public void Refuses_placeholders_it_does_not_know_and_paths_with_no_anchor()
    {
        Assert.Throws<InvalidDataException>(() => Paths.File("{windir}/system32"));
        Assert.Throws<InvalidDataException>(() => Paths.File("setup.exe"));
    }

    [Fact]
    public void Takes_a_bare_name_relative_to_a_given_folder() =>
        Assert.Equal(Path.Combine(Root, "support", "7", "galaxy.exe"), Paths.File("galaxy.exe", Paths.SupportPath));

    [Fact]
    public void Expands_values_to_windows_paths_and_leaves_guids_alone() =>
        Assert.Equal(
            @"C:\users\player\Documents\Game {5146ab8cb6b1ce11920c00aa006c4972} 7",
            Paths.Value("{userdocs}\\Game {5146ab8cb6b1ce11920c00aa006c4972} {productID}"));
}
