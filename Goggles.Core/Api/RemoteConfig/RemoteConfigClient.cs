using System.Net.Http.Json;
using System.Text.Json;
using Goggles.Core.Api.RemoteConfig.Models;

namespace Goggles.Core.Api.RemoteConfig;

/// <summary>
/// <c>remote-config.gog.com</c>: the settings Galaxy reads for each game client, among them where its
/// saves live. Public — Galaxy and gogdl send no token — so the supplied <see cref="HttpClient"/>
/// carries none.
/// </summary>
/// <remarks>
/// Undocumented; captured 2026-12-05. <c>content</c> holds one object per platform
/// (<c>MacOS</c>, <c>Windows</c>) with its own <c>cloudStorage</c>, beside a platform-less
/// <c>cloudStorage</c> that holds only the quota.
/// </remarks>
public sealed class RemoteConfigClient
{
    /// <summary>The component version gogdl asks for; the response shape may depend on it.</summary>
    private const string ComponentVersion = "2.0.45";

    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        PropertyNameCaseInsensitive = true,
    };

    private readonly HttpClient _http;

    public RemoteConfigClient(HttpClient http) => _http = http;

    /// <summary>
    /// Cloud-save settings for <paramref name="clientId"/> on <paramref name="os"/>
    /// (<c>windows</c>, <c>osx</c> or <c>linux</c>, as builds are named). A platform GOG says nothing
    /// about comes back disabled.
    /// </summary>
    public async Task<CloudSaveSettings> GetCloudSaveSettingsAsync(
        string clientId,
        string os,
        CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(clientId);

        var uri = new Uri(
            GogHosts.RemoteConfig,
            $"components/galaxy_client/clients/{Uri.EscapeDataString(clientId)}?component_version={ComponentVersion}");
        using var response = await _http.GetAsync(uri, cancellationToken).ConfigureAwait(false);

        if (!response.IsSuccessStatusCode)
        {
            var body = await response.Content.ReadAsStringAsync(cancellationToken).ConfigureAwait(false);
            throw new GogApiException(
                $"GET {uri} failed ({(int)response.StatusCode} {response.ReasonPhrase}).",
                response.StatusCode,
                body);
        }

        RawConfig? raw;
        try
        {
            raw = await response.Content.ReadFromJsonAsync<RawConfig>(JsonOptions, cancellationToken).ConfigureAwait(false);
        }
        catch (JsonException exception)
        {
            throw new GogApiException($"GET {uri} returned a body that could not be read: {exception.Message}");
        }

        var content = raw?.Content;
        var platform = os switch
        {
            "osx" => content?.MacOS,
            "linux" => content?.Linux,
            _ => content?.Windows,
        };

        var storage = platform?.CloudStorage;
        return new CloudSaveSettings
        {
            Enabled = storage?.Enabled == true,
            Locations = (storage?.Locations ?? [])
                .Where(location => !string.IsNullOrWhiteSpace(location.Name) && !string.IsNullOrWhiteSpace(location.Location))
                .Select(location => new CloudSaveLocation(location.Name!, location.Location!))
                .ToList(),
            Quota = content?.CloudStorage?.Quota,
        };
    }

    private sealed record RawConfig
    {
        public RawContent? Content { get; init; }
    }

    private sealed record RawContent
    {
        public RawPlatform? MacOS { get; init; }

        public RawPlatform? Windows { get; init; }

        /// <summary>Not seen yet; named after the others.</summary>
        public RawPlatform? Linux { get; init; }

        public RawQuota? CloudStorage { get; init; }
    }

    private sealed record RawPlatform
    {
        public RawCloudStorage? CloudStorage { get; init; }
    }

    private sealed record RawCloudStorage
    {
        public bool Enabled { get; init; }

        public IReadOnlyList<RawLocation>? Locations { get; init; }
    }

    private sealed record RawLocation
    {
        public string? Name { get; init; }

        public string? Location { get; init; }
    }

    private sealed record RawQuota
    {
        public long? Quota { get; init; }
    }
}
