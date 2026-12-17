package setup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// setINI sets key in section of the INI file at path, creating what is missing and keeping the
// rest. Names match case-insensitively. Without utf8 the file is Latin-1, standing in for the ANSI
// code page.
func setINI(path, section, key, value string, utf8 bool) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := string(data)
	if !utf8 {
		text = fromLatin1(data)
	}
	newline := "\n"
	if text == "" || strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	var lines []string
	if text != "" {
		// A file ending in a newline splits into a trailing empty line; it comes back on joining.
		lines = strings.Split(
			strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n"),
			"\n",
		)
	}

	entry := key + "=" + value
	start := slices.IndexFunc(lines, func(l string) bool { return isSection(l, section) })
	if start < 0 {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines, "["+section+"]", entry)
	} else {
		end := len(lines)
		if i := slices.IndexFunc(lines[start+1:], func(l string) bool {
			return strings.HasPrefix(strings.TrimSpace(l), "[")
		}); i >= 0 {
			end = start + 1 + i
		}
		if i := slices.IndexFunc(
			lines[start+1:end],
			func(l string) bool { return isKey(l, key) },
		); i >= 0 {
			lines[start+1+i] = entry
		} else {
			// After the section's last non-blank line, so a blank line before the next section stays.
			at := end
			for at > start+1 && strings.TrimSpace(lines[at-1]) == "" {
				at--
			}
			lines = slices.Insert(lines, at, entry)
		}
	}

	out := strings.Join(lines, newline) + newline
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	if utf8 {
		return os.WriteFile(path, []byte(out), 0o644)
	}
	return os.WriteFile(path, toLatin1(out), 0o644)
}

func isSection(line, section string) bool {
	t := strings.TrimSpace(line)
	name, ok := strings.CutPrefix(t, "[")
	if name, ok2 := strings.CutSuffix(name, "]"); ok && ok2 {
		return strings.EqualFold(strings.TrimSpace(name), section)
	}
	return false
}

func isKey(line, key string) bool {
	name, _, ok := strings.Cut(line, "=")
	return ok && name != "" && strings.EqualFold(strings.TrimSpace(name), key)
}

func fromLatin1(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

// toLatin1 encodes s as Latin-1, with ? for a character outside it, as Windows does.
func toLatin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF || r == utf8.RuneError {
			r = '?'
		}
		out = append(out, byte(r))
	}
	return out
}
