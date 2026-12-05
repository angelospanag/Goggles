using System.Net;
using System.Net.Sockets;
using System.Web;
using Galaxy.Protocols.CommunicationService;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Embed;
using Goggles.Core.Api.Gameplay;
using Goggles.Core.Galaxy;
using Google.Protobuf;
using ProtoValueType = Galaxy.Protocols.CommunicationService.ValueType;

namespace Goggles.Core.Tests.Galaxy;

/// <summary>Plays the game's side of the socket against a stubbed GOG.</summary>
public class CommunicationHandlerTests
{
    private static readonly TimeSpan Timeout = TimeSpan.FromSeconds(5);

    private const string GameClientId = "52472569771423029";
    private const string GameClientSecret = "game-secret";
    private const ulong GalaxyUserId = 48485266454929432;
    private const ulong TaggedUserId = (2UL << 56) | GalaxyUserId;
    private const ulong DriftMasterId = 58145658826040;
    private const ulong SecretId = 58145658826041;

    private const string AchievementsJson = """
        {"total_count":2,"limit":1000,"page_token":"0","achievements_mode":"all_visible","items":[
          {"achievement_id":"58145658826040","achievement_key":"drift_master","name":"Drift Master",
           "description":"Drift.","image_url_locked":"https://example.test/l.png",
           "image_url_unlocked":"https://example.test/u.png","visible":true,
           "date_unlocked":"2026-07-31T15:36:58+0000","rarity":12.5,
           "rarity_level_description":"Rare","rarity_level_slug":"rare"},
          {"achievement_id":"58145658826041","achievement_key":"secret","name":"","description":"",
           "image_url_locked":"","image_url_unlocked":"","visible":false,"date_unlocked":null,
           "rarity":1.5,"rarity_level_description":"Legendary","rarity_level_slug":"legendary"}]}
        """;

    private const string StatsJson = """
        {"total_count":2,"items":[
          {"stat_id":"111","stat_key":"distance","type":"float","value":12.5,"default_value":0,
           "min_value":0,"max_value":null,"max_change":null,"window":null,"increment_only":true},
          {"stat_id":"222","stat_key":"laps","type":"int","value":3,"max_value":100,"increment_only":false}]}
        """;

    private const string UserDataJson = """
        {"userId":"1","galaxyUserId":"48485266454929432","username":"angelos","isLoggedIn":true}
        """;

    private const string GameTokenJson = """
        {"access_token":"game-access","refresh_token":"game-refresh","expires_in":3600,"user_id":"48485266454929432"}
        """;

    [Fact]
    public async Task Auth_is_answered_with_the_games_own_token_and_the_signed_in_user()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using var game = await ConnectAsync(service);

        await SendAuthAsync(game, sequence: 1);

        var overlay = await ReceiveAsync(game);
        Assert.Equal((uint)MessageType.OverlayStateChangeNotification, overlay.Type);
        Assert.Null(overlay.RespondsTo);

        var reply = await ReceiveAsync(game);
        Assert.Equal((uint)MessageType.AuthInfoResponse, reply.Type);
        Assert.Equal(1u, reply.RespondsTo);

