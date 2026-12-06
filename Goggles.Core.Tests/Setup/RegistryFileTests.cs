using System.Text;
using Goggles.Core.Setup;

namespace Goggles.Core.Tests.Setup;

public class RegistryFileTests
{
    [Fact]
    public void Writes_regedit_5_with_escaped_strings_and_default_values()
    {
        var file = new RegistryFile();
        file.Add(Set("Software/Studio\\Game", "Path", RegistryValueType.String), "C:\\Games\\\"Game\"");
        file.Add(Set("Software\\Studio\\Game", "", RegistryValueType.String), "default");

        Assert.Equal(
            "Windows Registry Editor Version 5.00\r\n\r\n" +
            "[HKEY_LOCAL_MACHINE\\Software\\Studio\\Game]\r\n\"Path\"=\"C:\\\\Games\\\\\\\"Game\\\"\"\r\n\r\n" +
            "[HKEY_LOCAL_MACHINE\\Software\\Studio\\Game]\r\n@=\"default\"\r\n\r\n",
            file.ToString());
    }

    [Fact]
    public void Deleting_subkeys_clears_the_key_and_creates_nothing_when_no_value_follows()
    {
        var file = new RegistryFile();
        file.Add(Set("Software\\Game", null, null) with { DeleteSubkeys = true }, null);

        Assert.EndsWith("[-HKEY_LOCAL_MACHINE\\Software\\Game]\r\n\r\n", file.ToString());
        Assert.DoesNotContain("[HKEY_LOCAL_MACHINE", file.ToString());
    }

    [Theory]
    [InlineData("768", 768u)]
    [InlineData("$00000032", 0x32u)]
    [InlineData("00000000", 0u)]
    public void Reads_dwords_in_decimal_or_dollar_hex(string data, uint expected) =>
        Assert.Equal(expected, RegistryFile.DWord(data));

    [Fact]
    public void Undoes_latin_1_written_out_as_utf_8_in_binary_values()
    {
        // The start of Hercules' Config value: 05 CA AB 07, encoded as 05 C3 8A C2 AB 07.
        Assert.Equal([0x05, 0xCA, 0xAB, 0x07], RegistryFile.Binary(Convert.ToBase64String([0x05, 0xC3, 0x8A, 0xC2, 0xAB, 0x07])));
    }

    [Fact]
    public void Keeps_raw_binary_values_as_they_are()
    {
        byte[] raw = [0x01, 0xFF, 0x80, 0x00];

        Assert.Equal(raw, RegistryFile.Binary(Convert.ToBase64String(raw)));
    }

    [Fact]
    public void Encodes_as_utf_16_with_a_byte_order_mark()
    {
        var bytes = new RegistryFile().ToBytes();

        Assert.Equal([0xFF, 0xFE], bytes[..2]);
        Assert.StartsWith("Windows Registry Editor", Encoding.Unicode.GetString(bytes[2..]));
    }

    private static SetRegistry Set(string subkey, string? name, RegistryValueType? type) =>
        new() { Root = RegistryRoot.LocalMachine, Subkey = subkey, ValueName = name, Type = type };
}
