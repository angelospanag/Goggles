using System.Net;
using Goggles.Core.Api.Catalog;
using Goggles.Core.Library;

namespace Goggles.Core.Tests.Library;

public class BoxArtIndexTests : IDisposable
{
    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-boxart-").FullName;

    public void Dispose() => Directory.Delete(_directory, recursive: true);

    private string FilePath => Path.Combine(_directory, "boxart.json");

    private static StubHttpMessageHandler Catalog(string? boxArt) => new(boxArt is null
        ? """{ "_links": {} }"""
        : $$"""{ "_links": { "boxArtImage": { "href": "{{boxArt}}" } } }""");

    [Fact]
    public async Task Looks_a_cover_up_once_and_remembers_it_across_launches()
    {
        var handler = Catalog("https://images.gog-statics.com/cover.jpg");
        using (var index = new BoxArtIndex(new CatalogClient(new HttpClient(handler)), FilePath))
        {
            Assert.Equal("https://images.gog-statics.com/cover.jpg", (await index.GetAsync(7, TestContext.Current.CancellationToken))?.ToString());
            await index.GetAsync(7, TestContext.Current.CancellationToken);
        }

        using var reopened = new BoxArtIndex(new CatalogClient(new HttpClient(handler)), FilePath);
        Assert.True(reopened.TryGetKnown(7, out var known));
        Assert.Equal("https://images.gog-statics.com/cover.jpg", known?.ToString());
        Assert.Equal(1, handler.CallCount);
    }

    [Fact]
    public async Task A_game_without_box_art_is_remembered_as_having_none()
    {
        var handler = Catalog(boxArt: null);
        using var index = new BoxArtIndex(new CatalogClient(new HttpClient(handler)), FilePath);

        Assert.Null(await index.GetAsync(7, TestContext.Current.CancellationToken));
        Assert.True(index.TryGetKnown(7, out var known));
        Assert.Null(known);
    }

    [Fact]
    public async Task A_failed_lookup_is_not_remembered()
    {
        var handler = new StubHttpMessageHandler("oops", HttpStatusCode.InternalServerError);
        using var index = new BoxArtIndex(new CatalogClient(new HttpClient(handler)), FilePath);

        Assert.Null(await index.GetAsync(7, TestContext.Current.CancellationToken));
        Assert.False(index.TryGetKnown(7, out _));
    }
}
