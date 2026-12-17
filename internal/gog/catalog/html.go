package catalog

import (
	"html"
	"regexp"
	"strings"
)

var (
	sourceNewline = regexp.MustCompile(`\r?\n|\r`)
	script        = regexp.MustCompile(`(?is)<script\b.*?</script\s*>`)
	style         = regexp.MustCompile(`(?is)<style\b.*?</style\s*>`)
	lineBreak     = regexp.MustCompile(`(?i)<br\s*/?>`)
	listItem      = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	blockEnd      = regexp.MustCompile(`(?i)</(p|div|ul|ol|h[1-6])\s*>|<hr\s*/?>`)
	listItemEnd   = regexp.MustCompile(`(?i)</li\s*>`)
	anyTag        = regexp.MustCompile(`<[^>]*>`)
	spaces        = regexp.MustCompile(`[ \t\f\v]+`)
)

// PlainText turns GOG's hand-written store HTML into readable text.
func PlainText(markup string) string {
	if strings.TrimSpace(markup) == "" {
		return ""
	}
	// Newlines in the source are layout, not content, as a browser treats them.
	text := sourceNewline.ReplaceAllString(markup, " ")
	text = script.ReplaceAllString(text, "")
	text = style.ReplaceAllString(text, "")
	text = lineBreak.ReplaceAllString(text, "\n")
	text = listItem.ReplaceAllString(text, "\n• ")
	// A closed paragraph or block leaves a blank line after it; a list item a line break.
	text = blockEnd.ReplaceAllString(text, "\n\n")
	text = listItemEnd.ReplaceAllString(text, "\n")
	text = anyTag.ReplaceAllString(text, "")
	text = strings.ReplaceAll(html.UnescapeString(text), "\u00a0", " ")

	// Tidy line by line: trim, squeeze runs of spaces, and keep at most one blank line in a row.
	var b strings.Builder
	blankPending, previousWasBullet := false, false
	for raw := range strings.SplitSeq(text, "\n") {
		line := strings.TrimSpace(spaces.ReplaceAllString(raw, " "))
		if line == "" || line == "•" {
			blankPending = b.Len() > 0
			continue
		}
		// Consecutive list items stay together; anything else keeps the gap it had.
		isBullet := strings.HasPrefix(line, "•")
		if b.Len() > 0 {
			if blankPending && (!isBullet || !previousWasBullet) {
				b.WriteString("\n\n")
			} else {
				b.WriteString("\n")
			}
		}
		b.WriteString(line)
		blankPending, previousWasBullet = false, isBullet
	}
	return b.String()
}
