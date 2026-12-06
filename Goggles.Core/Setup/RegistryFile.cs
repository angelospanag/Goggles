using System.Globalization;
using System.Text;

namespace Goggles.Core.Setup;

/// <summary>
/// A <c>.reg</c> file (REGEDIT5) collecting a script's registry changes, in order, for one
/// <c>reg import</c> — one process per batch rather than one <c>reg add</c> per value.
/// </summary>
public sealed class RegistryFile
{
    private readonly StringBuilder _body = new();

    public bool IsEmpty => _body.Length == 0;

    /// <summary>Starts a new batch, once the last one has been imported.</summary>
    public void Clear() => _body.Clear();

    /// <summary>Deletes <paramref name="subkey"/> and everything under it.</summary>
    public void DeleteKey(RegistryRoot root, string subkey) =>
        _body.Append("[-").Append(KeyPath(root, subkey)).Append("]\r\n\r\n");

    /// <exception cref="FormatException"><see cref="SetRegistry.Data"/> does not fit its type.</exception>
    public void Add(SetRegistry operation, string? data)
    {
        if (operation.DeleteSubkeys)
        {
            DeleteKey(operation.Root, operation.Subkey);
        }

        // Key-only entries with deleteSubkeys clear a key for the values that follow; creating it
        // again would leave an empty key behind if none do.
        if (operation.ValueName is null && operation.DeleteSubkeys)
        {
            return;
        }

        _body.Append('[').Append(KeyPath(operation.Root, operation.Subkey)).Append("]\r\n");

        if (operation.ValueName is { } name)
        {
            _body.Append(name.Length == 0 ? "@" : Quote(name))
                .Append('=')
                .Append(Value(operation.Type ?? RegistryValueType.String, data ?? ""))
                .Append("\r\n");
        }

        _body.Append("\r\n");
    }

    /// <summary>UTF-16 with a byte-order mark, as regedit writes them, so any value text survives.</summary>
    public byte[] ToBytes() =>
        [.. Encoding.Unicode.GetPreamble(), .. Encoding.Unicode.GetBytes(ToString())];

    public override string ToString() => "Windows Registry Editor Version 5.00\r\n\r\n" + _body;

    private static string KeyPath(RegistryRoot root, string subkey) =>
        (root == RegistryRoot.LocalMachine ? "HKEY_LOCAL_MACHINE" : "HKEY_CURRENT_USER") + "\\" +
        string.Join('\\', subkey.Split(['\\', '/'], StringSplitOptions.RemoveEmptyEntries));

    private static string Value(RegistryValueType type, string data) => type switch
    {
        RegistryValueType.DWord => "dword:" + DWord(data).ToString("x8", CultureInfo.InvariantCulture),
        RegistryValueType.Binary => "hex:" + string.Join(',', Binary(data).Select(b => b.ToString("x2", CultureInfo.InvariantCulture))),
        _ => Quote(data),
    };

    private static string Quote(string text) => "\"" + text.Replace("\\", "\\\\").Replace("\"", "\\\"") + "\"";

    /// <summary>Decimal (<c>768</c>), or hex after a <c>$</c> (<c>$00000032</c>) — both seen.</summary>
    internal static uint DWord(string data)
    {
        var text = data.Trim();
        return text.StartsWith('$')
            ? uint.Parse(text.AsSpan(1), NumberStyles.HexNumber, CultureInfo.InvariantCulture)
            : uint.Parse(text, NumberStyles.Integer, CultureInfo.InvariantCulture);
    }

    /// <summary>
    /// Base64. Some scripts encode the bytes directly; others, Hercules' among them, encode them as
    /// Latin-1 characters written out in UTF-8 (<c>C3 BF</c> for <c>FF</c>). Bytes that read as UTF-8
    /// and stay within Latin-1 are taken to be the second kind — raw bytes almost never would be.
    /// </summary>
    /// <remarks>Inferred from the encoded data alone; not yet compared with what Galaxy writes.</remarks>
    internal static byte[] Binary(string data)
    {
        var bytes = Convert.FromBase64String(data.Trim());
        if (!bytes.Any(b => b >= 0x80))
        {
            return bytes;
        }

        try
        {
            var text = new UTF8Encoding(encoderShouldEmitUTF8Identifier: false, throwOnInvalidBytes: true).GetString(bytes);
            return text.All(c => c <= 'ÿ') ? Encoding.Latin1.GetBytes(text) : bytes;
        }
        catch (DecoderFallbackException)
        {
            return bytes;
        }
    }
}
