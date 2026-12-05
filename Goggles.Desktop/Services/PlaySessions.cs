using System.Diagnostics;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Playtime;
using Goggles.Core.Saves;

namespace Goggles.Desktop.Services;

/// <summary>
/// Watches each game Goggles starts until it exits, then reports the session's playtime to GOG and
/// syncs its cloud saves. Owned by the library screen, so both happen whether or not the game's page
/// is still open.
/// </summary>
/// <remarks>
/// The process watched is the one <see cref="Core.Launching.GameLauncher"/> returns: the game itself,
/// <c>open -W</c> for a macOS bundle, or CrossOver's <c>wine</c> wrapper — each lasts as long as the
/// game. One session per game at a time: pressing Play on a game already running only brings it to
/// the front, and counting that as a second session would count the same minutes twice.
/// </remarks>
public sealed class PlaySessions(PlaytimeReporter playtime, CloudSaves cloudSaves, TimeProvider? time = null)
{
    private readonly TimeProvider _time = time ?? TimeProvider.System;
    private readonly HashSet<long> _running = [];

    /// <summary>Raised on the UI thread after a game exits and its session has been handled.</summary>
    public event EventHandler<long>? Ended;

    public bool IsRunning(long productId) => _running.Contains(productId);

    /// <summary>Takes ownership of <paramref name="game"/>. Call from the UI thread.</summary>
    public void Watch(long productId, Process game, SaveSyncRequest? saves)
    {
        if (!_running.Add(productId))
        {
            game.Dispose();
            return;
        }

        _ = WatchAsync(productId, game, saves);
    }

    private async Task WatchAsync(long productId, Process game, SaveSyncRequest? saves)
    {
        var startedAt = _time.GetUtcNow();
        if (saves is not null)
        {
            cloudSaves.For(productId).Status = "Saves sync when the game quits";
        }

        try
        {
            using (game)
            {
                try
                {
                    await game.WaitForExitAsync();
                }
                catch (InvalidOperationException)
                {
                    // Not a process that can be waited on after all; end the session now rather than never.
                }
            }

            try
            {
                await playtime.RecordAsync(productId, startedAt, _time.GetUtcNow());
            }
            catch (Exception exception) when (exception is GogApiException or GogAuthException or HttpRequestException
                                                  or IOException or UnauthorizedAccessException)
            {
                // Queued on disk before sending, so a failure here only delays the report.
            }

            if (saves is not null)
            {
                await cloudSaves.SyncAsync(productId, saves);
            }
        }
        finally
        {
            _running.Remove(productId);
            Ended?.Invoke(this, productId);
        }
    }
}
