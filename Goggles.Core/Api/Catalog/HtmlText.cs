using System.Net;
using System.Text;
using System.Text.RegularExpressions;

namespace Goggles.Core.Api.Catalog;

/// <summary>
/// Turns GOG's store HTML into readable plain text. The descriptions are hand-written markup —
/// paragraphs, line breaks, lists, banner images, <c>&amp;nbsp;</c> spacers — and the app has no
/// HTML renderer, nor wants one for this.
/// </summary>
public static partial class HtmlText
{
    public static string ToPlainText(string? html)
    {
        if (string.IsNullOrWhiteSpace(html))
        {
            return string.Empty;
        }

        // Newlines in the source are layout, not content, exactly as a browser treats them.
        var text = SourceNewline().Replace(html, " ");
        text = Invisible().Replace(text, string.Empty);
        text = LineBreak().Replace(text, "\n");
        text = ListItem().Replace(text, "\n• ");
        // A closed paragraph or block leaves a blank line after it; a list item only a line break.
        text = BlockEnd().Replace(text, "\n\n");
        text = ListItemEnd().Replace(text, "\n");
        text = AnyTag().Replace(text, string.Empty);
        text = WebUtility.HtmlDecode(text).Replace('\u00a0', ' ');

        // Tidy line by line: trim, squeeze runs of spaces, and allow at most one blank line in a row.
        var result = new StringBuilder();
        var blankPending = false;
        var previousWasBullet = false;

        foreach (var raw in text.Split('\n'))
        {
            var line = Spaces().Replace(raw, " ").Trim();

            if (line.Length == 0 || line == "•")
            {
                blankPending = result.Length > 0;
                continue;
            }

            // Consecutive list items stay together; anything else keeps the gap it had.
            var isBullet = line.StartsWith('•');
            if (result.Length > 0)
            {
                result.Append(blankPending && !(isBullet && previousWasBullet) ? "\n\n" : "\n");
            }

            result.Append(line);
            blankPending = false;
            previousWasBullet = isBullet;
        }

        return result.ToString();
    }

    [GeneratedRegex(@"\r?\n|\r")]
    private static partial Regex SourceNewline();

    [GeneratedRegex(@"<(script|style)\b.*?</\1\s*>", RegexOptions.IgnoreCase | RegexOptions.Singleline)]
    private static partial Regex Invisible();

    [GeneratedRegex(@"<br\s*/?>", RegexOptions.IgnoreCase)]
    private static partial Regex LineBreak();

    [GeneratedRegex(@"<li\b[^>]*>", RegexOptions.IgnoreCase)]
    private static partial Regex ListItem();

    [GeneratedRegex(@"</(p|div|ul|ol|h[1-6])\s*>|<hr\s*/?>", RegexOptions.IgnoreCase)]
    private static partial Regex BlockEnd();

    [GeneratedRegex(@"</li\s*>", RegexOptions.IgnoreCase)]
    private static partial Regex ListItemEnd();

    [GeneratedRegex(@"<[^>]*>")]
    private static partial Regex AnyTag();

    [GeneratedRegex(@"[ \t\f\v]+")]
    private static partial Regex Spaces();
}
