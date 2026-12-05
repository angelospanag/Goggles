using System.Net;
using System.Text.Json;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Gameplay;
using Goggles.Core.Playtime;

namespace Goggles.Core.Tests.Playtime;

public sealed class PlaytimeReporterTests : IDisposable
{
    private const long ProductId = 1136126792;

    private static readonly DateTimeOffset Start = new(2026, 12, 5, 10, 0, 0, TimeSpan.Zero);

    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-playtime").FullName;
    private readonly List<(Uri Uri, JsonElement Body)> _posts = [];
    private HttpStatusCode _status = HttpStatusCode.Created;
    private bool _offline;

    public void Dispose() => Directory.Delete(_directory, recursive: true);

    [Fact]
    public async Task A_session_is_posted_with_its_start_and_whole_minutes()
    {
        var minutes = await Reporter("48485266454929432").RecordAsync(ProductId, Start, Start.AddMinutes(12.9), TestContext.Current.CancellationToken);

        Assert.Equal(12, minutes);
        var (uri, body) = Assert.Single(_posts);
        Assert.Equal($"https://gameplay.gog.com/games/{ProductId}/users/48485266454929432/sessions", uri.ToString());
        Assert.Equal(Start.ToUnixTimeSeconds(), body.GetProperty("session_date").GetInt64());
        Assert.Equal(12, body.GetProperty("time").GetInt32());
    }

    [Fact]
    public async Task A_session_under_a_minute_is_not_reported()
    {
        Assert.Equal(0, await Reporter("1").RecordAsync(ProductId, Start, Start.AddSeconds(59), TestContext.Current.CancellationToken));
        Assert.Empty(_posts);
    }

    [Fact]
    public async Task A_session_played_offline_goes_out_with_the_next_flush()
    {
        var reporter = Reporter("1");
        _offline = true;
        await reporter.RecordAsync(ProductId, Start, Start.AddMinutes(30), TestContext.Current.CancellationToken);
        Assert.Empty(_posts);

        _offline = false;
        Assert.Equal(1, await reporter.FlushAsync(TestContext.Current.CancellationToken));
        Assert.Equal(30, Assert.Single(_posts).Body.GetProperty("time").GetInt32());
        Assert.Equal(0, await reporter.FlushAsync(TestContext.Current.CancellationToken));
    }

    [Fact]
    public async Task A_session_GOG_refuses_outright_is_dropped_rather_than_retried_forever()
    {
        var reporter = Reporter("1");
        _status = HttpStatusCode.BadRequest;
        await reporter.RecordAsync(ProductId, Start, Start.AddMinutes(5), TestContext.Current.CancellationToken);

        _status = HttpStatusCode.Created;
        _posts.Clear();
        Assert.Equal(0, await reporter.FlushAsync(TestContext.Current.CancellationToken));
        Assert.Empty(_posts);
    }

    [Fact]
    public async Task A_server_error_keeps_the_session_for_later()
    {
        var reporter = Reporter("1");
        _status = HttpStatusCode.ServiceUnavailable;
        await reporter.RecordAsync(ProductId, Start, Start.AddMinutes(5), TestContext.Current.CancellationToken);

        _status = HttpStatusCode.Created;
        Assert.Equal(1, await reporter.FlushAsync(TestContext.Current.CancellationToken));
    }

    [Fact]
    public async Task Another_account_never_receives_the_last_ones_sessions()
    {
        _offline = true;
        await Reporter("1").RecordAsync(ProductId, Start, Start.AddMinutes(5), TestContext.Current.CancellationToken);
        _offline = false;

        Assert.Equal(0, await Reporter("2").FlushAsync(TestContext.Current.CancellationToken));
        Assert.Empty(_posts);
        Assert.Equal(1, await Reporter("1").FlushAsync(TestContext.Current.CancellationToken));
    }

    private PlaytimeReporter Reporter(string userId)
    {
        var handler = new StubHttpMessageHandler((request, _) =>
        {
            if (_offline)
            {
                throw new HttpRequestException("offline");
            }

            using var body = JsonDocument.Parse(request.Content!.ReadAsStringAsync().GetAwaiter().GetResult());
            _posts.Add((request.RequestUri!, body.RootElement.Clone()));
            return new HttpResponseMessage(_status);
        });

        var tokens = new InMemoryTokenStore(new TokenSet
        {
            AccessToken = "a",
            RefreshToken = "r",
            ExpiresAt = DateTimeOffset.UtcNow.AddHours(1),
            UserId = userId,
        });
        return new PlaytimeReporter(new GameplayClient(new HttpClient(handler)), tokens, Path.Combine(_directory, "playtime.json"));
    }
}
