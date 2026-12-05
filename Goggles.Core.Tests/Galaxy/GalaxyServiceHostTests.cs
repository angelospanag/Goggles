using System.Net;
using System.Net.Sockets;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Embed;
using Goggles.Core.Api.Gameplay;
using Goggles.Core.Galaxy;

namespace Goggles.Core.Tests.Galaxy;

public sealed class GalaxyServiceHostTests : IDisposable
{
    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-galaxy-host").FullName;
    private readonly HttpClient _http = new(new StubHttpMessageHandler("{}", HttpStatusCode.NotFound));

    public void Dispose()
    {
        _http.Dispose();
        Directory.Delete(_directory, recursive: true);
    }

    [Fact]
    public async Task Starting_twice_keeps_the_one_service()
    {
        await using var host = CreateHost(port: 0);

        Assert.Equal(GalaxyServiceState.Running, await host.EnsureStartedAsync(TestContext.Current.CancellationToken));
        var endpoint = host.LocalEndpoint;
        Assert.Equal(GalaxyServiceState.Running, await host.EnsureStartedAsync(TestContext.Current.CancellationToken));

        Assert.Equal(endpoint, host.LocalEndpoint);
    }

    [Fact]
    public async Task A_port_someone_else_holds_is_reported_rather_than_thrown()
    {
        var galaxy = new TcpListener(IPAddress.Loopback, 0);
        galaxy.Start();
        try
        {
            await using var host = CreateHost(((IPEndPoint)galaxy.LocalEndpoint).Port);

            Assert.Equal(GalaxyServiceState.PortInUse, await host.EnsureStartedAsync(TestContext.Current.CancellationToken));
            Assert.Null(host.LocalEndpoint);
        }
        finally
        {
            galaxy.Stop();
        }
    }

    [Fact]
    public async Task A_stopped_service_closes_its_port_and_can_start_again()
    {
        await using var host = CreateHost(port: 0);
        await host.EnsureStartedAsync(TestContext.Current.CancellationToken);
        var endpoint = host.LocalEndpoint!;

        await host.StopAsync();

        Assert.Equal(GalaxyServiceState.Stopped, host.State);
        using var game = new TcpClient();
        await Assert.ThrowsAnyAsync<SocketException>(() => game.ConnectAsync(endpoint, TestContext.Current.CancellationToken).AsTask());
        Assert.Equal(GalaxyServiceState.Running, await host.EnsureStartedAsync(TestContext.Current.CancellationToken));
    }

    [Fact]
    public async Task The_log_records_where_it_listens_and_what_games_send()
    {
        var logPath = Path.Combine(_directory, "logs", "galaxy.log");
        await using (var host = CreateHost(port: 0, logPath))
        {
            await host.EnsureStartedAsync(TestContext.Current.CancellationToken);
            using var game = new TcpClient();
            await game.ConnectAsync(host.LocalEndpoint!, TestContext.Current.CancellationToken);
            await GalaxyFraming.WriteAsync(game.GetStream(), new GalaxyMessage
            {
                Sort = CommunicationMessages.Sort,
                Type = 31, // GET_LEADERBOARDS_REQUEST: unanswered, and needs no sign-in to log
                Sequence = 1,
            }, TestContext.Current.CancellationToken);

            var log = await WaitForLogAsync(logPath, "-> (no answer)");
            Assert.Contains("Listening on 127.0.0.1:", log, StringComparison.Ordinal);
            Assert.Contains("<- GET_LEADERBOARDS_REQUEST", log, StringComparison.Ordinal);
        }
    }

    /// <summary>The service reads on its own schedule, so the test waits for the line it expects.</summary>
    private static async Task<string> WaitForLogAsync(string path, string expected)
    {
        using var timeout = CancellationTokenSource.CreateLinkedTokenSource(TestContext.Current.CancellationToken);
        timeout.CancelAfter(TimeSpan.FromSeconds(5));
        while (true)
        {
            // Shared for writing: the host still has the log open.
            await using var stream = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
            var log = await new StreamReader(stream).ReadToEndAsync(timeout.Token);
            if (log.Contains(expected, StringComparison.Ordinal))
            {
                return log;
            }

            await Task.Delay(10, timeout.Token);
        }
    }

    private GalaxyServiceHost CreateHost(int port, string? logPath = null)
    {
        var auth = new AuthService(_http, new InMemoryTokenStore(null));
        return new GalaxyServiceHost(
            auth,
            new EmbedClient(_http),
            new GalaxyGameplayClient(_http),
            logPath,
            port,
            Path.Combine(_directory, "gameplay"));
    }
}
