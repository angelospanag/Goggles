using Goggles.Core.Api.RemoteConfig.Models;
using Goggles.Core.Launching;
using Goggles.Core.Saves;

namespace Goggles.Core.Tests.Saves;

public class SaveLocationResolverTests
{
    [Fact]
    public void Application_support_resolves_inside_the_users_library_on_macOS()
    {
        var resolver = SaveLocationResolver.ForMac("/Games/absolutedrift.app", home: "/Users/me");

        var folder = resolver.Resolve(new CloudSaveLocation(
            "saves", "<?APPLICATION_SUPPORT?>/unity.Funselektor Labs Inc..Absolute Drift/GOG_cloud"));

        Assert.NotNull(folder);
        Assert.Equal("saves", folder.Name);
        Assert.Equal(
            Path.Combine("/Users/me", "Library", "Application Support", "unity.Funselektor Labs Inc..Absolute Drift", "GOG_cloud"),
            folder.Directory);
    }

    [Fact]
    public void Local_low_resolves_inside_the_windows_profile_it_is_given()
    {
        var resolver = SaveLocationResolver.ForWindows("/Games/Coma2", userProfile: "/bottle/drive_c/users/crossover");

        var folder = resolver.Resolve(new CloudSaveLocation(
            "saves", "<?APPLICATION_DATA_LOCAL_LOW?>/DevespressoGames/TheComa2ViciousSisters"));

        Assert.Equal(
            Path.Combine("/bottle/drive_c/users/crossover", "AppData", "LocalLow", "DevespressoGames", "TheComa2ViciousSisters"),
            folder?.Directory);
    }

    [Fact]
    public void A_windows_build_under_crossover_keeps_its_saves_in_the_bottle()
    {
        var runner = new CrossOverRunner { AppPath = "/CrossOver.app", Bottle = "Games", BottlePath = "/Bottles/Games" };

        var folder = SaveLocationResolver.ForBuild("windows", "/Games/Coma2", runner)?.Resolve(new CloudSaveLocation(
            "saves", "<?APPLICATION_DATA_LOCAL_LOW?>/DevespressoGames/TheComa2ViciousSisters"));

        Assert.Equal(
            Path.Combine("/Bottles/Games", "drive_c", "users", "crossover", "AppData", "LocalLow", "DevespressoGames", "TheComa2ViciousSisters"),
            folder?.Directory);
    }

    [Fact]
    public void A_runner_whose_prefix_is_unknown_cannot_resolve_saves() =>
        Assert.Null(SaveLocationResolver.ForBuild(
            "windows", "/Games/Coma2", new CrossOverRunner { AppPath = "/CrossOver.app", Bottle = "Games" }));

    [Fact]
    public void Each_bottle_is_its_own_scope_and_a_native_build_has_none()
    {
        var games = SaveLocationResolver.ForWindows("/Games/x", "/Bottles/Games/drive_c/users/crossover");
        var steam = SaveLocationResolver.ForWindows("/Games/x", "/Bottles/Steam/drive_c/users/crossover");

        Assert.NotEqual(games.Scope, steam.Scope);
        Assert.Null(SaveLocationResolver.ForMac("/Games/x.app", "/Users/me").Scope);
    }

    [Fact]
    public void Backslashes_in_a_template_separate_folders_too()
    {
        var folder = SaveLocationResolver.ForMac("/Games/game.app", home: "/Users/me")
            .Resolve(new CloudSaveLocation("saves", "<?INSTALL?>\\Saves\\Slot1"));

        Assert.Equal(Path.Combine("/Games/game.app", "Saves", "Slot1"), folder?.Directory);
    }

    [Theory]
    [InlineData("<?APPLICATION_DATA_LOCAL_LOW?>/Studio/Game")]
    [InlineData("<?SOMETHING_NEW?>/Studio/Game")]
    [InlineData("/absolute/path")]
    public void A_placeholder_the_platform_does_not_know_resolves_to_nothing(string template) =>
        Assert.Null(SaveLocationResolver.ForMac("/Games/game.app", home: "/Users/me")
            .Resolve(new CloudSaveLocation("saves", template)));

    [Fact]
    public void A_template_that_climbs_out_of_its_folder_is_refused() =>
        Assert.Null(SaveLocationResolver.ForMac("/Games/game.app", home: "/Users/me")
            .Resolve(new CloudSaveLocation("saves", "<?APPLICATION_SUPPORT?>/../../.ssh")));
}
