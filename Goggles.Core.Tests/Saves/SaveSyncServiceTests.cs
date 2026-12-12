using System.Net;
using System.Text;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.CloudStorage;
using Goggles.Core.Api.RemoteConfig;
using Goggles.Core.Saves;

namespace Goggles.Core.Tests.Saves;

/// <summary>A sync against stubbed remote-config, auth and cloud storage, with real files on disk.</summary>
public sealed class SaveSyncServiceTests : IDisposable
{
    private const string ClientId = "52472569771423029";
    private const string UserId = "48485266454929432";
    private const string Name = "saves/SaveGame.dat";

    private const string RemoteConfigJson = """
        {"version":"1.2.37","content":{
          "MacOS":{"cloudStorage":{"enabled":true,"locations":[
            {"name":"saves","location":"<?APPLICATION_SUPPORT?>/Studio/Game/GOG_cloud"}]}},
          "Windows":{"cloudStorage":{"enabled":true,"locations":[
            {"name":"saves","location":"<?APPLICATION_DATA_LOCAL_LOW?>/Studio/Game"}]}},
          "Linux":{"cloudStorage":{"enabled":false,"locations":[]}},
          "cloudStorage":{"quota":209715200}},"bases":[]}
        """;

    private static readonly DateTimeOffset Then = new(2026, 12, 1, 12, 0, 0, TimeSpan.Zero);

    private readonly string _home = Directory.CreateTempSubdirectory("goggles-saves-home").FullName;
    private readonly string _root = Directory.CreateTempSubdirectory("goggles-saves-root").FullName;
    private readonly FakeCloudStorage _cloud = new();
    private readonly FakeTimeProvider _time = new(new DateTimeOffset(2026, 12, 5, 10, 0, 0, TimeSpan.Zero));
    private readonly SaveSyncService _service;

    public SaveSyncServiceTests()
    {
        var http = new HttpClient(new StubHttpMessageHandler((request, _) => request.RequestUri!.Host switch
        {
            "remote-config.gog.com" => StubHttpMessageHandler.Json(RemoteConfigJson),
            "auth.gog.com" => StubHttpMessageHandler.Json(
                $$"""{"access_token":"game-access","refresh_token":"game-refresh","expires_in":3600,"user_id":"{{UserId}}"}"""),
            "cloudstorage.gog.com" => _cloud.Handle(request),
            _ => new HttpResponseMessage(HttpStatusCode.NotFound),
        }));

        var auth = new AuthService(http, new InMemoryTokenStore(new TokenSet
        {
            AccessToken = "stored-access",
            RefreshToken = "stored-refresh",
            ExpiresAt = DateTimeOffset.UtcNow.AddHours(1),
        }));
        _service = new SaveSyncService(auth, new RemoteConfigClient(http), new CloudStorageClient(http), _root, _time);
    }

    private string SaveFolder => Path.Combine(_home, "Library", "Application Support", "Studio", "Game", "GOG_cloud");

    private string SavePath => Path.Combine(SaveFolder, "SaveGame.dat");

    public void Dispose()
    {
        Directory.Delete(_home, recursive: true);
        Directory.Delete(_root, recursive: true);
    }

    [Fact]
    public async Task A_local_save_reaches_the_cloud()
    {
        WriteLocal("lap 1", Then);

        var result = await SyncAsync();

        Assert.True(result.Enabled);
        Assert.Equal([Name], result.Uploaded);
        Assert.Equal("lap 1", Encoding.UTF8.GetString(FakeCloudStorage.Inflate(_cloud.Objects[Name].Stored)));
    }

    [Fact]
    public async Task A_cloud_save_is_written_with_its_own_modification_time()
    {
        _cloud.Seed(Name, Encoding.UTF8.GetBytes("from the other machine"), Then);

        var result = await SyncAsync();

        Assert.Equal([Name], result.Downloaded);
        Assert.Equal("from the other machine", File.ReadAllText(SavePath));
        Assert.Equal(Then.UtcDateTime, File.GetLastWriteTimeUtc(SavePath));

        // Nothing was here to lose, so there is no "before"; the "after" holds the downloaded save.
        Assert.Null(result.SnapshotBefore);
        Assert.Equal("After sync", Assert.Single(_service.ListSnapshots(Request(), UserId)).Reason);
    }

