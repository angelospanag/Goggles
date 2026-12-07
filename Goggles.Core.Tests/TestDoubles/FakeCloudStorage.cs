using System.IO.Compression;
using System.Net;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

namespace Goggles.Core.Tests.TestDoubles;

/// <summary>
/// cloudstorage.gog.com as captured: a Swift container that stores what it is given (gzipped by the
/// client), lists it with the hash of the stored bytes, and serves it back with
/// <c>Content-Encoding: gzip</c> and the uploader's metadata.
/// </summary>
internal sealed class FakeCloudStorage
{
    private readonly Dictionary<string, StoredObject> _objects = [with(StringComparer.Ordinal)];
    private readonly Lock _gate = new();

    public List<(HttpMethod Method, string Name)> Calls { get; } = [];

    public IReadOnlyDictionary<string, StoredObject> Objects
    {
        get
        {
            lock (_gate)
            {
                return new Dictionary<string, StoredObject>(_objects);
            }
        }
    }

    /// <summary>Puts a file in the cloud as another machine would have uploaded it.</summary>
    public string Seed(string name, byte[] content, DateTimeOffset localLastModified)
    {
        var compressed = Gzip(content);
        var hash = Convert.ToHexStringLower(MD5.HashData(compressed));
        lock (_gate)
        {
            _objects[name] = new StoredObject(compressed, hash, localLastModified.ToString("yyyy-MM-dd'T'HH:mm:ss.ffffff'+00:00'"));
        }

        return hash;
    }

    public static byte[] Inflate(byte[] gzipped)
    {
        using var input = new GZipStream(new MemoryStream(gzipped), CompressionMode.Decompress);
        using var output = new MemoryStream();
        input.CopyTo(output);
        return output.ToArray();
    }

    /// <summary>Answers a request whose path is <c>/v1/{user}/{client}[/{name}]</c>.</summary>
    public HttpResponseMessage Handle(HttpRequestMessage request)
    {
        var segments = request.RequestUri!.AbsolutePath.Split('/', 5);
        var name = segments.Length == 5 ? Uri.UnescapeDataString(segments[4]) : null;

        lock (_gate)
        {
            Calls.Add((request.Method, name ?? ""));

            if (name is null && request.Method == HttpMethod.Get)
            {
                var listing = _objects.Select(pair => new Dictionary<string, object>
                {
                    ["bytes"] = pair.Value.Stored.Length,
                    ["last_modified"] = "2026-12-05T10:34:47.305640+00:00",
                    ["hash"] = pair.Value.Hash,
                    ["name"] = pair.Key,
                    ["content_type"] = "application/octet-stream",
                });
                return StubHttpMessageHandler.Json(JsonSerializer.Serialize(listing));
            }

            if (name is not null && request.Method == HttpMethod.Put)
            {
                var body = request.Content!.ReadAsByteArrayAsync().GetAwaiter().GetResult();
                var hash = Convert.ToHexStringLower(MD5.HashData(body));
                var etag = request.Headers.GetValues("Etag").Single();
                if (etag != hash || !request.Content.Headers.ContentEncoding.Contains("gzip"))
                {
                    return new HttpResponseMessage((HttpStatusCode)422);
                }

                _objects[name] = new StoredObject(
                    body, hash, request.Headers.GetValues("X-Object-Meta-LocalLastModified").Single());
                // Unquoted, as GOG sends it — which the typed ETag header would refuse.
                var created = new HttpResponseMessage(HttpStatusCode.Created);
                created.Headers.TryAddWithoutValidation("ETag", hash);
                return created;
            }

            if (name is not null && request.Method == HttpMethod.Get && _objects.TryGetValue(name, out var stored))
            {
                var response = StubHttpMessageHandler.Bytes(stored.Stored);
                response.Content.Headers.ContentEncoding.Add("gzip");
                response.Headers.TryAddWithoutValidation("ETag", stored.Hash);
                response.Headers.TryAddWithoutValidation("X-Object-Meta-Locallastmodified", stored.LocalLastModified);
                return response;
            }

            return new HttpResponseMessage(HttpStatusCode.NotFound) { Content = new StringContent("Not Found", Encoding.UTF8) };
        }
    }

    private static byte[] Gzip(byte[] data)
    {
        using var output = new MemoryStream();
        using (var gzip = new GZipStream(output, CompressionLevel.Fastest))
        {
            gzip.Write(data);
        }

        return output.ToArray();
    }

    public sealed record StoredObject(byte[] Stored, string Hash, string LocalLastModified);
}
