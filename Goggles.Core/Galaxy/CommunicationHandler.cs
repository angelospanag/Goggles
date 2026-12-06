using System.Collections.Concurrent;
using System.Net;
using System.Runtime.CompilerServices;
using Galaxy.Protocols.CommunicationService;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Embed;
using Goggles.Core.Api.Gameplay;
using Goggles.Core.Api.Gameplay.Models;
using Google.Protobuf;
using ProtoValueType = Galaxy.Protocols.CommunicationService.ValueType;

namespace Goggles.Core.Galaxy;

/// <summary>
/// Answers what a game's Galaxy SDK asks the <see cref="CommunicationService"/>: sign-in, then
/// achievements and stats. Anything else is left unanswered, which is also how Comet treats requests
/// it does not implement (the SDK then gives up on that call).
/// </summary>
/// <remarks>
/// <para>
/// The game is answered from its <see cref="GameplayLedger"/>, refreshed from GOG the first time it
/// asks in a session. What the game changes goes into the ledger first and reaches GOG afterwards, in
/// the background — after an unlock, when the game disconnects, and the next time it signs in — so a
/// game never waits on the network to be told its unlock worked, and an unlock made offline is not
/// lost. Stat updates can be frequent, so they are only sent with the rest rather than one by one.
/// </para>
/// <para>
/// Not handled: leaderboards, playtime, and <c>DELETE_USER_*</c> — which wipe a game's achievements
/// or stats on GOG, are meant for developers, and are not worth the risk of a game sending them.
/// </para>
/// </remarks>
public sealed class CommunicationHandler : IAsyncDisposable
{
    // Galaxy ids carry their kind in the top byte: 1 marks a lobby, 2 a user (Comet's IDType).
    private const ulong UserIdKind = 2UL << 56;

    // Passed to the SDK with achievements; Comet sends its configured locale here.
    private const string Language = "en-US";

    /// <summary>How long after a failed token exchange to wait before trying again, so an offline game is not slowed down by one per message.</summary>
    private static readonly TimeSpan ExchangeRetryDelay = TimeSpan.FromMinutes(1);

    /// <summary>A game's token is renewed this long before GOG says it expires.</summary>
    private static readonly TimeSpan TokenSkew = TimeSpan.FromMinutes(5);

    /// <summary>How long disposal waits for changes still on their way to GOG; what does not make it stays pending on disk.</summary>
    private static readonly TimeSpan ShutdownGrace = TimeSpan.FromSeconds(10);

    private readonly AuthService _auth;
    private readonly EmbedClient _embed;
    private readonly GalaxyGameplayClient _gameplay;
    private readonly string _ledgerRoot;
    private readonly TextWriter? _log;
    private readonly TimeProvider _time;
    private readonly SemaphoreSlim _userGate = new(1, 1);
    private readonly ConcurrentDictionary<string, GameSession> _games = new();
    private readonly ConditionalWeakTable<GalaxyConnection, GameSession> _connections = new();
    private readonly ConcurrentDictionary<Task, byte> _syncs = new();
    private readonly CancellationTokenSource _stopping = new();
    private SignedInUser? _user;

    public CommunicationHandler(
        AuthService auth,
        EmbedClient embed,
        GalaxyGameplayClient gameplay,
        string? ledgerRoot = null,
        TextWriter? log = null,
        TimeProvider? timeProvider = null)
    {
        _auth = auth;
        _embed = embed;
        _gameplay = gameplay;
        _ledgerRoot = ledgerRoot ?? GameplayLedger.DefaultRoot();
        _log = log;
        _time = timeProvider ?? TimeProvider.System;
    }

    public async ValueTask<GalaxyOutcome> HandleAsync(
        GalaxyConnection connection,
        GalaxyMessage request,
        CancellationToken cancellationToken)
    {
        if (request.Sort != CommunicationMessages.Sort)
        {
            return new NoReply();
        }

        if ((MessageType)request.Type == MessageType.AuthInfoRequest)
        {
            return await AuthInfoAsync(connection, request, cancellationToken).ConfigureAwait(false);
        }

        // Everything else is about the game that signed in on this connection; before that, there is
        // no game to answer for.
        if (!_connections.TryGetValue(connection, out var game))
        {
            return new NoReply();
        }

        return (MessageType)request.Type switch
        {
            MessageType.GetUserAchievementsRequest => await AchievementsAsync(game, request, cancellationToken).ConfigureAwait(false),
            MessageType.UnlockUserAchievementRequest => await UnlockAsync(game, request, cancellationToken).ConfigureAwait(false),
            MessageType.ClearUserAchievementRequest => await ClearAsync(game, request, cancellationToken).ConfigureAwait(false),
            MessageType.GetUserStatsRequest => await StatsAsync(game, request, cancellationToken).ConfigureAwait(false),
            MessageType.UpdateUserStatRequest => await UpdateStatAsync(game, request, cancellationToken).ConfigureAwait(false),
            _ => new NoReply(),
        };
    }

