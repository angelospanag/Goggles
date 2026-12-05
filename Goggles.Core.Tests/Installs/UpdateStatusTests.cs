using Goggles.Core.Api.ContentSystem.Models;
using Goggles.Core.Installs;

namespace Goggles.Core.Tests.Installs;

public class UpdateStatusTests
{
    [Fact]
    public void An_older_build_on_the_default_branch_has_an_update()
    {
        var status = UpdateStatus.Check(List(Build("3"), Build("2"), Build("1")), "2");

        Assert.True(status.IsUpdateAvailable);
        Assert.Equal("3", status.Latest?.BuildId);
    }

    [Fact]
    public void The_newest_build_is_up_to_date() =>
        Assert.False(UpdateStatus.Check(List(Build("3"), Build("2")), "3").IsUpdateAvailable);

    [Fact]
    public void A_newer_beta_is_not_an_update_for_a_default_branch_install()
    {
        var status = UpdateStatus.Check(List(Build("4", branch: "beta"), Build("3"), Build("2")), "3");

        Assert.False(status.IsUpdateAvailable);
        Assert.Equal("3", status.Latest?.BuildId);
    }

    [Fact]
    public void A_beta_install_is_updated_along_its_own_branch()
    {
        var status = UpdateStatus.Check(List(Build("5", branch: "beta"), Build("4"), Build("3", branch: "beta")), "3");

        Assert.True(status.IsUpdateAvailable);
        Assert.Equal("5", status.Latest?.BuildId);
    }

    [Fact]
    public void A_build_GOG_no_longer_lists_is_compared_with_the_default_branch()
    {
        var status = UpdateStatus.Check(List(Build("4", branch: "beta"), Build("3")), "withdrawn");

        Assert.True(status.IsUpdateAvailable);
        Assert.Equal("3", status.Latest?.BuildId);
    }

    [Fact]
    public void Generation_1_builds_are_never_offered()
    {
        var status = UpdateStatus.Check(List(Build("3", generation: 1), Build("2")), "2");

        Assert.False(status.IsUpdateAvailable);
    }

    private static BuildList List(params Build[] builds) => new() { Items = builds, Count = builds.Length, TotalCount = builds.Length };

    private static Build Build(string id, string? branch = null, int generation = 2) =>
        new() { BuildId = id, Branch = branch, Generation = generation };
}
