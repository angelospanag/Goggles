using System.Globalization;
using System.IO.Compression;
using System.Net.Http.Headers;
using System.Net.Http.Json;
using System.Security.Cryptography;
using System.Text.Json;
using Goggles.Core.Api.CloudStorage.Models;

namespace Goggles.Core.Api.CloudStorage;

/// <summary>
/// <c>cloudstorage.gog.com</c>, where cloud saves live: an OpenStack Swift container per user and
/// game client, <c>v1/{userId}/{clientId}</c>. Requests are signed with a token issued to the
/// <em>game's</em> client, as for <see cref="Gameplay.GalaxyGameplayClient"/>.
/// </summary>
/// <remarks>
/// <para>
/// Shapes follow Heroic's gogdl (<c>saves.py</c>) and were confirmed by a round trip on 2026-12-05:
/// files are stored gzipped, with the file's own modification time as Swift object metadata.
/// </para>
/// <para>
/// The <see cref="HttpClient"/> must not go through <see cref="Auth.GogAuthHandler"/>, which would
/// swap in Galaxy's token, and must not decompress automatically: objects are served with
/// <c>Content-Encoding: gzip</c> and are inflated here, on purpose.
/// </para>
/// </remarks>
public sealed class CloudStorageClient
{
    private const string LocalLastModifiedHeader = "X-Object-Meta-LocalLastModified";

    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
        PropertyNameCaseInsensitive = true,
    };

    private readonly HttpClient _http;

    public CloudStorageClient(HttpClient http) => _http = http;

    public async Task<IReadOnlyList<CloudFile>> ListAsync(
        string userId,
        string clientId,
        string accessToken,
        CancellationToken cancellationToken = default)
    {
        using var request = Request(HttpMethod.Get, Container(userId, clientId), accessToken);
        request.Headers.Accept.Add(new MediaTypeWithQualityHeaderValue("application/json"));
        using var response = await SendAsync(request, cancellationToken).ConfigureAwait(false);

        List<RawFile>? raw;
        try
        {
            raw = await response.Content.ReadFromJsonAsync<List<RawFile>>(JsonOptions, cancellationToken)
                .ConfigureAwait(false);
        }
        catch (JsonException exception)
        {
            throw new GogApiException($"Listing cloud saves for client {clientId} returned a body that could not be read: {exception.Message}");
        }

        return (raw ?? [])
            .Where(file => !string.IsNullOrEmpty(file.Name) && !string.IsNullOrEmpty(file.Hash))
            .Select(file => new CloudFile
            {
                Name = file.Name!,
                Hash = file.Hash!,
                Bytes = file.Bytes,
                Uploaded = file.LastModified,
            })
            .ToList();
    }

    public async Task<CloudFileContent> DownloadAsync(
        string userId,
        string clientId,
        string name,
        string accessToken,
        CancellationToken cancellationToken = default)
    {
        using var request = Request(HttpMethod.Get, ObjectUri(userId, clientId, name), accessToken);
        using var response = await SendAsync(request, cancellationToken).ConfigureAwait(false);

        var stored = await response.Content.ReadAsByteArrayAsync(cancellationToken).ConfigureAwait(false);
        var gzipped = response.Content.Headers.ContentEncoding.Contains("gzip", StringComparer.OrdinalIgnoreCase)
                      || stored is [0x1F, 0x8B, ..];

        byte[] content;
        try
        {
            content = gzipped ? Gunzip(stored) : stored;
        }
        catch (InvalidDataException exception)
        {
            throw new InvalidDataException($"Cloud save {name} could not be decompressed: {exception.Message}", exception);
        }

        return new CloudFileContent
        {
            Content = content,
            LocalLastModified = ParseLocalLastModified(response),
            Hash = response.Headers.ETag?.Tag.Trim('"')
                   ?? (response.Headers.TryGetValues("ETag", out var etags) ? etags.FirstOrDefault()?.Trim('"') : null),
        };
    }

    /// <summary>Stores <paramref name="content"/> gzipped and returns the stored object's hash.</summary>
    public async Task<string> UploadAsync(
        string userId,
        string clientId,
        string name,
        byte[] content,
        DateTimeOffset localLastModified,
        string accessToken,
        CancellationToken cancellationToken = default)
    {
        var compressed = Gzip(content);
        var hash = Convert.ToHexStringLower(MD5.HashData(compressed));

        using var request = Request(HttpMethod.Put, ObjectUri(userId, clientId, name), accessToken);
        request.Content = new ByteArrayContent(compressed);
        request.Content.Headers.ContentEncoding.Add("gzip");

        // Swift checks the body against Etag and refuses a mismatch (422), so a corrupted upload
        // cannot be stored. Sent unquoted, as gogdl sends it.
        request.Headers.TryAddWithoutValidation("Etag", hash);
        request.Headers.TryAddWithoutValidation(
            LocalLastModifiedHeader,
            localLastModified.ToUniversalTime().ToString("yyyy-MM-dd'T'HH:mm:ss.ffffff'+00:00'", CultureInfo.InvariantCulture));

        using var response = await SendAsync(request, cancellationToken).ConfigureAwait(false);
        return hash;
    }

    public async Task DeleteAsync(
        string userId,
        string clientId,
        string name,
        string accessToken,
        CancellationToken cancellationToken = default)
    {
        using var request = Request(HttpMethod.Delete, ObjectUri(userId, clientId, name), accessToken);
        using var response = await SendAsync(request, cancellationToken).ConfigureAwait(false);
    }

    private static Uri Container(string userId, string clientId)
    {
        // Both end up in the path, and the user id comes from a token response: digits only.
        if (!IsDigits(userId) || !IsDigits(clientId))
        {
            throw new ArgumentException($"Not a GOG id: user {userId}, client {clientId}.");
        }

        return new Uri(GogHosts.CloudStorage, $"v1/{userId}/{clientId}");
    }

    /// <summary>Each segment escaped on its own; a name that would climb out of the container is refused.</summary>
    private static Uri ObjectUri(string userId, string clientId, string name)
    {
        var segments = name.Split('/');
        if (segments.Any(segment => segment is "" or "." or ".."))
        {
            throw new ArgumentException($"Not a cloud save name: {name}", nameof(name));
        }

        return new Uri(Container(userId, clientId) + "/" + string.Join('/', segments.Select(Uri.EscapeDataString)));
    }

    private static HttpRequestMessage Request(HttpMethod method, Uri uri, string accessToken)
    {
        var request = new HttpRequestMessage(method, uri);
        request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", accessToken);
        return request;
    }

    private async Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken cancellationToken)
    {
        var response = await _http.SendAsync(request, cancellationToken).ConfigureAwait(false);
        if (response.IsSuccessStatusCode)
        {
            return response;
        }

        using (response)
        {
            var body = await response.Content.ReadAsStringAsync(cancellationToken).ConfigureAwait(false);
            throw new GogApiException(
                $"{request.Method} {request.RequestUri} failed ({(int)response.StatusCode} {response.ReasonPhrase}).",
                response.StatusCode,
                body);
        }
    }

    private static DateTimeOffset? ParseLocalLastModified(HttpResponseMessage response) =>
        response.Headers.TryGetValues(LocalLastModifiedHeader, out var values)
        && DateTimeOffset.TryParse(values.FirstOrDefault(), CultureInfo.InvariantCulture,
            DateTimeStyles.AssumeUniversal, out var parsed)
            ? parsed
            : null;

    private static bool IsDigits(string value) => value.Length > 0 && value.All(char.IsAsciiDigit);

    private static byte[] Gzip(byte[] data)
    {
        using var output = new MemoryStream();
        using (var gzip = new GZipStream(output, CompressionLevel.Optimal))
        {
            gzip.Write(data);
        }

        return output.ToArray();
    }

    private static byte[] Gunzip(byte[] data)
    {
        using var input = new GZipStream(new MemoryStream(data), CompressionMode.Decompress);
        using var output = new MemoryStream();
        input.CopyTo(output);
        return output.ToArray();
    }

    private sealed record RawFile
    {
        public string? Name { get; init; }

        public string? Hash { get; init; }

        public long Bytes { get; init; }

        public DateTimeOffset? LastModified { get; init; }
    }
}
