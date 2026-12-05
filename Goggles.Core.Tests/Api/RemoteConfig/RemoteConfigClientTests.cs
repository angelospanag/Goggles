using Goggles.Core.Api.RemoteConfig;

namespace Goggles.Core.Tests.Api.RemoteConfig;

public class RemoteConfigClientTests
{
    /// <summary>The Coma 2, captured 2026-12-05: cloud saves on Windows only.</summary>
    private const string Coma2Json = """
        {"version":"1.2.37","content":{
          "MacOS":{"overlay":{"supported":true},"cloudStorage":{"enabled":false,"locations":[]}},
          "Windows":{"overlay":{"supported":true},"cloudStorage":{"enabled":true,"locations":[
            {"name":"saves","location":"<?APPLICATION_DATA_LOCAL_LOW?>/DevespressoGames/TheComa2ViciousSisters"}]}},
          "cloudStorage":{"quota":209715200}},"bases":[]}
        """;

    [Fact]
    public async Task Settings_are_read_for_the_platform_asked_for()
    {
        var handler = new StubHttpMessageHandler(Coma2Json);
        var client = new RemoteConfigClient(new HttpClient(handler));

        var windows = await client.GetCloudSaveSettingsAsync("52967903085470967", "windows", TestContext.Current.CancellationToken);

        Assert.True(windows.Enabled);
        var location = Assert.Single(windows.Locations);
        Assert.Equal("saves", location.Name);
        Assert.Equal("<?APPLICATION_DATA_LOCAL_LOW?>/DevespressoGames/TheComa2ViciousSisters", location.Template);
        Assert.Equal(209715200, windows.Quota);
        Assert.Equal(
            "https://remote-config.gog.com/components/galaxy_client/clients/52967903085470967?component_version=2.0.45",
            Assert.Single(handler.RequestedUris).ToString());
        Assert.Null(Assert.Single(handler.AuthorizationHeaders));
    }

    [Fact]
    public async Task A_platform_with_cloud_saves_switched_off_reads_as_disabled()
    {
        var client = new RemoteConfigClient(new HttpClient(new StubHttpMessageHandler(Coma2Json)));

        var mac = await client.GetCloudSaveSettingsAsync("52967903085470967", "osx", TestContext.Current.CancellationToken);

        Assert.False(mac.Enabled);
        Assert.Empty(mac.Locations);
    }

    [Fact]
    public async Task A_platform_GOG_does_not_mention_reads_as_disabled()
    {
        var client = new RemoteConfigClient(new HttpClient(new StubHttpMessageHandler(Coma2Json)));

        var linux = await client.GetCloudSaveSettingsAsync("52967903085470967", "linux", TestContext.Current.CancellationToken);

        Assert.False(linux.Enabled);
    }
}
