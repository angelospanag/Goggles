using System.Globalization;
using System.Net;
using System.Text.Json;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Gameplay;

namespace Goggles.Core.Playtime;

/// <summary>
/// Tells GOG how long a game was played, so time played through Goggles counts on the user's GOG
/// profile as it does through Galaxy. GOG keeps playtime but never measures it: the launcher reports
/// each session after the game exits.
/// </summary>
/// <remarks>
/// Sessions are queued on disk before they are sent and removed once GOG takes them, so one played
/// offline — or that GOG refused for a moment — goes out with the next one, or at the next start.
/// Each is kept with the user who played it, so a different account signed in later never receives
/// it. Sessions under a minute are not reported, as Heroic does not report them: GOG counts whole
/// minutes.
/// </remarks>
public sealed class PlaytimeReporter
{
    private static readonly JsonSerializerOptions JsonOptions = new() { PropertyNamingPolicy = JsonNamingPolicy.CamelCase };

    private readonly GameplayClient _gameplay;
    private readonly ITokenStore _tokens;
    private readonly SemaphoreSlim _gate = new(1, 1);

    public PlaytimeReporter(GameplayClient gameplay, ITokenStore tokens, string? path = null)
    {
        _gameplay = gameplay;
        _tokens = tokens;
        Path = path ?? DefaultPath();
    }

    /// <summary>The queue of sessions GOG has not taken yet.</summary>
    public string Path { get; }

    public static string DefaultPath() => System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "playtime.json");

    /// <summary>Queues a session and tries to send everything queued for the signed-in user.</summary>
    /// <returns>The minutes recorded; 0 when the session was too short to report or nobody is signed in.</returns>
    public async Task<int> RecordAsync(
        long productId,
        DateTimeOffset startedAt,
        DateTimeOffset endedAt,
        CancellationToken cancellationToken = default)
    {
        var minutes = (int)Math.Floor((endedAt - startedAt).TotalMinutes);
        if (minutes < 1 || await SignedInUserAsync(cancellationToken).ConfigureAwait(false) is not { } userId)
        {
            return 0;
        }

        await _gate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            var queue = Load();
            queue.Add(new PendingSession(userId, productId, startedAt.ToUnixTimeSeconds(), minutes));
            Save(queue);
        }
        finally
        {
            _gate.Release();
        }

        await FlushAsync(cancellationToken).ConfigureAwait(false);
        return minutes;
    }

    /// <summary>
    /// Sends the signed-in user's queued sessions. One GOG refuses for good (a 4xx other than an
    /// expired sign-in or rate limiting) is dropped, since it will never be taken; anything else stays
    /// for the next try. Returns how many were sent.
    /// </summary>
    public async Task<int> FlushAsync(CancellationToken cancellationToken = default)
    {
        if (await SignedInUserAsync(cancellationToken).ConfigureAwait(false) is not { } userId)
        {
            return 0;
        }

        await _gate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            var queue = Load();
            var sent = 0;
            foreach (var session in queue.Where(session => session.UserId == userId).ToList())
            {
                try
                {
                    await _gameplay.PostSessionAsync(
                            session.ProductId, userId, DateTimeOffset.FromUnixTimeSeconds(session.StartedAt), session.Minutes,
                            cancellationToken)
                        .ConfigureAwait(false);
                    queue.Remove(session);
                    sent++;
                }
                catch (GogApiException exception) when (IsPermanent(exception.StatusCode))
                {
                    queue.Remove(session);
                }
                catch (Exception exception) when (exception is GogApiException or GogAuthException or HttpRequestException)
                {
                    // Offline, or GOG is struggling: stop here and keep the rest for next time.
                    break;
                }
                finally
                {
                    Save(queue);
                }
            }

            return sent;
        }
        finally
        {
            _gate.Release();
        }
    }

    private static bool IsPermanent(HttpStatusCode? status) =>
        status is { } code && (int)code is >= 400 and < 500 &&
        code is not (HttpStatusCode.Unauthorized or HttpStatusCode.TooManyRequests or HttpStatusCode.RequestTimeout);

    /// <summary>From the stored tokens, so recording works offline.</summary>
    private async Task<long?> SignedInUserAsync(CancellationToken cancellationToken) =>
        await _tokens.LoadAsync(cancellationToken).ConfigureAwait(false) is { UserId: { } raw } &&
        long.TryParse(raw, NumberStyles.None, CultureInfo.InvariantCulture, out var userId)
            ? userId
            : null;

    private List<PendingSession> Load()
    {
        try
        {
            return File.Exists(Path)
                ? JsonSerializer.Deserialize<List<PendingSession>>(File.ReadAllText(Path), JsonOptions) ?? []
                : [];
        }
        catch (Exception exception) when (exception is JsonException or IOException or UnauthorizedAccessException)
        {
            return [];
        }
    }

    private void Save(List<PendingSession> queue)
    {
        Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
        var temporary = Path + ".tmp";
        File.WriteAllText(temporary, JsonSerializer.Serialize(queue, JsonOptions));
        File.Move(temporary, Path, overwrite: true);
    }

    private sealed record PendingSession(long UserId, long ProductId, long StartedAt, int Minutes);
}
