using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Embed;
using Goggles.Core.Api.Gameplay;

namespace Goggles.Core.Galaxy;

/// <summary>Whether the <see cref="GalaxyServiceHost"/> is answering games.</summary>
public enum GalaxyServiceState
{
    Stopped,
    Running,

    /// <summary>Something else holds the port — normally GOG Galaxy or Comet, which then answers the game instead.</summary>
    PortInUse,
}

/// <summary>
/// Runs the <see cref="CommunicationService"/> for an app: started on demand before a game is launched,
/// then left running until the app quits or the user signs out.
/// </summary>
/// <remarks>
/// <para>
/// Not stopped when the game exits, because Goggles usually cannot tell when that is: a macOS bundle is
/// handed to <c>open</c>, which returns at once, and a runner hands the game on to Wine. Galaxy's own
/// service runs the whole time Galaxy does, and a listening loopback socket costs nothing.
/// </para>
/// <para>
/// Started lazily rather than with the app so that Goggles does not take the port from Galaxy or Comet
/// for someone who never plays through it. A port already in use is not an error: the game is then
/// answered by whichever of them holds it, and <see cref="EnsureStartedAsync"/> tries again next launch.
/// </para>
/// </remarks>
public sealed class GalaxyServiceHost : IAsyncDisposable
{
    private readonly AuthService _auth;
    private readonly EmbedClient _embed;
    private readonly GalaxyGameplayClient _gameplay;
    private readonly string? _ledgerRoot;
    private readonly int _port;
    private readonly string? _logPath;
    private readonly TimeProvider _time;
    private readonly SemaphoreSlim _gate = new(1, 1);
    private CommunicationService? _service;
    private CommunicationHandler? _handler;
    private TextWriter? _log;

    public GalaxyServiceHost(
        AuthService auth,
        EmbedClient embed,
        GalaxyGameplayClient gameplay,
        string? logPath = null,
        int port = CommunicationService.DefaultPort,
        string? ledgerRoot = null,
        TimeProvider? timeProvider = null)
    {
        _auth = auth;
        _embed = embed;
        _gameplay = gameplay;
        _ledgerRoot = ledgerRoot;
        _logPath = logPath;
        _port = port;
        _time = timeProvider ?? TimeProvider.System;
    }

    public GalaxyServiceState State { get; private set; } = GalaxyServiceState.Stopped;

    /// <summary>Where the service listens while running; useful when constructed with port 0.</summary>
    public System.Net.IPEndPoint? LocalEndpoint => _service?.LocalEndpoint;

    public static string DefaultLogPath() => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "logs",
        "galaxy.log");

    /// <summary>
    /// Starts the service unless it is already running; returns whether it now is. Safe to call before
    /// every launch, from any thread.
    /// </summary>
    public async Task<GalaxyServiceState> EnsureStartedAsync(CancellationToken cancellationToken = default)
    {
        await _gate.WaitAsync(cancellationToken).ConfigureAwait(false);
        try
        {
            if (State == GalaxyServiceState.Running)
            {
                return State;
            }

            // Opened once per host and replaced each run of the app, so it never grows without bound.
            _log ??= OpenLog();
            _handler = new CommunicationHandler(_auth, _embed, _gameplay, _ledgerRoot, _log, _time);
            var service = new CommunicationService(LoggingHandler(_handler, _log, _time), _port, _log);
            try
            {
                service.Start();
            }
            catch (Exception exception) when (exception is InvalidOperationException or System.Net.Sockets.SocketException)
            {
                // Never a reason not to launch the game: it just runs without anyone to report to.
                var portInUse = exception is InvalidOperationException;
                _log?.WriteLine(portInUse
                    ? $"{_time.GetUtcNow():u} {exception.Message} Games will be answered by that instead."
                    : $"{_time.GetUtcNow():u} Could not start the service: {exception.Message}");
                await service.DisposeAsync().ConfigureAwait(false);
                await _handler.DisposeAsync().ConfigureAwait(false);
                _handler = null;
                return State = portInUse ? GalaxyServiceState.PortInUse : GalaxyServiceState.Stopped;
            }

            _service = service;
            _log?.WriteLine($"{_time.GetUtcNow():u} Listening on {service.LocalEndpoint}");
            return State = GalaxyServiceState.Running;
        }
        finally
        {
            _gate.Release();
        }
    }

    /// <summary>
    /// Waits, for at most <paramref name="timeout"/>, for achievement and stat changes on their way
    /// to GOG. Returns at once when the service is not running.
    /// </summary>
    public Task WaitForPendingChangesAsync(TimeSpan timeout, CancellationToken cancellationToken = default) =>
        _handler is { } handler ? handler.WaitForSyncsAsync(timeout, cancellationToken) : Task.CompletedTask;

    /// <summary>
    /// Stops answering games, letting changes already on their way to GOG finish briefly. Call on
    /// sign-out: the handler remembers who is signed in, and the next account must not inherit that.
    /// </summary>
    public async Task StopAsync()
    {
        await _gate.WaitAsync().ConfigureAwait(false);
        try
        {
            // The service first, so no game can start a new change while the handler winds down.
            if (_service is not null)
            {
                await _service.DisposeAsync().ConfigureAwait(false);
                _service = null;
            }

            if (_handler is not null)
            {
                await _handler.DisposeAsync().ConfigureAwait(false);
                _handler = null;
            }

            State = GalaxyServiceState.Stopped;
        }
        finally
        {
            _gate.Release();
        }
    }

    public async ValueTask DisposeAsync()
    {
        await StopAsync().ConfigureAwait(false);
        if (_log is not null)
        {
            await _log.DisposeAsync().ConfigureAwait(false);
            _log = null;
        }

        _gate.Dispose();
    }

    private TextWriter? OpenLog()
    {
        if (_logPath is null)
        {
            return null;
        }

        try
        {
            Directory.CreateDirectory(Path.GetDirectoryName(_logPath)!);
            return TextWriter.Synchronized(new StreamWriter(_logPath, append: false) { AutoFlush = true });
        }
        catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
        {
            // A log is a convenience; failing to open one must not stop games from being answered.
            return null;
        }
    }

    /// <summary>Logs each message and what it got, the way <c>galaxy-service</c> prints them; credentials are redacted.</summary>
    private static GalaxyMessageHandler LoggingHandler(CommunicationHandler handler, TextWriter? log, TimeProvider time)
    {
        if (log is null)
        {
            return handler.HandleAsync;
        }

        return async (connection, message, cancellationToken) =>
        {
            log.WriteLine($"{time.GetUtcNow():u} [{connection.Id}] <- {CommunicationMessages.Describe(message)}");
            var outcome = await handler.HandleAsync(connection, message, cancellationToken).ConfigureAwait(false);
            log.WriteLine(outcome switch
            {
                GalaxyMessage reply => $"{time.GetUtcNow():u} [{connection.Id}] -> {CommunicationMessages.Describe(reply)}",
                RefuseConnection refusal => $"{time.GetUtcNow():u} [{connection.Id}] -> (closing: {refusal.Reason})",
                _ => $"{time.GetUtcNow():u} [{connection.Id}] -> (no answer)",
            });
            return outcome;
        };
    }
}