    [Fact]
    public async Task A_second_sync_with_nothing_changed_transfers_nothing()
    {
        WriteLocal("lap 1", Then);
        await SyncAsync();
        var calls = _cloud.Calls.Count;

        var result = await SyncAsync();

        Assert.Empty(result.Uploaded);
        Assert.Empty(result.Downloaded);
        Assert.Empty(result.Conflicts);
        Assert.Equal((HttpMethod.Get, ""), Assert.Single(_cloud.Calls.Skip(calls)));
    }

    [Fact]
    public async Task Playing_again_uploads_the_changed_save()
    {
        WriteLocal("lap 1", Then);
        await SyncAsync();

        WriteLocal("lap 2", Then.AddDays(1));
        var result = await SyncAsync();

        Assert.Equal([Name], result.Uploaded);
        Assert.Equal("lap 2", Encoding.UTF8.GetString(FakeCloudStorage.Inflate(_cloud.Objects[Name].Stored)));
    }

    [Fact]
    public async Task The_same_save_on_both_sides_at_the_first_sync_is_not_a_conflict()
    {
        WriteLocal("same", Then);
        _cloud.Seed(Name, Encoding.UTF8.GetBytes("same"), Then);

        var result = await SyncAsync();

        Assert.Empty(result.Conflicts);
        Assert.Empty(result.Uploaded);
        Assert.Empty(result.Downloaded);
        Assert.Empty(await SyncAsync() is var again ? again.Conflicts : []);
    }

    [Fact]
    public async Task Different_saves_on_both_sides_are_left_alone_and_reported()
    {
        WriteLocal("mine", Then);
        _cloud.Seed(Name, Encoding.UTF8.GetBytes("theirs"), Then);

        var result = await SyncAsync();

        Assert.Equal([Name], result.Conflicts);
        Assert.Equal("mine", File.ReadAllText(SavePath));
        Assert.Equal("theirs", Encoding.UTF8.GetString(FakeCloudStorage.Inflate(_cloud.Objects[Name].Stored)));
    }

    [Fact]
    public async Task Keeping_the_cloud_copy_can_be_undone()
    {
        WriteLocal("mine", Then);
        _cloud.Seed(Name, Encoding.UTF8.GetBytes("theirs"), Then);

        var result = await SyncAsync(SaveConflictChoice.KeepCloud);

        Assert.Equal([Name], result.Downloaded);
        Assert.Equal("theirs", File.ReadAllText(SavePath));
        var before = Assert.IsType<SaveSnapshot>(result.SnapshotBefore);

        var restored = await _service.RestoreSnapshotAsync(Request(), UserId, before.Id, TestContext.Current.CancellationToken);

        Assert.Equal(1, restored);
        Assert.Equal("mine", File.ReadAllText(SavePath));
        Assert.Equal(Then.UtcDateTime, File.GetLastWriteTimeUtc(SavePath));
    }

    [Fact]
    public async Task A_restored_save_goes_up_at_the_next_sync()
    {
        WriteLocal("lap 1", Then);
        await SyncAsync();
        WriteLocal("lap 2, ruined", Then.AddDays(1));
        await SyncAsync();

        var lap1 = _service.ListSnapshots(Request(), UserId)
            .First(snapshot => snapshot.Files.Single().Size == "lap 1".Length);
        await _service.RestoreSnapshotAsync(Request(), UserId, lap1.Id, TestContext.Current.CancellationToken);
        var result = await SyncAsync();

        Assert.Equal([Name], result.Uploaded);
        Assert.Equal("lap 1", Encoding.UTF8.GetString(FakeCloudStorage.Inflate(_cloud.Objects[Name].Stored)));
    }

    [Fact]
    public async Task A_sync_that_changes_nothing_takes_no_snapshot()
    {
        WriteLocal("lap 1", Then);
        await SyncAsync();
        var snapshots = _service.ListSnapshots(Request(), UserId).Count;

        await SyncAsync();

        Assert.Equal(snapshots, _service.ListSnapshots(Request(), UserId).Count);
    }

    [Fact]
    public async Task Keeping_the_local_copy_replaces_the_cloud_one()
    {
        WriteLocal("mine", Then);
        _cloud.Seed(Name, Encoding.UTF8.GetBytes("theirs"), Then);

        var result = await SyncAsync(SaveConflictChoice.KeepLocal);

        Assert.Equal([Name], result.Uploaded);
        Assert.Equal("mine", Encoding.UTF8.GetString(FakeCloudStorage.Inflate(_cloud.Objects[Name].Stored)));
    }

