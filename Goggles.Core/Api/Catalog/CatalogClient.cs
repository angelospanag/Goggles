using System.Globalization;
using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using System.Text.Json.Serialization;
using Goggles.Core.Api.Catalog.Models;

namespace Goggles.Core.Api.Catalog;

/// <summary>
/// The public store catalogue on <c>api.gog.com/v2/games/{id}</c>: description, developers, genres,
/// screenshots and system requirements. Needs no sign-in — it is what the store page itself shows —
/// so the supplied <see cref="HttpClient"/> carries no bearer token.
/// </summary>
/// <remarks>
/// Undocumented in gogapidocs; the shape was captured from live responses (2026-12-05) for The
/// Settlers 2, The Witcher 3 and Worms Armageddon. It is HAL-style JSON: everything interesting is
/// under <c>_embedded</c>.
/// </remarks>
public sealed class CatalogClient
{
    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        PropertyNameCaseInsensitive = true,
    };

    private readonly HttpClient _http;

    public CatalogClient(HttpClient http) => _http = http;

    /// <summary>
    /// The store's view of <paramref name="productId"/>, or null when the store does not list it —
    /// GOG answers 404 for products withdrawn from sale that accounts still own.
    /// </summary>
    public async Task<ProductInfo?> GetProductAsync(
        long productId,
        string locale = "en-US",
        CancellationToken cancellationToken = default)
    {
        var uri = new Uri(GogHosts.Api, $"v2/games/{productId}?locale={Uri.EscapeDataString(locale)}");
        using var response = await _http.GetAsync(uri, cancellationToken).ConfigureAwait(false);

        if (response.StatusCode == HttpStatusCode.NotFound)
        {
            return null;
        }

        if (!response.IsSuccessStatusCode)
        {
            var body = await response.Content.ReadAsStringAsync(cancellationToken).ConfigureAwait(false);
            throw new GogApiException(
                $"GET {uri} failed ({(int)response.StatusCode} {response.ReasonPhrase}).",
                response.StatusCode,
                body);
        }

        RawGame? raw;
        try
        {
            raw = await response.Content.ReadFromJsonAsync<RawGame>(JsonOptions, cancellationToken).ConfigureAwait(false);
        }
        catch (JsonException exception)
        {
            throw new GogApiException($"GET {uri} returned a body that could not be read: {exception.Message}");
        }

        return raw is null ? null : Map(productId, raw);
    }

    private static ProductInfo Map(long productId, RawGame raw)
    {
        var embedded = raw.Embedded ?? new RawEmbedded();

        return new ProductInfo
        {
            Id = productId,
            Title = embedded.Product?.Title,
            Description = HtmlText.ToPlainText(raw.Description) is { Length: > 0 } text ? text : null,
            Developers = Names(embedded.Developers?.Select(developer => developer.Name)),
            Publisher = embedded.Publisher?.Name,
            Genres = Names(embedded.Tags?.Select(tag => tag.Name)),
            Features = Names(embedded.Features?.Select(feature => feature.Name)),
            ReleasedAt = ParseDate(embedded.Product?.GlobalReleaseDate),
            BackgroundImage = HttpsUri(raw.Links?.GalaxyBackgroundImage?.Href) ?? HttpsUri(raw.Links?.BackgroundImage?.Href),
            BoxArtImage = HttpsUri(raw.Links?.BoxArtImage?.Href),
            Screenshots = (embedded.Screenshots ?? [])
                .Select(screenshot => screenshot.Links?.Self?.Href)
                .Where(IsHttpsTemplate)
                .Select(href => new Screenshot(href!))
                .ToList(),
            Requirements = (embedded.SupportedOperatingSystems ?? [])
                .Where(entry => entry.OperatingSystem?.Name is { Length: > 0 })
                .Select(entry => new SystemRequirements
                {
                    Os = entry.OperatingSystem!.Name!,
                    Sets = (entry.SystemRequirements ?? [])
                        .Where(set => set.Type is { Length: > 0 })
                        .OrderBy(set => set.Type == "minimum" ? 0 : 1)
                        .Select(set => new RequirementSet
                        {
                            Type = set.Type!,
                            Items = (set.Requirements ?? [])
                                .Where(item => item.Description is { Length: > 0 })
                                .Select(item => new Requirement(
                                    item.Id ?? string.Empty,
                                    (item.Name ?? item.Id ?? string.Empty).Trim().TrimEnd(':'),
                                    HtmlText.ToPlainText(item.Description)))
                                .ToList(),
                        })
                        .Where(set => set.Items.Count > 0)
                        .ToList(),
                })
                .ToList(),
        };
    }

    private static List<string> Names(IEnumerable<string?>? names) =>
        names?.Where(name => !string.IsNullOrWhiteSpace(name)).Select(name => name!.Trim()).Distinct().ToList() ?? [];

    /// <summary>Screenshots are fetched by the app, so only https templates on GOG's terms are kept.</summary>
    private static bool IsHttpsTemplate(string? href) =>
        href is { Length: > 0 } && href.Contains("{formatter}", StringComparison.Ordinal) &&
        Uri.TryCreate(href.Replace("{formatter}", "x", StringComparison.Ordinal), UriKind.Absolute, out var uri) &&
        uri.Scheme == Uri.UriSchemeHttps;

    private static Uri? HttpsUri(string? href) =>
        Uri.TryCreate(href, UriKind.Absolute, out var uri) && uri.Scheme == Uri.UriSchemeHttps ? uri : null;

    private static DateTimeOffset? ParseDate(string? value) =>
        DateTimeOffset.TryParse(value, CultureInfo.InvariantCulture, DateTimeStyles.None, out var parsed) ? parsed : null;

    private sealed record RawGame
    {
        public string? Description { get; init; }

        [JsonPropertyName("_embedded")]
        public RawEmbedded? Embedded { get; init; }

        [JsonPropertyName("_links")]
        public RawGameLinks? Links { get; init; }
    }

    private sealed record RawGameLinks
    {
        public RawHref? GalaxyBackgroundImage { get; init; }

        public RawHref? BackgroundImage { get; init; }

        public RawHref? BoxArtImage { get; init; }
    }

    private sealed record RawEmbedded
    {
        public RawProduct? Product { get; init; }

        public IReadOnlyList<RawNamed>? Developers { get; init; }

        public RawNamed? Publisher { get; init; }

        public IReadOnlyList<RawNamed>? Tags { get; init; }

        public IReadOnlyList<RawNamed>? Features { get; init; }

        public IReadOnlyList<RawScreenshot>? Screenshots { get; init; }

        public IReadOnlyList<RawSupportedOs>? SupportedOperatingSystems { get; init; }
    }

    private sealed record RawProduct
    {
        public string? Title { get; init; }

        /// <summary>ISO 8601 with a colon in the offset, e.g. <c>1999-05-31T00:00:00+02:00</c>.</summary>
        public string? GlobalReleaseDate { get; init; }
    }

    private sealed record RawNamed
    {
        public string? Name { get; init; }
    }

    private sealed record RawScreenshot
    {
        [JsonPropertyName("_links")]
        public RawLinks? Links { get; init; }
    }

    private sealed record RawLinks
    {
        public RawHref? Self { get; init; }
    }

    private sealed record RawHref
    {
        public string? Href { get; init; }
    }

    private sealed record RawSupportedOs
    {
        public RawOs? OperatingSystem { get; init; }

        public IReadOnlyList<RawRequirementSet>? SystemRequirements { get; init; }
    }

    private sealed record RawOs
    {
        public string? Name { get; init; }
    }

    private sealed record RawRequirementSet
    {
        public string? Type { get; init; }

        public IReadOnlyList<RawRequirement>? Requirements { get; init; }
    }

    private sealed record RawRequirement
    {
        public string? Id { get; init; }

        public string? Name { get; init; }

        public string? Description { get; init; }
    }
}
