using System.Globalization;
using System.Net.Http.Headers;
using System.Net.Http.Json;
using System.Text.Json;
using Goggles.Core.Api.Gameplay.Models;

namespace Goggles.Core.Api.Gameplay;

/// <summary>
/// <c>gameplay.gog.com</c> as a game's Galaxy SDK uses it: addressed by the game's own client id and
/// signed with the game's own token, which is what lets an unlock be written. Shapes follow Comet
/// (imLinguin/comet), which is how Heroic does this; <see cref="GameplayClient"/> is the read-only view
/// the app uses with Galaxy's token.
/// </summary>
/// <remarks>
/// The <see cref="HttpClient"/> must not go through <see cref="Auth.GogAuthHandler"/>: that handler
/// would replace the game's token with Galaxy's, and Galaxy's is not the one GOG accepts writes from.
/// </remarks>
public sealed class GalaxyGameplayClient
{
    private const int MaxPages = 20;

    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
        PropertyNameCaseInsensitive = true,

        // The default encoder writes the "+" of a date's offset as \u002B. Valid JSON, but this host is
        // undocumented, so it is sent byte for byte as Comet sends it. Nothing here is embedded in HTML.
        Encoder = System.Text.Encodings.Web.JavaScriptEncoder.UnsafeRelaxedJsonEscaping,
    };

    private readonly HttpClient _http;

    public GalaxyGameplayClient(HttpClient http) => _http = http;

    public async Task<GalaxyAchievements> GetAchievementsAsync(
        string clientId,
        ulong userId,
        string accessToken,
        CancellationToken cancellationToken = default)
    {
        var items = new List<GalaxyAchievement>();
        var mode = "";
        string? pageToken = null;

        for (var page = 0; page < MaxPages; page++)
        {
            var query = string.IsNullOrEmpty(pageToken) ? "" : $"?page_token={Uri.EscapeDataString(pageToken)}";
            var raw = await GetAsync<RawAchievementsPage>(
                Path(clientId, userId, "achievements") + query, accessToken, cancellationToken).ConfigureAwait(false);

            mode = raw.AchievementsMode ?? mode;
            items.AddRange(raw.Items.Select(Map));

            // As with GameplayClient: page_token can be a non-empty sentinel on the last page.
            if (string.IsNullOrEmpty(raw.PageToken) || items.Count >= raw.TotalCount)
            {
                break;
            }

            pageToken = raw.PageToken;
        }

        return new GalaxyAchievements { Mode = mode, Items = items };
    }

    public async Task<IReadOnlyList<GalaxyStat>> GetStatsAsync(
        string clientId,
        ulong userId,
        string accessToken,
        CancellationToken cancellationToken = default)
    {
        var raw = await GetAsync<RawStatsPage>(Path(clientId, userId, "stats"), accessToken, cancellationToken)
            .ConfigureAwait(false);
        return raw.Items.Select(Map).ToList();
    }

    /// <summary>Records an unlock at <paramref name="unlockedAt"/>, or clears one when it is null.</summary>
    public Task SetAchievementAsync(
        string clientId,
        ulong userId,
        ulong achievementId,
        DateTimeOffset? unlockedAt,
        string accessToken,
        CancellationToken cancellationToken = default)
    {
        // Sent with an offset colon (2026-12-05T10:00:00+00:00), as Comet sends it — although GOG's own
        // responses leave the colon out.
        var body = new Dictionary<string, string?>
        {
            ["date_unlocked"] = unlockedAt?.ToUniversalTime().ToString("yyyy-MM-dd'T'HH:mm:sszzz", CultureInfo.InvariantCulture),
        };
        return PostAsync(Path(clientId, userId, $"achievements/{achievementId}"), accessToken, body, cancellationToken);
    }

    public Task UpdateStatAsync(
        string clientId,
        ulong userId,
        GalaxyStat stat,
        string accessToken,
        CancellationToken cancellationToken = default)
    {
        object value = stat.Type == GalaxyStatType.Int ? (int)stat.Value : (float)stat.Value;
        return PostAsync(
            Path(clientId, userId, $"stats/{stat.Id}"),
            accessToken,
            new Dictionary<string, object> { ["value"] = value },
            cancellationToken);
    }

    private static string Path(string clientId, ulong userId, string rest) =>
        $"clients/{Uri.EscapeDataString(clientId)}/users/{userId}/{rest}";

    private async Task<T> GetAsync<T>(string path, string accessToken, CancellationToken cancellationToken)
    {
        using var response = await SendAsync(HttpMethod.Get, path, accessToken, null, cancellationToken)
            .ConfigureAwait(false);
        try
        {
            return await response.Content.ReadFromJsonAsync<T>(JsonOptions, cancellationToken).ConfigureAwait(false)
                   ?? throw new GogApiException($"GOG returned an empty body for {path}.");
        }
        catch (JsonException exception)
        {
            throw new GogApiException(
                $"GET {path} returned a body that could not be read as {typeof(T).Name}: {exception.Message}");
        }
    }

    /// <summary>A write: what GOG answers with is not needed, only that it succeeded.</summary>
    private async Task PostAsync(string path, string accessToken, object body, CancellationToken cancellationToken)
    {
        using var response = await SendAsync(HttpMethod.Post, path, accessToken, body, cancellationToken)
            .ConfigureAwait(false);
    }

    private async Task<HttpResponseMessage> SendAsync(
        HttpMethod method,
        string path,
        string accessToken,
        object? body,
        CancellationToken cancellationToken)
    {
        using var request = new HttpRequestMessage(method, new Uri(GogHosts.Gameplay, path));
        request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", accessToken);
        if (body is not null)
        {
            request.Content = JsonContent.Create(body, options: JsonOptions);
        }

        var response = await _http.SendAsync(request, cancellationToken).ConfigureAwait(false);
        if (response.IsSuccessStatusCode)
        {
            return response;
        }

        using (response)
        {
            var text = await response.Content.ReadAsStringAsync(cancellationToken).ConfigureAwait(false);
            throw new GogApiException(
                $"{method} {request.RequestUri} failed ({(int)response.StatusCode} {response.ReasonPhrase}).",
                response.StatusCode,
                text);
        }
    }

    private static GalaxyAchievement Map(RawAchievement raw)
    {
        DateTimeOffset? unlockedAt = null;
        if (!string.IsNullOrEmpty(raw.DateUnlocked)
            && DateTimeOffset.TryParse(raw.DateUnlocked, CultureInfo.InvariantCulture, DateTimeStyles.None, out var parsed))
        {
            unlockedAt = parsed;
        }

        return new GalaxyAchievement
        {
            Id = ParseId(raw.AchievementId, "achievement_id"),
            Key = raw.AchievementKey ?? "",
            Name = raw.Name ?? "",
            Description = raw.Description ?? "",
            ImageUrlLocked = raw.ImageUrlLocked ?? "",
            ImageUrlUnlocked = raw.ImageUrlUnlocked ?? "",
            VisibleWhileLocked = raw.Visible,
            UnlockedAt = unlockedAt,
            Rarity = raw.Rarity ?? 0,
            RarityLevelDescription = raw.RarityLevelDescription ?? "",
            RarityLevelSlug = raw.RarityLevelSlug ?? "",
        };
    }

    private static GalaxyStat Map(RawStat raw) => new()
    {
        Id = ParseId(raw.StatId, "stat_id"),
        Key = raw.StatKey ?? "",
        Type = raw.Type?.ToLowerInvariant() switch
        {
            "float" => GalaxyStatType.Float,
            "avgrate" => GalaxyStatType.AverageRate,
            _ => GalaxyStatType.Int,
        },
        Value = raw.Value,
        DefaultValue = raw.DefaultValue,
        MinValue = raw.MinValue,
        MaxValue = raw.MaxValue,
        MaxChange = raw.MaxChange,
        Window = raw.Window,
        IncrementOnly = raw.IncrementOnly,
    };

    // Ids are 64-bit and sent as strings, which is how they survive JavaScript clients intact.
    private static ulong ParseId(string? value, string field) =>
        ulong.TryParse(value, NumberStyles.None, CultureInfo.InvariantCulture, out var id)
            ? id
            : throw new GogApiException($"gameplay.gog.com sent {field} \"{value}\", which is not a number.");

    private sealed record RawAchievementsPage
    {
        public int TotalCount { get; init; }

        public string? PageToken { get; init; }

        public string? AchievementsMode { get; init; }

        public IReadOnlyList<RawAchievement> Items { get; init; } = [];
    }

    private sealed record RawAchievement
    {
        public string? AchievementId { get; init; }

        public string? AchievementKey { get; init; }

        public string? Name { get; init; }

        public string? Description { get; init; }

        public string? ImageUrlLocked { get; init; }

        public string? ImageUrlUnlocked { get; init; }

        public bool Visible { get; init; }

        public string? DateUnlocked { get; init; }

        public float? Rarity { get; init; }

        public string? RarityLevelDescription { get; init; }

        public string? RarityLevelSlug { get; init; }
    }

    private sealed record RawStatsPage
    {
        public IReadOnlyList<RawStat> Items { get; init; } = [];
    }

    private sealed record RawStat
    {
        public string? StatId { get; init; }

        public string? StatKey { get; init; }

        public string? Type { get; init; }

        public double Value { get; init; }

        public double? DefaultValue { get; init; }

        public double? MinValue { get; init; }

        public double? MaxValue { get; init; }

        public double? MaxChange { get; init; }

        public double? Window { get; init; }

        public bool IncrementOnly { get; init; }
    }
}