    [Fact]
    public async Task Moving_a_game_between_bottles_never_sends_the_old_bottles_save_over_a_newer_one()
    {
        var bottleA = Path.Combine(_home, "A", "drive_c", "users", "crossover");
        var bottleB = Path.Combine(_home, "B", "drive_c", "users", "crossover");
        string SaveIn(string profile) => Path.Combine(profile, "AppData", "LocalLow", "Studio", "Game", "SaveGame.dat");

        void Write(string profile, string content, DateTimeOffset modified)
        {
            Directory.CreateDirectory(Path.GetDirectoryName(SaveIn(profile))!);
            File.WriteAllText(SaveIn(profile), content);
            File.SetLastWriteTimeUtc(SaveIn(profile), modified.UtcDateTime);
        }

        Task<SaveSyncResult> SyncIn(string profile) => _service.SyncAsync(
            new SaveSyncRequest
            {
                ClientId = ClientId,
                ClientSecret = "secret",
                Os = "windows",
                Locations = SaveLocationResolver.ForWindows("/Games/game", profile),
            },
            TestContext.Current.CancellationToken);

        Write(bottleA, "v1", Then);
        Assert.Equal([Name], (await SyncIn(bottleA)).Uploaded);

        // Moved to bottle B: the save comes down, the game saves again, and that goes up.
        Assert.Equal([Name], (await SyncIn(bottleB)).Downloaded);
        Write(bottleB, "v2", Then.AddDays(1));
        Assert.Equal([Name], (await SyncIn(bottleB)).Uploaded);

        // Back in bottle A, whose save nobody touched: the newer one comes down instead.
        var back = await SyncIn(bottleA);

        Assert.Empty(back.Uploaded);
        Assert.Equal([Name], back.Downloaded);
        Assert.Equal("v2", File.ReadAllText(SaveIn(bottleA)));
        Assert.Equal("v2", Encoding.UTF8.GetString(FakeCloudStorage.Inflate(_cloud.Objects[Name].Stored)));
    }

    [Fact]
    public async Task A_platform_without_cloud_saves_touches_nothing()
    {
        var result = await _service.SyncAsync(
            new SaveSyncRequest
            {
                ClientId = ClientId,
                ClientSecret = "secret",
                Os = "linux",
                Locations = SaveLocationResolver.ForLinux("/Games/game"),
            },
            TestContext.Current.CancellationToken);

        Assert.False(result.Enabled);
        Assert.Empty(_cloud.Calls);
    }

    [Fact]
    public async Task A_cloud_name_that_climbs_out_of_the_save_folder_is_never_written()
    {
        _cloud.Seed("saves/../../escape.dat", [1], Then);

        await Assert.ThrowsAsync<ArgumentException>(SyncAsync);

        Assert.False(File.Exists(Path.Combine(_home, "Library", "Application Support", "Studio", "escape.dat")));
    }

    [Fact]
    public async Task Save_folders_are_found_without_signing_the_game_in_or_touching_the_cloud()
    {
        var folders = await _service.GetSaveFoldersAsync(
            ClientId, "osx", SaveLocationResolver.ForMac("/Games/game.app", _home), TestContext.Current.CancellationToken);

        var folder = Assert.Single(folders);
        Assert.Equal("saves", folder.Name);
        Assert.Equal(SaveFolder, folder.Directory);
        Assert.Empty(_cloud.Calls);
    }

    private Task<SaveSyncResult> SyncAsync() => SyncAsync(null);

    private SaveSyncRequest Request() => new()
    {
        ClientId = ClientId,
        ClientSecret = "secret",
        Os = "osx",
        Locations = SaveLocationResolver.ForMac("/Games/game.app", _home),
    };

    private Task<SaveSyncResult> SyncAsync(SaveConflictChoice? conflicts) => _service.SyncAsync(
        new SaveSyncRequest
        {
            ClientId = ClientId,
            ClientSecret = "secret",
            Os = "osx",
            Locations = SaveLocationResolver.ForMac("/Games/game.app", _home),
            Conflicts = conflicts,
        },
        TestContext.Current.CancellationToken);

    private void WriteLocal(string content, DateTimeOffset modified)
    {
        Directory.CreateDirectory(SaveFolder);
        File.WriteAllText(SavePath, content);
        File.SetLastWriteTimeUtc(SavePath, modified.UtcDateTime);
    }
}