    /// <summary>
    /// Waits, for at most <paramref name="timeout"/>, for the changes being sent to GOG right now —
    /// such as those a game left pending when it disconnected — so that reading achievements back
    /// afterwards sees them. Never throws on a timeout: what is still pending is sent later anyway.
    /// </summary>
    public async Task WaitForSyncsAsync(TimeSpan timeout, CancellationToken cancellationToken = default)
    {
        try
        {
            await Task.WhenAll(_syncs.Keys).WaitAsync(timeout, cancellationToken).ConfigureAwait(false);
        }
        catch (TimeoutException)
        {
        }
    }

    /// <summary>
    /// Waits briefly for changes still being sent to GOG. Dispose after the service, so no new ones
    /// start; anything not sent by then is still pending in its ledger and goes next time.
    /// </summary>
    public async ValueTask DisposeAsync()
    {
        try
        {
            await Task.WhenAll(_syncs.Keys).WaitAsync(ShutdownGrace).ConfigureAwait(false);
        }
        catch (TimeoutException)
        {
            await _stopping.CancelAsync().ConfigureAwait(false);
        }
        catch (OperationCanceledException)
        {
        }

        _stopping.Dispose();
    }

    private async Task<GalaxyOutcome> AuthInfoAsync(
        GalaxyConnection connection,
        GalaxyMessage request,
        CancellationToken cancellationToken)
    {
        var body = AuthInfoRequest.Parser.ParseFrom(request.Payload.Span);
        var user = await GetUserAsync(cancellationToken).ConfigureAwait(false);

        var response = new AuthInfoResponse
        {
            EnvironmentType = EnvironmentType.EnvironmentProduction,
            Region = Region.WorldWide,
            UserId = UserIdKind | user.GalaxyUserId,
            UserName = user.UserName,
        };

        TokenSet? token = null;
        try
        {
            token = await _auth
                .GetTokenForClientAsync(body.ClientId, body.ClientSecret, body.Openid, cancellationToken)
                .ConfigureAwait(false);
            response.RefreshToken = token.RefreshToken;
        }
        catch (GogAuthException exception) when (exception.StatusCode == HttpStatusCode.Forbidden)
        {
            // GOG will not issue this game's credentials to this account — it is not owned. Comet
            // closes the connection here rather than replying, so the SDK stops asking.
            return new RefuseConnection(
                $"GOG refused a token for client {body.ClientId}; the account does not own it.");
        }
        catch (Exception exception) when (exception is GogAuthException or HttpRequestException)
        {
            // Offline, or GOG is having trouble. Reply without a token, as Comet does, so the game
            // carries on signed-out-but-identified and is answered from its ledger.
            _log?.WriteLine($"Galaxy: connection {connection.Id} could not get a token for client {body.ClientId}: {exception.Message}");
        }

        var game = _games.GetOrAdd(body.ClientId, clientId => new GameSession(clientId, user.GalaxyUserId));
        await game.Gate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            game.ClientSecret = body.ClientSecret;
            game.OpenId = body.Openid;
            game.Ledger ??= await GameplayLedger.LoadAsync(_ledgerRoot, user.GalaxyUserId, game.ClientId, cancellationToken)
                .ConfigureAwait(false);

            // A new session of the game: what GOG holds may have changed since (another machine), so
            // the first request for each list goes to GOG again.
            game.AchievementsFetched = false;
            game.StatsFetched = false;
            if (token is not null)
            {
                game.Token = token;
                game.ExchangeFailedAt = null;
            }
        }
        finally
        {
            game.Gate.Release();
        }

        if (_connections.TryAdd(connection, game))
        {
            connection.Closed.Register(() => ScheduleSync(game));
        }

