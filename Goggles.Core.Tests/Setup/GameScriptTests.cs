using Goggles.Core.Setup;

namespace Goggles.Core.Tests.Setup;

public class GameScriptTests
{
    [Fact]
    public void Reads_every_action_seen_in_real_scripts()
    {
        var script = GameScript.Parse("""
            {
              "productId": "42",
              "actions": [
                { "name": "r", "install": { "action": "setRegistry", "arguments": { "root": "HKEY_LOCAL_MACHINE", "subkey": "SOFTWARE/GOG.com/Games/{productID}", "valueName": "SKU", "valueData": "DIGITAL", "valueType": "String" } } },
                { "name": "d", "uninstall": { "action": "delRegistry", "arguments": { "root": "HKCU", "subkey": "Software\\Studio" } } },
                { "name": "i", "install": { "action": "setIni", "arguments": { "filename": "{app}/a.ini", "section": "S", "keyName": "K", "keyValue": "V", "keyType": "string", "utf8": false } } },
                { "name": "s", "install": { "action": "supportData", "arguments": { "source": "{supportDir}/app", "target": "{app}", "type": "folder", "overwrite": true } } },
                { "name": "x", "install": { "action": "deleteData", "arguments": { "target": "{app}/x.ini", "type": "file" } } },
                { "name": "p", "install": { "action": "savePath", "arguments": { "savePath": "{userdocs}/Game", "type": "folder" } } },
                { "name": "e", "install": { "action": "Execute", "arguments": { "executable": "galaxy_game.exe", "argument": "", "runAsAdmin": true, "workingDir": "" } } },
                { "name": "b", "install": { "action": "installSDB", "arguments": { "GUID": "{8acc20fc}", "sdbFile": "{app}/game.sdb" } } }
              ]
            }
            """);

        Assert.Equal(42, script.ProductId);
        Assert.Collection(
            script.Entries.Select(entry => entry.Install ?? entry.Uninstall),
            operation => Assert.Equal(RegistryValueType.String, Assert.IsType<SetRegistry>(operation).Type),
            operation => Assert.Equal(RegistryRoot.CurrentUser, Assert.IsType<DeleteRegistry>(operation).Root),
            operation => Assert.Equal("K", Assert.IsType<SetIni>(operation).Key),
            operation => Assert.True(Assert.IsType<SupportData>(operation).Overwrite),
            operation => Assert.False(Assert.IsType<DeleteData>(operation).IsFolder),
            operation => Assert.Equal("{userdocs}/Game", Assert.IsType<SavePath>(operation).Path),
            operation =>
            {
                var execute = Assert.IsType<Execute>(operation);
                Assert.True(execute.RunAsAdmin);
                Assert.Null(execute.Arguments);
                Assert.Null(execute.WorkingDirectory);
            },
            operation => Assert.Equal("{app}/game.sdb", Assert.IsType<InstallSdb>(operation).File));
    }

    [Fact]
    public void Is_lenient_about_case_and_empty_conditions()
    {
        // Seen: "ValueData" capitalised, "conditions": "" instead of a list, and "action": "" on the entry.
        var script = GameScript.Parse("""
            {
              "productId": 7,
              "actions": [
                { "name": "a", "action": "", "install": { "action": "setRegistry", "arguments": { "root": "HKLM", "subkey": "S", "ValueName": "N", "ValueData": "$00000032", "ValueType": "DWORD", "conditions": "" } } },
                { "name": "b", "install": { "action": "setIni", "arguments": { "conditions": ["onLanguageChange", "onlyOnce"], "filename": "f", "section": "s", "keyName": "k", "keyValue": "v" } } }
              ]
            }
            """);

        var registry = Assert.IsType<SetRegistry>(script.Entries[0].Install);
        Assert.Equal(("N", "$00000032", RegistryValueType.DWord), (registry.ValueName, registry.Data, registry.Type!.Value));
        Assert.Equal(ScriptConditions.None, registry.Conditions);
        Assert.Equal(ScriptConditions.OnLanguageChange | ScriptConditions.OnlyOnce, script.Entries[1].Install!.Conditions);
    }

    [Fact]
    public void A_malformed_entry_does_not_sink_the_script()
    {
        var script = GameScript.Parse("""
            { "productId": "1", "actions": [
              { "name": "broken", "install": { "action": "setRegistry", "arguments": { "root": "HKXX", "subkey": "S" } } },
              { "name": "fine", "install": { "action": "savePath", "arguments": { "savePath": "{app}" } } }
            ] }
            """);

        Assert.Contains("HKXX", Assert.IsType<UnknownOperation>(script.Entries[0].Install).Action);
        Assert.IsType<SavePath>(script.Entries[1].Install);
    }

    [Fact]
    public void A_script_without_a_product_is_refused() =>
        Assert.Throws<InvalidDataException>(() => GameScript.Parse("""{ "actions": [] }"""));

    [Theory]
    [InlineData(new string[0], "en-US", true)]
    [InlineData(new[] { "*" }, "de-DE", true)]
    [InlineData(new[] { "en" }, "en-US", true)]
    [InlineData(new[] { "en-US" }, "en", true)]
    [InlineData(new[] { "de-DE" }, "en-US", false)]
    public void Matches_languages_by_tag_or_primary_language(string[] languages, string language, bool applies) =>
        Assert.Equal(applies, new ScriptEntry { Name = "e", Languages = languages }.AppliesTo(language, is64Bit: true));

    [Fact]
    public void Matches_windows_bitness()
    {
        var entry = new ScriptEntry { Name = "e", OsBitness = ["64"] };

        Assert.True(entry.AppliesTo("en-US", is64Bit: true));
        Assert.False(entry.AppliesTo("en-US", is64Bit: false));
    }
}
