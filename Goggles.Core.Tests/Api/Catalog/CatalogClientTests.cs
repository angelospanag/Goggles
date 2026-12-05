using System.Net;
using Goggles.Core.Api.Catalog;
using Goggles.Core.Api.Catalog.Models;

namespace Goggles.Core.Tests.Api.Catalog;

public class CatalogClientTests
{
    /// <summary>Trimmed from the live api.gog.com/v2/games/1462173886 (Worms Armageddon), 2026-12-05.</summary>
    private const string Worms = """
        {
          "inDevelopment": { "active": false },
          "description": "<p>\nThose intrepid invertebrates return with a vengeance.&nbsp;<br>\n&nbsp;\n</p>\n<ul>\n\t<li>Use over 55 weapons.</li>\n\t<li>Play a 40 mission campaign.</li>\n</ul>",
          "_links": {
            "self": { "href": "https://api.gog.com/v2/games/1462173886" },
            "backgroundImage": { "href": "https://images.gog-statics.com/5053ea4f.jpg" },
            "galaxyBackgroundImage": { "href": "https://images.gog-statics.com/027571c2.jpg" },
            "boxArtImage": { "href": "https://images.gog-statics.com/d10f734e.jpg" }
          },
          "_embedded": {
            "product": {
              "id": 1462173886,
              "title": "Worms Armageddon",
              "globalReleaseDate": "1999-05-31T00:00:00+02:00"
            },
            "screenshots": [
              {
                "_links": {
                  "self": {
                    "href": "https://images.gog-statics.com/76eac964_{formatter}.jpg",
                    "templated": true,
                    "formatters": ["product_card_screenshot_112", "product_card_screenshot_748", "1600"]
                  }
                }
              },
              { "_links": { "self": { "href": "http://example.com/plain_{formatter}.jpg" } } }
            ],
            "publisher": { "name": "Team17 Digital LTD.", "searchIndex": "team17-digital-ltd" },
            "developers": [{ "name": "Team17 Digital Ltd.", "searchIndex": "team17-digital-ltd" }],
            "supportedOperatingSystems": [
              {
                "operatingSystem": { "name": "windows", "versions": "Windows" },
                "systemRequirements": [
                  {
                    "type": "recommended",
                    "description": "",
                    "requirements": [{ "id": "memory", "name": "Memory:", "description": "4 GB RAM" }]
                  },
                  {
                    "type": "minimum",
                    "description": "XP / Vista / 7 <br>\nProcessor: Intel Core 2 Duo",
                    "requirements": [
                      { "id": "system", "name": "System:", "description": "Windows 10" },
                      { "id": "processor", "name": "Processor:", "description": "Intel Core 2 Duo AMD 64x2 or above" },
                      { "id": "other", "name": "Other:", "description": "" }
                    ]
                  }
                ]
              }
            ],
            "tags": [
              { "id": 56, "name": "Strategy", "level": 1, "slug": "strategy" },
              { "id": 57, "name": "Turn-based", "level": 2, "slug": "turnbased" }
            ],
            "features": [{ "name": "Multi-player", "id": "multi" }, { "name": "Single-player", "id": "single" }]
          }
        }
        """;

    [Fact]
    public async Task Reads_what_the_game_page_shows()
    {
        var handler = new StubHttpMessageHandler(Worms);

        var product = await new CatalogClient(new HttpClient(handler))
            .GetProductAsync(1462173886, cancellationToken: TestContext.Current.CancellationToken);

        Assert.NotNull(product);
        Assert.Equal("https://api.gog.com/v2/games/1462173886?locale=en-US", handler.RequestedUris.Single().ToString());
        Assert.Equal("Worms Armageddon", product.Title);
        Assert.Equal(["Team17 Digital Ltd."], product.Developers);
        Assert.Equal("Team17 Digital LTD.", product.Publisher);
        Assert.Equal(["Strategy", "Turn-based"], product.Genres);
        Assert.Equal(["Multi-player", "Single-player"], product.Features);
        Assert.Equal(new DateTimeOffset(1999, 5, 31, 0, 0, 0, TimeSpan.FromHours(2)), product.ReleasedAt);
        Assert.Equal("https://images.gog-statics.com/027571c2.jpg", product.BackgroundImage?.ToString());
        Assert.Equal("https://images.gog-statics.com/d10f734e.jpg", product.BoxArtImage?.ToString());
        Assert.Equal(
            "Those intrepid invertebrates return with a vengeance.\n\n• Use over 55 weapons.\n• Play a 40 mission campaign.",
            product.Description);
    }

    [Fact]
    public async Task Keeps_only_https_screenshot_templates()
    {
        var product = await new CatalogClient(new HttpClient(new StubHttpMessageHandler(Worms)))
            .GetProductAsync(1462173886, cancellationToken: TestContext.Current.CancellationToken);

        var screenshot = Assert.Single(product!.Screenshots);
        Assert.Equal(
            "https://images.gog-statics.com/76eac964_1600.jpg",
            screenshot.At(Screenshot.Large).ToString());
    }

    [Fact]
    public async Task Lists_minimum_requirements_before_recommended_and_drops_empty_rows()
    {
        var product = await new CatalogClient(new HttpClient(new StubHttpMessageHandler(Worms)))
            .GetProductAsync(1462173886, cancellationToken: TestContext.Current.CancellationToken);

        var windows = product!.RequirementsFor("windows");

        Assert.NotNull(windows);
        Assert.Equal(["minimum", "recommended"], windows.Sets.Select(set => set.Type));
        Assert.Equal(
            [new Requirement("system", "System", "Windows 10"), new Requirement("processor", "Processor", "Intel Core 2 Duo AMD 64x2 or above")],
            windows.Sets[0].Items);
        Assert.Null(product.RequirementsFor("osx"));
    }

    [Fact]
    public async Task A_product_the_store_does_not_list_is_null()
    {
        var handler = new StubHttpMessageHandler("""{"error":"not_found"}""", HttpStatusCode.NotFound);

        var product = await new CatalogClient(new HttpClient(handler))
            .GetProductAsync(1, cancellationToken: TestContext.Current.CancellationToken);

        Assert.Null(product);
    }

    [Fact]
    public async Task Other_failures_are_raised()
    {
        var handler = new StubHttpMessageHandler("oops", HttpStatusCode.InternalServerError);

        await Assert.ThrowsAsync<Goggles.Core.Api.GogApiException>(() => new CatalogClient(new HttpClient(handler))
            .GetProductAsync(1, cancellationToken: TestContext.Current.CancellationToken));
    }
}
