using Goggles.Core.Api.Catalog;

namespace Goggles.Core.Tests.Api.Catalog;

public class HtmlTextTests
{
    [Theory]
    [InlineData(null, "")]
    [InlineData("   ", "")]
    [InlineData("plain", "plain")]
    [InlineData("a<br>b<br/>c", "a\nb\nc")]
    [InlineData("<p>One</p><p>Two</p>", "One\n\nTwo")]
    [InlineData("<p>\nWrapped\nin the source\n</p>", "Wrapped in the source")]
    [InlineData("Fish &amp; chips&nbsp;&nbsp;today", "Fish & chips today")]
    [InlineData("<ul><li>a</li><li>b</li></ul>after", "• a\n• b\n\nafter")]
    [InlineData("<div><img src=\"x.png\"></div><hr><p>Text</p>", "Text")]
    [InlineData("<style>p{color:red}</style><script>alert(1)</script>Safe", "Safe")]
    [InlineData("<p>a</p><p>&nbsp;</p><p>&nbsp;</p><p>b</p>", "a\n\nb")]
    public void Converts_store_html_to_readable_text(string? html, string expected) =>
        Assert.Equal(expected, HtmlText.ToPlainText(html));
}
