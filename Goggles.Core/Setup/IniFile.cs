using System.Text;

namespace Goggles.Core.Setup;

/// <summary>Sets single keys in Windows INI files, leaving the rest of the file as it was.</summary>
public static class IniFile
{
    /// <summary>
    /// Sets <paramref name="key"/> in <paramref name="section"/>, adding either if missing and creating
    /// the file if need be. Sections and keys match case-insensitively, as Windows matches them.
    /// </summary>
    /// <param name="utf8">Read and write UTF-8; otherwise Latin-1, the nearest portable stand-in for ANSI.</param>
    public static void Set(string path, string section, string key, string value, bool utf8)
    {
        var encoding = utf8 ? new UTF8Encoding(encoderShouldEmitUTF8Identifier: false) : Encoding.Latin1;
        var text = File.Exists(path) ? File.ReadAllText(path, encoding) : "";
        var newline = text.Contains("\r\n", StringComparison.Ordinal) || text.Length == 0 ? "\r\n" : "\n";
        var lines = text.Length == 0 ? [] : text.Replace("\r\n", "\n").Split('\n').ToList();

        // A file ending in a newline splits into a trailing empty line; it comes back on joining.
        var endsWithNewline = lines.Count > 0 && lines[^1].Length == 0;
        if (endsWithNewline)
        {
            lines.RemoveAt(lines.Count - 1);
        }

        var entry = $"{key}={value}";
        var start = lines.FindIndex(line => IsSection(line, section));

        if (start < 0)
        {
            if (lines.Count > 0 && lines[^1].Trim().Length > 0)
            {
                lines.Add("");
            }

            lines.Add($"[{section}]");
            lines.Add(entry);
        }
        else
        {
            var end = lines.FindIndex(start + 1, line => line.TrimStart().StartsWith('['));
            end = end < 0 ? lines.Count : end;

            var existing = lines.FindIndex(start + 1, end - start - 1, line => IsKey(line, key));
            if (existing >= 0)
            {
                lines[existing] = entry;
            }
            else
            {
                // After the section's last non-blank line, so a blank line before the next section stays.
                var insert = end;
                while (insert > start + 1 && lines[insert - 1].Trim().Length == 0)
                {
                    insert--;
                }

                lines.Insert(insert, entry);
            }
        }

        Directory.CreateDirectory(Path.GetDirectoryName(Path.GetFullPath(path))!);
        File.WriteAllText(path, string.Join(newline, lines) + newline, encoding);
    }

    private static bool IsSection(string line, string section)
    {
        var trimmed = line.Trim();
        return trimmed.StartsWith('[') && trimmed.EndsWith(']') &&
               string.Equals(trimmed[1..^1].Trim(), section, StringComparison.OrdinalIgnoreCase);
    }

    private static bool IsKey(string line, string key)
    {
        var equals = line.IndexOf('=');
        return equals > 0 && string.Equals(line[..equals].Trim(), key, StringComparison.OrdinalIgnoreCase);
    }
}