        var body = AuthInfoResponse.Parser.ParseFrom(reply.Payload.Span);
        Assert.Equal("game-refresh", body.RefreshToken);
        Assert.Equal((2UL << 56) | GalaxyUserId, body.UserId);
        Assert.Equal("angelos", body.UserName);
        Assert.Equal(EnvironmentType.EnvironmentProduction, body.EnvironmentType);
    }

    [Fact]
    public async Task The_token_exchange_uses_the_games_credentials_and_leaves_ours_alone()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using var game = await ConnectAsync(service);

        await SendAuthAsync(game, sequence: 1);
        await ReceiveAsync(game);
        await ReceiveAsync(game);

        var tokenRequest = Assert.Single(gog.Requests, uri => uri.Host == "auth.gog.com");
        var query = HttpUtility.ParseQueryString(tokenRequest.Query);
        Assert.Equal(GameClientId, query["client_id"]);
        Assert.Equal(GameClientSecret, query["client_secret"]);
        Assert.Equal("refresh_token", query["grant_type"]);
        Assert.Equal("stored-refresh", query["refresh_token"]);
        Assert.Equal("1", query["without_new_session"]);
        Assert.Null(query["scope"]);

        var stored = await gog.Store.LoadAsync(TestContext.Current.CancellationToken);
        Assert.Equal("stored-refresh", stored!.RefreshToken);
    }

    [Fact]
    public async Task A_game_the_account_does_not_own_is_disconnected_without_signing_out()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.Forbidden);
        var signInRequired = false;
        gog.Auth.SignInRequired += (_, _) => signInRequired = true;
        await using var service = gog.StartService();
        using var game = await ConnectAsync(service);

        await SendAuthAsync(game, sequence: 1);

        var closed = await GalaxyFraming.ReadAsync(game.GetStream(), TestContext.Current.CancellationToken)
            .WaitAsync(Timeout, TestContext.Current.CancellationToken);
        Assert.Null(closed);
        Assert.False(signInRequired);
        Assert.NotNull(await gog.Store.LoadAsync(TestContext.Current.CancellationToken));
    }

    [Fact]
    public async Task A_failed_exchange_still_identifies_the_user_so_the_game_can_run_offline()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.ServiceUnavailable);
        await using var service = gog.StartService();
        using var game = await ConnectAsync(service);

        await SendAuthAsync(game, sequence: 1);
        await ReceiveAsync(game);
        var body = AuthInfoResponse.Parser.ParseFrom((await ReceiveAsync(game)).Payload.Span);

        Assert.False(body.HasRefreshToken);
        Assert.Equal((2UL << 56) | GalaxyUserId, body.UserId);
    }

    [Fact]
    public async Task Requests_before_sign_in_get_no_answer_and_the_connection_carries_on()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using var game = await ConnectAsync(service);

        await SendAsync(game, MessageType.GetUserAchievementsRequest, sequence: 1);
        await SendAuthAsync(game, sequence: 2);

        await ReceiveAsync(game);
        Assert.Equal(2u, (await ReceiveAsync(game)).RespondsTo);
        Assert.DoesNotContain(gog.Requests, uri => uri.Host == "gameplay.gog.com");
    }

    [Fact]
    public async Task Requests_not_handled_yet_get_no_answer()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using var game = await SignInAsync(service);

        await SendAsync(game, MessageType.GetLeaderboardsRequest, sequence: 2);
        await SendAsync(game, MessageType.GetUserStatsRequest, sequence: 3);

        Assert.Equal(3u, (await ReceiveAsync(game)).RespondsTo);
    }

    [Fact]
    public async Task Achievements_come_from_GOG_by_the_games_client_id_and_token()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using var game = await SignInAsync(service);

        await SendAsync(game, MessageType.GetUserAchievementsRequest, sequence: 2,
            new GetUserAchievementsRequest { UserId = TaggedUserId });
        var reply = await ReceiveAsync(game);

        Assert.Equal((uint)MessageType.GetUserAchievementsResponse, reply.Type);
        Assert.Equal(2u, reply.RespondsTo);
        var body = GetUserAchievementsResponse.Parser.ParseFrom(reply.Payload.Span);
        Assert.Equal("all_visible", body.AchievementsMode);
        Assert.Collection(
            body.UserAchievements,
            unlocked =>
            {
                Assert.Equal(DriftMasterId, unlocked.AchievementId);
                Assert.Equal("drift_master", unlocked.Key);
                Assert.Equal("Drift Master", unlocked.Name);
                Assert.True(unlocked.VisibleWhileLocked);
                Assert.Equal((uint)DateTimeOffset.Parse("2026-07-31T15:36:58Z").ToUnixTimeSeconds(), unlocked.UnlockTime);
                Assert.Equal("rare", unlocked.RarityLevelSlug);
            },
            locked =>
            {
                Assert.Equal(SecretId, locked.AchievementId);
                Assert.False(locked.VisibleWhileLocked);
                Assert.False(locked.HasUnlockTime);
            });

        var request = Assert.Single(gog.Calls, call => call.Uri.Host == "gameplay.gog.com");
        Assert.Equal($"/clients/{GameClientId}/users/{GalaxyUserId}/achievements", request.Uri.AbsolutePath);
        Assert.Equal("Bearer game-access", request.Authorization);
    }

    [Fact]
    public async Task Stats_come_from_GOG_with_their_types()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using var game = await SignInAsync(service);

        await SendAsync(game, MessageType.GetUserStatsRequest, sequence: 2, new GetUserStatsRequest { UserId = TaggedUserId });
        var body = GetUserStatsResponse.Parser.ParseFrom((await ReceiveAsync(game)).Payload.Span);

        Assert.Collection(
            body.UserStats,
            distance =>
            {
                Assert.Equal(111UL, distance.StatId);
                Assert.Equal(ProtoValueType.Float, distance.ValueType);
                Assert.Equal(12.5f, distance.FloatValue);
                Assert.True(distance.IncrementOnly);
            },
            laps =>
            {
                Assert.Equal(ProtoValueType.Int, laps.ValueType);
                Assert.Equal(3, laps.IntValue);
                Assert.Equal(100, laps.IntMaxValue);
            });
    }

    [Fact]
    public async Task Another_users_achievements_are_not_answered()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using var game = await SignInAsync(service);

        await SendAsync(game, MessageType.GetUserAchievementsRequest, sequence: 2,
            new GetUserAchievementsRequest { UserId = (2UL << 56) | 99 });
        await SendAsync(game, MessageType.GetUserAchievementsRequest, sequence: 3);

        Assert.Equal(3u, (await ReceiveAsync(game)).RespondsTo);
    }

    [Fact]
    public async Task An_unlock_is_answered_at_once_and_sent_to_GOG_with_its_time()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using var game = await SignInAsync(service);

        await SendAsync(game, MessageType.UnlockUserAchievementRequest, sequence: 2,
            new UnlockUserAchievementRequest { AchievementId = SecretId, Time = 1_800_000_000 });
        var reply = await ReceiveAsync(game);
        Assert.Equal((uint)MessageType.UnlockUserAchievementResponse, reply.Type);

        var post = await gog.WaitForPostAsync($"/achievements/{SecretId}");
        Assert.Equal($"/clients/{GameClientId}/users/{GalaxyUserId}/achievements/{SecretId}", post.Uri.AbsolutePath);
        Assert.Equal("Bearer game-access", post.Authorization);
        Assert.Equal("""{"date_unlocked":"2027-01-15T08:00:00+00:00"}""", post.Body);
    }

    [Fact]
    public async Task An_unlock_already_on_GOG_is_not_sent_again()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        var service = gog.StartService();
        using var game = await SignInAsync(service);

        await SendAsync(game, MessageType.GetUserAchievementsRequest, sequence: 2);
        await ReceiveAsync(game);
        await SendAsync(game, MessageType.UnlockUserAchievementRequest, sequence: 3,
            new UnlockUserAchievementRequest { AchievementId = DriftMasterId, Time = 1_800_000_000 });
        await ReceiveAsync(game);

        game.Dispose();
        await service.DisposeAsync();
        await gog.DisposeHandlerAsync();
        Assert.DoesNotContain(gog.Calls, call => call.Method == HttpMethod.Post);
    }

    [Fact]
    public async Task An_unlock_GOG_could_not_take_is_kept_and_sent_when_the_game_next_signs_in()
    {
        var ledgers = Directory.CreateTempSubdirectory("goggles-ledger").FullName;
        try
        {
            using (var offline = new FakeGog(tokenStatus: HttpStatusCode.OK, gameplayStatus: HttpStatusCode.ServiceUnavailable, ledgerRoot: ledgers))
            {
                await using var service = offline.StartService();
                using var game = await SignInAsync(service);
                await SendAsync(game, MessageType.UnlockUserAchievementRequest, sequence: 2,
                    new UnlockUserAchievementRequest { AchievementId = SecretId, Time = 1_800_000_000 });
                await ReceiveAsync(game);
                await offline.WaitForPostAsync($"/achievements/{SecretId}");
                await offline.DisposeHandlerAsync();
            }

            using var online = new FakeGog(tokenStatus: HttpStatusCode.OK, ledgerRoot: ledgers);
            await using var next = online.StartService();
            using var again = await SignInAsync(next);

            var post = await online.WaitForPostAsync($"/achievements/{SecretId}");
            Assert.Equal("""{"date_unlocked":"2027-01-15T08:00:00+00:00"}""", post.Body);
        }
        finally
        {
            Directory.Delete(ledgers, recursive: true);
        }
    }

    [Fact]
    public async Task Offline_the_game_is_answered_from_the_ledger_with_its_own_unlocks()
    {
        var ledgers = Directory.CreateTempSubdirectory("goggles-ledger").FullName;
        try
        {
            using (var first = new FakeGog(tokenStatus: HttpStatusCode.OK, ledgerRoot: ledgers))
            {
                await using var service = first.StartService();
                using var game = await SignInAsync(service);
                await SendAsync(game, MessageType.GetUserAchievementsRequest, sequence: 2);
                await ReceiveAsync(game);
                await first.DisposeHandlerAsync();
            }

            using var offline = new FakeGog(tokenStatus: HttpStatusCode.ServiceUnavailable, ledgerRoot: ledgers);
            await using var next = offline.StartService();
            using var again = await SignInAsync(next);
            await SendAsync(again, MessageType.UnlockUserAchievementRequest, sequence: 2,
                new UnlockUserAchievementRequest { AchievementId = SecretId, Time = 1_800_000_000 });
            await ReceiveAsync(again);
            await SendAsync(again, MessageType.GetUserAchievementsRequest, sequence: 3);
            var body = GetUserAchievementsResponse.Parser.ParseFrom((await ReceiveAsync(again)).Payload.Span);

            Assert.All(body.UserAchievements, achievement => Assert.True(achievement.HasUnlockTime));
            Assert.DoesNotContain(offline.Calls, call => call.Uri.Host == "gameplay.gog.com");
        }
        finally
        {
            Directory.Delete(ledgers, recursive: true);
        }
    }

    [Fact]
    public async Task Stat_updates_are_sent_when_the_game_disconnects()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();
        using (var game = await SignInAsync(service))
        {
            await SendAsync(game, MessageType.UpdateUserStatRequest, sequence: 2, new UpdateUserStatRequest
            {
                StatId = 222,
                ValueType = ProtoValueType.Int,
                IntValue = 4,
            });
            Assert.Equal((uint)MessageType.UpdateUserStatResponse, (await ReceiveAsync(game)).Type);
            Assert.DoesNotContain(gog.Calls, call => call.Method == HttpMethod.Post);
        }

        var post = await gog.WaitForPostAsync("/stats/222");
        Assert.Equal($"/clients/{GameClientId}/users/{GalaxyUserId}/stats/222", post.Uri.AbsolutePath);
        Assert.Equal("""{"value":4}""", post.Body);
    }

    [Fact]
    public async Task The_user_is_looked_up_once_however_many_games_sign_in()
    {
        using var gog = new FakeGog(tokenStatus: HttpStatusCode.OK);
        await using var service = gog.StartService();

        for (var sequence = 1u; sequence <= 2; sequence++)
        {
            using var game = await ConnectAsync(service);
            await SendAuthAsync(game, sequence);
            await ReceiveAsync(game);
            await ReceiveAsync(game);
        }

        Assert.Single(gog.Requests, uri => uri.Host == "embed.gog.com");
    }

    private static async Task<TcpClient> SignInAsync(CommunicationService service)
    {
        var game = await ConnectAsync(service);
        await SendAuthAsync(game, sequence: 1);
        await ReceiveAsync(game);
        await ReceiveAsync(game);
        return game;
    }

    private static Task SendAsync(TcpClient game, MessageType type, uint sequence, IMessage? body = null) =>
        GalaxyFraming.WriteAsync(game.GetStream(), new GalaxyMessage
        {
            Sort = CommunicationMessages.Sort,
            Type = (uint)type,
            Sequence = sequence,
            Payload = body?.ToByteArray() ?? ReadOnlyMemory<byte>.Empty,
        }, TestContext.Current.CancellationToken).AsTask();

    private static Task SendAuthAsync(TcpClient game, uint sequence) =>
        GalaxyFraming.WriteAsync(game.GetStream(), new GalaxyMessage
        {
            Sort = CommunicationMessages.Sort,
            Type = (uint)MessageType.AuthInfoRequest,
            Sequence = sequence,
            Payload = new AuthInfoRequest
            {
                ClientId = GameClientId,
                ClientSecret = GameClientSecret,
                GamePid = 4242,
            }.ToByteArray(),
        }, TestContext.Current.CancellationToken).AsTask();

    private static async Task<TcpClient> ConnectAsync(CommunicationService service)
    {
        var client = new TcpClient();
        await client.ConnectAsync(service.LocalEndpoint, TestContext.Current.CancellationToken);
        return client;
    }

    private static async Task<GalaxyMessage> ReceiveAsync(TcpClient game)
    {
        var message = await GalaxyFraming.ReadAsync(game.GetStream(), TestContext.Current.CancellationToken)
            .WaitAsync(Timeout, TestContext.Current.CancellationToken);
        return message ?? throw new EndOfStreamException("The service closed the connection.");
    }

    private sealed record Call(HttpMethod Method, Uri Uri, string? Authorization, string? Body);

    /// <summary>auth, embed and gameplay.gog.com behind one stub, plus a signed-in token store.</summary>
    private sealed class FakeGog : IDisposable
    {
        private readonly HttpClient _http;
        private readonly Lock _gate = new();
        private readonly List<Call> _calls = [];
        private readonly string _ledgerRoot;
        private readonly bool _ownsLedgerRoot;
        private CommunicationHandler? _handler;

        public FakeGog(
            HttpStatusCode tokenStatus,
            HttpStatusCode gameplayStatus = HttpStatusCode.OK,
            string? ledgerRoot = null)
        {
            var handler = new StubHttpMessageHandler((request, _) =>
            {
                lock (_gate)
                {
                    _calls.Add(new Call(
                        request.Method,
                        request.RequestUri!,
                        request.Headers.Authorization?.ToString(),
                        request.Content?.ReadAsStringAsync().GetAwaiter().GetResult()));
                }

                return request.RequestUri!.Host switch
                {
                    "auth.gog.com" => StubHttpMessageHandler.Json(
                        tokenStatus == HttpStatusCode.OK ? GameTokenJson : """{"error":"refused"}""",
                        tokenStatus),
                    "embed.gog.com" => StubHttpMessageHandler.Json(UserDataJson),
                    "gameplay.gog.com" when gameplayStatus != HttpStatusCode.OK => new HttpResponseMessage(gameplayStatus),
                    "gameplay.gog.com" when request.Method == HttpMethod.Post => StubHttpMessageHandler.Json("{}"),
                    "gameplay.gog.com" when request.RequestUri.AbsolutePath.EndsWith("/achievements", StringComparison.Ordinal) =>
                        StubHttpMessageHandler.Json(AchievementsJson),
                    "gameplay.gog.com" when request.RequestUri.AbsolutePath.EndsWith("/stats", StringComparison.Ordinal) =>
                        StubHttpMessageHandler.Json(StatsJson),
                    _ => new HttpResponseMessage(HttpStatusCode.NotFound),
                };
            });
            Requests = handler.RequestedUris;
            _http = new HttpClient(handler);

            _ownsLedgerRoot = ledgerRoot is null;
            _ledgerRoot = ledgerRoot ?? Directory.CreateTempSubdirectory("goggles-ledger").FullName;

            Store = new InMemoryTokenStore(new TokenSet
            {
                AccessToken = "stored-access",
                RefreshToken = "stored-refresh",
                ExpiresAt = DateTimeOffset.UtcNow.AddHours(1),
            });
            Auth = new AuthService(_http, Store);
        }

        public List<Uri> Requests { get; }

        public IReadOnlyList<Call> Calls
        {
            get
            {
                lock (_gate)
                {
                    return [.. _calls];
                }
            }
        }

        public ITokenStore Store { get; }

        public AuthService Auth { get; }

        public CommunicationService StartService()
        {
            _handler = new CommunicationHandler(Auth, new EmbedClient(_http), new GalaxyGameplayClient(_http), _ledgerRoot);
            var service = new CommunicationService(_handler.HandleAsync, port: 0);
            service.Start();
            return service;
        }

        /// <summary>Changes reach GOG in the background, so a test waits for the one it expects.</summary>
        public async Task<Call> WaitForPostAsync(string pathEnding)
        {
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(TestContext.Current.CancellationToken);
            timeout.CancelAfter(Timeout);
            while (true)
            {
                if (Calls.LastOrDefault(call => call.Method == HttpMethod.Post
                                                && call.Uri.AbsolutePath.EndsWith(pathEnding, StringComparison.Ordinal)) is { } call)
                {
                    return call;
                }

                await Task.Delay(10, timeout.Token);
            }
        }

        /// <summary>Lets background sends finish, as the app does on shutdown.</summary>
        public async Task DisposeHandlerAsync()
        {
            if (_handler is not null)
            {
                await _handler.DisposeAsync();
                _handler = null;
            }
        }

        public void Dispose()
        {
            // Background sends write the ledger; let them finish before its directory goes.
            DisposeHandlerAsync().GetAwaiter().GetResult();
            _http.Dispose();
            if (_ownsLedgerRoot)
            {
                Directory.Delete(_ledgerRoot, recursive: true);
            }
        }
    }
}
