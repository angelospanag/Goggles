package launch

import (
	"strings"
	"unicode"
)

// SplitCommandLine splits a Windows command line as the Microsoft C runtime does.
//
// Whitespace separates arguments outside quotes. Before a quote, 2n backslashes become n and the
// quote toggles quoting; 2n+1 become n and the quote is literal. Elsewhere backslashes are literal.
// Inside quotes, "" is a literal quote.
func SplitCommandLine(s string) []string {
	var (
		args    []string
		current strings.Builder
		quoted  bool
		has     bool
		runes   = []rune(s)
	)
	for i := 0; i < len(runes); i++ {
		switch c := runes[i]; {
		case c == '\\':
			n := 0
			for i < len(runes) && runes[i] == '\\' {
				n++
				i++
			}
			if i < len(runes) && runes[i] == '"' {
				current.WriteString(strings.Repeat(`\`, n/2))
				if n%2 == 1 {
					current.WriteRune('"')
				} else {
					quoted = !quoted
				}
			} else {
				current.WriteString(strings.Repeat(`\`, n))
				i--
			}
			has = true
		case c == '"':
			if quoted && i+1 < len(runes) && runes[i+1] == '"' {
				current.WriteRune('"')
				i++
			} else {
				quoted = !quoted
			}
			has = true
		case unicode.IsSpace(c) && !quoted:
			if has {
				args = append(args, current.String())
				current.Reset()
				has = false
			}
		default:
			current.WriteRune(c)
			has = true
		}
	}
	if has {
		args = append(args, current.String())
	}
	return args
}

// JoinCommandLine quotes args into one Windows command line that SplitCommandLine reverses.
func JoinCommandLine(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = quote(a)
	}
	return strings.Join(quoted, " ")
}

func quote(a string) string {
	if a != "" &&
		!strings.ContainsFunc(a, func(r rune) bool { return unicode.IsSpace(r) || r == '"' }) {
		return a
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for _, r := range a {
		if r == '\\' {
			backslashes++
			continue
		}
		// Backslashes are literal unless a quote follows, so only those are doubled.
		n := backslashes
		if r == '"' {
			n = 2*backslashes + 1
		}
		b.WriteString(strings.Repeat(`\`, n))
		b.WriteRune(r)
		backslashes = 0
	}
	// The closing quote follows too, so trailing backslashes are doubled.
	b.WriteString(strings.Repeat(`\`, 2*backslashes))
	b.WriteByte('"')
	return b.String()
}