        if (token is not null && game.Ledger.HasPendingChanges)
        {
            ScheduleSync(game);
        }

        // Comet tells the SDK the overlay is up before answering auth. Goggles has no overlay; the
        // notification is sent because SDKs are known to work after it, not because it is true.
        await connection.SendAsync(new GalaxyMessage
        {
            Sort = CommunicationMessages.Sort,
            Type = (uint)MessageType.OverlayStateChangeNotification,
            Payload = new OverlayStateChangeNotification
            {
                OverlayState = OverlayStateChangeNotification.Types.OverlayState.Initialized,
            }.ToByteArray(),
        }, cancellationToken).ConfigureAwait(false);

        return new GalaxyMessage
        {
            Sort = CommunicationMessages.Sort,
            Type = (uint)MessageType.AuthInfoResponse,
            Payload = response.ToByteArray(),
        };
    }

    private async Task<GalaxyOutcome> AchievementsAsync(GameSession game, GalaxyMessage request, CancellationToken cancellationToken)
    {
        var body = GetUserAchievementsRequest.Parser.ParseFrom(request.Payload.Span);
        if (!IsSignedInUser(game, body.HasUserId ? body.UserId : null))
        {
            return new NoReply();
        }

        await game.Gate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            var ledger = game.Ledger!;
            if (!game.AchievementsFetched && await GetTokenAsync(game, cancellationToken).ConfigureAwait(false) is { } token)
            {
                try
                {
                    ledger.ReplaceAchievements(await _gameplay
                        .GetAchievementsAsync(game.ClientId, game.UserId, token, cancellationToken)
                        .ConfigureAwait(false));
                    game.AchievementsFetched = true;
                    await ledger.SaveAsync(cancellationToken).ConfigureAwait(false);
                }
                catch (Exception exception) when (exception is GogApiException or HttpRequestException)
                {
                    _log?.WriteLine($"Galaxy: client {game.ClientId}: could not fetch achievements, answering from the ledger: {exception.Message}");
                }
            }

            if (!ledger.HasAchievements)
            {
                // Nothing from GOG and nothing on disk: an empty list would tell the game there are none.
                return new NoReply();
            }

            var response = new GetUserAchievementsResponse { AchievementsMode = ledger.AchievementsMode, Language = Language };
            response.UserAchievements.AddRange(ledger.Achievements.Select(ToProto));
            return Reply(MessageType.GetUserAchievementsResponse, response);
        }
        finally
        {
            game.Gate.Release();
        }
    }

    private async Task<GalaxyOutcome> UnlockAsync(GameSession game, GalaxyMessage request, CancellationToken cancellationToken)
    {
        var body = UnlockUserAchievementRequest.Parser.ParseFrom(request.Payload.Span);
        var unlockedAt = body.HasTime && body.Time != 0
            ? DateTimeOffset.FromUnixTimeSeconds(body.Time)
            : _time.GetUtcNow();

        var changed = await ChangeLedgerAsync(game, ledger => ledger.Unlock(body.AchievementId, unlockedAt), cancellationToken)
            .ConfigureAwait(false);
        if (changed)
        {
            _log?.WriteLine($"Galaxy: client {game.ClientId}: unlocked achievement {body.AchievementId}");
            ScheduleSync(game);
        }

        return Reply(MessageType.UnlockUserAchievementResponse);
    }

    private async Task<GalaxyOutcome> ClearAsync(GameSession game, GalaxyMessage request, CancellationToken cancellationToken)
    {
        var body = ClearUserAchievementRequest.Parser.ParseFrom(request.Payload.Span);
        var changed = await ChangeLedgerAsync(game, ledger => ledger.Clear(body.AchievementId), cancellationToken)
            .ConfigureAwait(false);
        if (changed)
        {
            _log?.WriteLine($"Galaxy: client {game.ClientId}: cleared achievement {body.AchievementId}");
            ScheduleSync(game);
        }

        return Reply(MessageType.ClearUserAchievementResponse);
    }

    private async Task<GalaxyOutcome> StatsAsync(GameSession game, GalaxyMessage request, CancellationToken cancellationToken)
    {
        var body = GetUserStatsRequest.Parser.ParseFrom(request.Payload.Span);
        if (!IsSignedInUser(game, body.HasUserId ? body.UserId : null))
        {
            return new NoReply();
        }

        await game.Gate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            var ledger = game.Ledger!;
            if (!game.StatsFetched && await GetTokenAsync(game, cancellationToken).ConfigureAwait(false) is { } token)
            {
                try
                {
                    ledger.ReplaceStats(await _gameplay
                        .GetStatsAsync(game.ClientId, game.UserId, token, cancellationToken)
                        .ConfigureAwait(false));
                    game.StatsFetched = true;
                    await ledger.SaveAsync(cancellationToken).ConfigureAwait(false);
                }
                catch (Exception exception) when (exception is GogApiException or HttpRequestException)
                {
                    _log?.WriteLine($"Galaxy: client {game.ClientId}: could not fetch stats, answering from the ledger: {exception.Message}");
                }
            }

            if (!ledger.HasStats)
            {
                return new NoReply();
            }

            var response = new GetUserStatsResponse();
            response.UserStats.AddRange(ledger.Stats.Select(ToProto));
            return Reply(MessageType.GetUserStatsResponse, response);
        }
        finally
        {
            game.Gate.Release();
        }
    }

    private async Task<GalaxyOutcome> UpdateStatAsync(GameSession game, GalaxyMessage request, CancellationToken cancellationToken)
    {
        var body = UpdateUserStatRequest.Parser.ParseFrom(request.Payload.Span);
        var (type, value) = body.ValueType switch
        {
            ProtoValueType.Int => (GalaxyStatType.Int, (double)body.IntValue),
            ProtoValueType.Float => (GalaxyStatType.Float, body.FloatValue),
            ProtoValueType.Avgrate => (GalaxyStatType.AverageRate, body.FloatValue),
            _ => ((GalaxyStatType?)null, 0d),
        };

        if (type is { } known)
        {
            await ChangeLedgerAsync(game, ledger => ledger.UpdateStat(body.StatId, known, value), cancellationToken)
                .ConfigureAwait(false);
        }

        return Reply(MessageType.UpdateUserStatResponse);
    }

    private static async Task<bool> ChangeLedgerAsync(
        GameSession game,
        Func<GameplayLedger, bool> change,
        CancellationToken cancellationToken)
    {
        await game.Gate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            if (!change(game.Ledger!))
            {
                return false;
            }

            await game.Ledger!.SaveAsync(cancellationToken).ConfigureAwait(false);
            return true;
        }
        finally
        {
            game.Gate.Release();
        }
    }

    /// <summary>
    /// Starts sending the game's pending changes to GOG, unless that is already under way — then the
    /// running sync goes round once more when it finishes, so nothing recorded meanwhile is missed.
    /// </summary>
    private void ScheduleSync(GameSession game)
    {
        lock (game.SyncLock)
        {
            if (game.SyncRunning)
            {
                game.SyncAgain = true;
                return;
            }

            game.SyncRunning = true;
        }

        var sync = Task.Run(() => SyncLoopAsync(game));
        _syncs.TryAdd(sync, 0);
        sync.ContinueWith(finished => _syncs.TryRemove(finished, out _), TaskScheduler.Default);
    }

    private async Task SyncLoopAsync(GameSession game)
    {
        while (true)
        {
            try
            {
                await SyncAsync(game, _stopping.Token).ConfigureAwait(false);
            }
            catch (Exception exception) when (exception is not OperationCanceledException)
            {
                _log?.WriteLine($"Galaxy: client {game.ClientId}: sync failed: {exception.Message}");
            }
            catch (OperationCanceledException)
            {
                return;
            }

            lock (game.SyncLock)
            {
                if (!game.SyncAgain)
                {
                    game.SyncRunning = false;
                    return;
                }

                game.SyncAgain = false;
            }
        }
    }

    private async Task SyncAsync(GameSession game, CancellationToken cancellationToken)
    {
        IReadOnlyList<GalaxyAchievement> achievements;
        IReadOnlyList<GalaxyStat> stats;
        string? token;

        await game.Gate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            if (game.Ledger is not { HasPendingChanges: true } ledger)
            {
                return;
            }

            achievements = ledger.PendingAchievements();
            stats = ledger.PendingStats();
            token = await GetTokenAsync(game, cancellationToken).ConfigureAwait(false);
        }
        finally
        {
            game.Gate.Release();
        }

        if (token is null)
        {
            return;
        }

        var sentAchievements = new List<GalaxyAchievement>();
        var sentStats = new List<GalaxyStat>();
        try
        {
            foreach (var achievement in achievements)
            {
                if (await SendAsync(game, () => _gameplay.SetAchievementAsync(
                        game.ClientId, game.UserId, achievement.Id, achievement.UnlockedAt, token, cancellationToken)).ConfigureAwait(false))
                {
                    sentAchievements.Add(achievement);
                }
            }

            foreach (var stat in stats)
            {
                if (await SendAsync(game, () => _gameplay.UpdateStatAsync(
                        game.ClientId, game.UserId, stat, token, cancellationToken)).ConfigureAwait(false))
                {
                    sentStats.Add(stat);
                }
            }
        }
        catch (Exception exception) when (exception is HttpRequestException or GogApiException)
        {
            // Offline, or GOG is struggling: stop here and leave the rest pending for next time.
            _log?.WriteLine($"Galaxy: client {game.ClientId}: GOG did not take the changes, keeping them for later: {exception.Message}");
        }
        finally
        {
            if (sentAchievements.Count > 0 || sentStats.Count > 0)
            {
                await game.Gate.WaitAsync(CancellationToken.None).ConfigureAwait(false);
                try
                {
                    game.Ledger!.MarkSent(sentAchievements, sentStats);
                    await game.Ledger.SaveAsync(CancellationToken.None).ConfigureAwait(false);
                }
                finally
                {
                    game.Gate.Release();
                }

                _log?.WriteLine($"Galaxy: client {game.ClientId}: sent {sentAchievements.Count} achievement(s) and {sentStats.Count} stat(s) to GOG");
            }
        }
    }

    /// <summary>
    /// Sends one change. True if GOG took it — or refused it for good (an id it does not know), since
    /// retrying that forever would block nothing but would never succeed either. A rejected token or a
    /// transient failure throws, ending this sync with the change still pending.
    /// </summary>
    private async Task<bool> SendAsync(GameSession game, Func<Task> send)
    {
        try
        {
            await send().ConfigureAwait(false);
            return true;
        }
        catch (GogApiException exception) when (exception.StatusCode == HttpStatusCode.Unauthorized)
        {
            game.Token = null;
            throw;
        }
        catch (GogApiException exception) when (exception.StatusCode is { } status
                                                 && (int)status is >= 400 and < 500
                                                 && status is not (HttpStatusCode.RequestTimeout or HttpStatusCode.TooManyRequests))
        {
            _log?.WriteLine($"Galaxy: client {game.ClientId}: GOG refused a change, dropping it: {exception.Message}");
            return true;
        }
    }

    /// <summary>
    /// The game's access token, renewed when close to expiry; null while offline. Call holding the
    /// game's gate. A failed exchange is not retried for a minute.
    /// </summary>
    private async Task<string?> GetTokenAsync(GameSession game, CancellationToken cancellationToken)
    {
        var now = _time.GetUtcNow();
        if (game.Token is { } current && !current.IsExpired(now, TokenSkew))
        {
            return current.AccessToken;
        }

        if (game.ClientSecret is null || (game.ExchangeFailedAt is { } failed && now - failed < ExchangeRetryDelay))
        {
            return null;
        }

        try
        {
            game.Token = await _auth
                .GetTokenForClientAsync(game.ClientId, game.ClientSecret, game.OpenId, cancellationToken)
                .ConfigureAwait(false);
            game.ExchangeFailedAt = null;
            return game.Token.AccessToken;
        }
        catch (Exception exception) when (exception is GogAuthException or HttpRequestException)
        {
            game.Token = null;
            game.ExchangeFailedAt = now;
            _log?.WriteLine($"Galaxy: client {game.ClientId}: could not renew the game's token: {exception.Message}");
            return null;
        }
    }

    /// <summary>
    /// Requests name a user. Only the signed-in one is answered for: an SDK can also ask about
    /// friends, and that is not something the ledger knows.
    /// </summary>
    private static bool IsSignedInUser(GameSession game, ulong? requested) =>
        requested is null or 0 || requested == (UserIdKind | game.UserId);

    private static GalaxyMessage Reply(MessageType type, IMessage? body = null) => new()
    {
        Sort = CommunicationMessages.Sort,
        Type = (uint)type,
        Payload = body?.ToByteArray() ?? ReadOnlyMemory<byte>.Empty,
    };

    private static GetUserAchievementsResponse.Types.UserAchievement ToProto(GalaxyAchievement achievement)
    {
        var proto = new GetUserAchievementsResponse.Types.UserAchievement
        {
            AchievementId = achievement.Id,
            Key = achievement.Key,
            Name = achievement.Name,
            Description = achievement.Description,
            ImageUrlLocked = achievement.ImageUrlLocked,
            ImageUrlUnlocked = achievement.ImageUrlUnlocked,
            VisibleWhileLocked = achievement.VisibleWhileLocked,
            Rarity = achievement.Rarity,
            RarityLevelDescription = achievement.RarityLevelDescription,
            RarityLevelSlug = achievement.RarityLevelSlug,
        };

        if (achievement.UnlockedAt is { } unlockedAt)
        {
            proto.UnlockTime = (uint)unlockedAt.ToUnixTimeSeconds();
        }

        return proto;
    }

    private static GetUserStatsResponse.Types.UserStat ToProto(GalaxyStat stat)
    {
        var proto = new GetUserStatsResponse.Types.UserStat
        {
            StatId = stat.Id,
            Key = stat.Key,
            IncrementOnly = stat.IncrementOnly,
        };

        if (stat.Window is { } window)
        {
            proto.WindowSize = window;
        }

        if (stat.Type == GalaxyStatType.Int)
        {
            proto.ValueType = ProtoValueType.Int;
            proto.IntValue = (int)stat.Value;
            if (stat.DefaultValue is { } defaultValue)
            {
                proto.IntDefaultValue = (int)defaultValue;
            }

            if (stat.MinValue is { } min)
            {
                proto.IntMinValue = (int)min;
            }

            if (stat.MaxValue is { } max)
            {
                proto.IntMaxValue = (int)max;
            }

            if (stat.MaxChange is { } maxChange)
            {
                proto.IntMaxChange = (int)maxChange;
            }

        }
        else
        {
            proto.ValueType = stat.Type == GalaxyStatType.AverageRate
                ? ProtoValueType.Avgrate
                : ProtoValueType.Float;
            proto.FloatValue = (float)stat.Value;
            if (stat.DefaultValue is { } defaultValue)
            {
                proto.FloatDefaultValue = (float)defaultValue;
            }

            if (stat.MinValue is { } min)
            {
                proto.FloatMinValue = (float)min;
            }

            if (stat.MaxValue is { } max)
            {
                proto.FloatMaxValue = (float)max;
            }

            if (stat.MaxChange is { } maxChange)
            {
                proto.FloatMaxChange = (float)maxChange;
            }
        }

        return proto;
    }

    /// <summary>Who is signed in, fetched once per handler; a failed fetch is retried next time.</summary>
    private async Task<SignedInUser> GetUserAsync(CancellationToken cancellationToken)
    {
        if (_user is { } cached)
        {
            return cached;
        }

        await _userGate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            if (_user is null)
            {
                var data = await _embed.GetUserDataAsync(cancellationToken).ConfigureAwait(false);
                if (!ulong.TryParse(data.GalaxyUserId, out var galaxyUserId))
                {
                    throw new GogApiException("userData.json carried no usable galaxyUserId.");
                }

                _user = new SignedInUser(galaxyUserId, data.Username ?? "");
            }

            return _user;
        }
        finally
        {
            _userGate.Release();
        }
    }

    private sealed record SignedInUser(ulong GalaxyUserId, string UserName);

    /// <summary>
    /// One game, by client id, for as long as the handler lives — shared by every connection the game
    /// opens, so two connections cannot keep two copies of its ledger.
    /// </summary>
    private sealed class GameSession(string clientId, ulong userId)
    {
        public string ClientId { get; } = clientId;

        public ulong UserId { get; } = userId;

        /// <summary>Guards everything below except the sync flags.</summary>
        public SemaphoreSlim Gate { get; } = new(1, 1);

        public string? ClientSecret { get; set; }

        public bool OpenId { get; set; }

        public TokenSet? Token { get; set; }

        public DateTimeOffset? ExchangeFailedAt { get; set; }

        public GameplayLedger? Ledger { get; set; }

        public bool AchievementsFetched { get; set; }

        public bool StatsFetched { get; set; }

        public Lock SyncLock { get; } = new();

        public bool SyncRunning { get; set; }

        public bool SyncAgain { get; set; }
    }
}
