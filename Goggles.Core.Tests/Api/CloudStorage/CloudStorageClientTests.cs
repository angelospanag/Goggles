using System.Text;
using Goggles.Core.Api.CloudStorage;

namespace Goggles.Core.Tests.Api.CloudStorage;

public class CloudStorageClientTests
{
    private const string UserId = "48485266454929432";
    private const string ClientId = "52472569771423029";

    private static readonly DateTimeOffset Modified = new(2026, 12, 5, 9, 35, 18, 7, TimeSpan.Zero);

    private readonly FakeCloudStorage _cloud = new();
    private readonly StubHttpMessageHandler _handler;
    private readonly CloudStorageClient _client;

    public CloudStorageClientTests()
    {
        _handler = new StubHttpMessageHandler((request, _) => _cloud.Handle(request));
        _client = new CloudStorageClient(new HttpClient(_handler));
    }

    [Fact]
    public async Task An_upload_is_stored_gzipped_with_its_hash_and_modification_time()
    {
        var content = Encoding.UTF8.GetBytes("lap times");

        var hash = await _client.UploadAsync(
            UserId, ClientId, "saves/SaveGame.dat", content, Modified, "game-token", TestContext.Current.CancellationToken);

        var stored = Assert.Single(_cloud.Objects);
        Assert.Equal("saves/SaveGame.dat", stored.Key);
        Assert.Equal(hash, stored.Value.Hash);
        Assert.Equal(content, FakeCloudStorage.Inflate(stored.Value.Stored));
        Assert.Equal("2026-12-05T09:35:18.007000+00:00", stored.Value.LocalLastModified);
        Assert.Equal(
            $"https://cloudstorage.gog.com/v1/{UserId}/{ClientId}/saves/SaveGame.dat",
            Assert.Single(_handler.RequestedUris).ToString());
        Assert.Equal("Bearer game-token", Assert.Single(_handler.AuthorizationHeaders));
    }

    [Fact]
    public async Task A_download_is_inflated_and_carries_the_uploaders_modification_time()
    {
        var hash = _cloud.Seed("saves/SaveGame.dat", Encoding.UTF8.GetBytes("lap times"), Modified);

        var file = await _client.DownloadAsync(UserId, ClientId, "saves/SaveGame.dat", "game-token", TestContext.Current.CancellationToken);

        Assert.Equal("lap times", Encoding.UTF8.GetString(file.Content));
        Assert.Equal(Modified, file.LocalLastModified);
        Assert.Equal(hash, file.Hash);
    }

    [Fact]
    public async Task The_listing_reads_the_captured_shape()
    {
        var hash = _cloud.Seed("saves/SaveGame.dat", [1, 2, 3], Modified);

        var file = Assert.Single(await _client.ListAsync(UserId, ClientId, "game-token", TestContext.Current.CancellationToken));

        Assert.Equal("saves/SaveGame.dat", file.Name);
        Assert.Equal(hash, file.Hash);
        Assert.Equal(new DateTimeOffset(2026, 12, 5, 10, 34, 47, TimeSpan.Zero).AddTicks(3056400), file.Uploaded);
    }

    [Fact]
    public async Task Names_with_spaces_are_escaped_one_segment_at_a_time()
    {
        await _client.UploadAsync(UserId, ClientId, "saves/Slot 1/save.dat", [1], Modified, "t", TestContext.Current.CancellationToken);

        Assert.Equal(
            $"/v1/{UserId}/{ClientId}/saves/Slot%201/save.dat",
            Assert.Single(_handler.RequestedUris).AbsolutePath);
    }

    [Theory]
    [InlineData("saves/../../other/save.dat")]
    [InlineData("saves//save.dat")]
    public async Task A_name_that_leaves_the_container_is_refused(string name)
    {
        await Assert.ThrowsAsync<ArgumentException>(() =>
            _client.DownloadAsync(UserId, ClientId, name, "t", TestContext.Current.CancellationToken));
        Assert.Empty(_handler.RequestedUris);
    }

    [Fact]
    public async Task An_id_that_is_not_a_number_never_reaches_the_url() =>
        await Assert.ThrowsAsync<ArgumentException>(() =>
            _client.ListAsync("../admin", ClientId, "t", TestContext.Current.CancellationToken));
}
