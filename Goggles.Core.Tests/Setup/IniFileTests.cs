using Goggles.Core.Setup;

namespace Goggles.Core.Tests.Setup;

public class IniFileTests : IDisposable
{
    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-ini").FullName;

    private string Path => System.IO.Path.Combine(_directory, "Config", "game.ini");

    public void Dispose() => Directory.Delete(_directory, recursive: true);

    [Fact]
    public void Replaces_a_key_matching_case_insensitively_and_keeps_line_endings()
    {
        Write("[Engine]\r\nlanguage=int\r\nOther=1\r\n");

        IniFile.Set(Path, "engine", "Language", "fra", utf8: false);

        Assert.Equal("[Engine]\r\nLanguage=fra\r\nOther=1\r\n", File.ReadAllText(Path));
    }

    [Fact]
    public void Adds_a_missing_key_at_the_end_of_its_section()
    {
        Write("[A]\nx=1\n\n[B]\ny=2\n");

        IniFile.Set(Path, "A", "z", "3", utf8: true);

        Assert.Equal("[A]\nx=1\nz=3\n\n[B]\ny=2\n", File.ReadAllText(Path));
    }

    [Fact]
    public void Creates_the_file_and_section()
    {
        IniFile.Set(Path, "Localization", "SpeechLanguage", "EN", utf8: true);

        Assert.Equal("[Localization]\r\nSpeechLanguage=EN\r\n", File.ReadAllText(Path));
    }

    [Fact]
    public void Appends_a_missing_section()
    {
        Write("[A]\nx=1\n");

        IniFile.Set(Path, "B", "y", "2", utf8: true);

        Assert.Equal("[A]\nx=1\n\n[B]\ny=2\n", File.ReadAllText(Path));
    }

    private void Write(string text)
    {
        Directory.CreateDirectory(System.IO.Path.GetDirectoryName(Path)!);
        File.WriteAllText(Path, text);
    }
}
