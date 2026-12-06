using Goggles.Core.Setup;
using Goggles.Core.Tests.TestDoubles;

namespace Goggles.Core.Tests.Setup;

public class GameSetupTests : IDisposable
{
    private const long ProductId = 1117508714;

    private readonly string _root = Directory.CreateTempSubdirectory("goggles-setup").FullName;
    private readonly FakeWindowsEnvironment _windows;
    private readonly GameSetup _setup;

    public GameSetupTests()
    {
        _windows = new FakeWindowsEnvironment(Path.Combine(_root, "bottle"));
        _setup = new GameSetup(new SetupRecord(Path.Combine(_root, "record")), Path.Combine(_root, "support"));
        Directory.CreateDirectory(Install);
        InstalledBuild("build-1");
    }

    private string Install => Path.Combine(_root, "install");

    private string Support => Path.Combine(_root, "support", ProductId.ToString(), ProductId.ToString());

    public void Dispose() => Directory.Delete(_root, recursive: true);

    [Fact]
    public async Task Writes_the_registry_keys_in_one_import_in_the_32_bit_view()
    {
        // Trimmed from Hercules, which refuses to start without these.
        Script("""
            { "name": "registryKey0", "install": { "action": "setRegistry", "arguments": { "deleteSubkeys": true, "root": "HKLM", "subkey": "Software\\Disney Interactive\\Hercules" } } },
            { "name": "registryKey1", "install": { "action": "setRegistry", "arguments": { "root": "HKLM", "subkey": "Software\\Disney Interactive\\Hercules\\1.00", "valueData": "DATA\\", "valueName": "DATA", "valueType": "string" } } }
            """);

        var report = await InstallAsync();

        var import = Assert.Single(_windows.Commands);
        Assert.Equal(["import", import.Arguments[1], "/reg:32"], import.Arguments);
        var registry = Assert.Single(_windows.RegistryImports);
        Assert.Contains("[-HKEY_LOCAL_MACHINE\\Software\\Disney Interactive\\Hercules]", registry);
        Assert.Contains("\"DATA\"=\"DATA\\\\\"", registry);
        Assert.Equal(2, report.Applied);
        Assert.Empty(report.Problems);
    }

    [Fact]
    public async Task Runs_once_per_build_and_environment()
    {
        Script(Registry("a"));

        Assert.True((await InstallAsync()).Ran);
        Assert.False((await InstallAsync()).Ran);
        Assert.True((await InstallAsync(new FakeWindowsEnvironment(Path.Combine(_root, "bottle2")) { Id = "fake:other" })).Ran);

        InstalledBuild("build-2");
        Assert.True((await InstallAsync()).Ran);
    }

    [Fact]
    public async Task Follows_each_entrys_conditions_after_the_first_run()
    {
        Script(
            Registry("always"),
            Registry("once", """ "conditions": ["onlyOnce"], """),
            Registry("language", """ "conditions": ["onLanguageChange"], """),
            Registry("version", """ "conditions": ["onVersionChange"], """));
        await InstallAsync();

        InstalledBuild("build-2");
        await InstallAsync();

        var second = _windows.RegistryImports[^1];
        Assert.Contains("always", second);
        Assert.Contains("version", second);
        Assert.DoesNotContain("once", second);
        Assert.DoesNotContain("language", second);
    }

    [Fact]
    public async Task Skips_entries_for_other_languages_and_bitness()
    {
        Script("""
            { "name": "en", "languages": ["en"], "install": { "action": "setIni", "arguments": { "filename": "{app}/en.ini", "section": "s", "keyName": "k", "keyValue": "v" } } },
            { "name": "de", "languages": ["de-DE"], "install": { "action": "setIni", "arguments": { "filename": "{app}/de.ini", "section": "s", "keyName": "k", "keyValue": "v" } } },
            { "name": "32", "osBitness": ["32"], "install": { "action": "setIni", "arguments": { "filename": "{app}/32.ini", "section": "s", "keyName": "k", "keyValue": "v" } } }
            """);

        await InstallAsync();

        Assert.True(File.Exists(Path.Combine(Install, "en.ini")));
        Assert.False(File.Exists(Path.Combine(Install, "de.ini")));
        Assert.False(File.Exists(Path.Combine(Install, "32.ini")));
    }

    [Fact]
    public async Task Writes_ini_values_with_windows_paths()
    {
        Script("""
            { "name": "ini", "install": { "action": "setIni", "arguments": { "filename": "{app}\\System\\game.ini", "section": "Engine", "keyName": "Path", "keyValue": "{app}\\Data" } } }
            """);

        await InstallAsync();

        Assert.Contains(
            $"Path={_windows.ToWindowsPath(Install)}\\Data",
            await File.ReadAllTextAsync(Path.Combine(Install, "System", "game.ini"), TestContext.Current.CancellationToken));
    }

    [Fact]
    public async Task Copies_support_files_into_the_install_keeping_what_is_there_unless_told_to_overwrite()
    {
        Directory.CreateDirectory(Path.Combine(Support, "app"));
        File.WriteAllText(Path.Combine(Support, "app", "lure.ini"), "default");
        File.WriteAllText(Path.Combine(Support, "app", "saves.dat"), "template");
        File.WriteAllText(Path.Combine(Install, "saves.dat"), "the player's");
        Script("""
            { "name": "config", "install": { "action": "supportData", "arguments": { "source": "{supportDir}/app", "target": "{app}", "type": "folder" } } },
            { "name": "folder", "install": { "action": "supportData", "arguments": { "target": "{userdocs}/../Saved Games/Game", "type": "folder" } } }
            """);

        await InstallAsync();

        Assert.Equal("default", File.ReadAllText(Path.Combine(Install, "lure.ini")));
        Assert.Equal("the player's", File.ReadAllText(Path.Combine(Install, "saves.dat")));
        Assert.True(Directory.Exists(Path.Combine(_windows.UserProfile, "Saved Games", "Game")));
    }

    [Fact]
    public async Task Runs_helpers_from_the_support_files_and_batch_files_through_cmd()
    {
        Directory.CreateDirectory(Support);
        File.WriteAllText(Path.Combine(Support, "galaxy_game_2.0.exe"), "");
        File.WriteAllText(Path.Combine(Install, "directplay.cmd"), "");
        Script("""
            { "name": "helper", "install": { "action": "Execute", "arguments": { "executable": "galaxy_game_2.0.exe", "runAsAdmin": true } } },
            { "name": "dplay", "install": { "action": "Execute", "arguments": { "executable": "directplay.cmd", "runAsAdmin": true } } }
            """);

        var report = await InstallAsync();

        Assert.Equal(Path.Combine(Support, "galaxy_game_2.0.exe"), _windows.Commands[0].Executable);
        Assert.True(_windows.Commands[0].Elevated);
        Assert.Equal(["/c", _windows.ToWindowsPath(Path.Combine(Install, "directplay.cmd"))], _windows.Commands[1].Arguments);
        Assert.Equal(2, report.Applied);
    }

    [Fact]
    public async Task A_failing_helper_is_reported_but_not_retried()
    {
        File.WriteAllText(Path.Combine(Install, "firewall.cmd"), "");
        _windows.ExitCodes["firewall.cmd"] = 1;
        Script("""
            { "name": "firewall", "install": { "action": "Execute", "arguments": { "executable": "{app}/firewall.cmd" } } }
            """);

        var report = await InstallAsync();

        Assert.Contains("firewall: firewall.cmd exited with 1", report.Problems);
        Assert.False(report.Incomplete);
        Assert.False((await InstallAsync()).Ran);
    }

    [Fact]
    public async Task A_failed_registry_import_is_retried_next_time()
    {
        _windows.ExitCodes["reg"] = 1;
        Script(Registry("a"));

        Assert.True((await InstallAsync()).Incomplete);

        _windows.ExitCodes["reg"] = 0;
        Assert.True((await InstallAsync()).Ran);
    }

    [Fact]
    public async Task Refuses_paths_outside_the_games_folders()
    {
        Script("""
            { "name": "escape", "install": { "action": "deleteData", "arguments": { "target": "{app}/../../important.txt", "type": "file" } } }
            """);
        File.WriteAllText(Path.Combine(_root, "important.txt"), "keep");

        var report = await InstallAsync();

        Assert.True(File.Exists(Path.Combine(_root, "important.txt")));
        Assert.True(report.Incomplete);
        Assert.Single(report.Problems);
    }

    [Fact]
    public async Task Reports_actions_it_does_not_know()
    {
        Script("""{ "name": "mystery", "install": { "action": "rebootComputer", "arguments": {} } }""");

        var report = await InstallAsync();

        Assert.Equal(["mystery: unknown action 'rebootComputer', skipped"], report.Problems);
    }

    [Fact]
    public async Task Skips_compatibility_databases_under_wine()
    {
        Script("""{ "name": "sdb", "install": { "action": "installSDB", "arguments": { "sdbFile": "{app}/game.sdb" } } }""");

        var report = await InstallAsync();

        Assert.Empty(_windows.Commands);
        Assert.Empty(report.Problems);
    }

    [Fact]
    public async Task Uninstalling_runs_the_uninstall_steps_and_forgets_the_game()
    {
        Directory.CreateDirectory(Support);
        Script("""
            { "name": "key", "uninstall": { "action": "delRegistry", "arguments": { "root": "HKEY_CURRENT_USER", "subkey": "Software/Studio/Game" } } }
            """);
        await InstallAsync();

        await _setup.UninstallAsync(ProductId, Install, "en-US", _windows, cancellationToken: TestContext.Current.CancellationToken);

        Assert.Contains("[-HKEY_CURRENT_USER\\Software\\Studio\\Game]", Assert.Single(_windows.RegistryImports));
        Assert.False(Directory.Exists(Path.GetDirectoryName(Support)));
        Assert.True((await InstallAsync()).Ran);
    }

    [Fact]
    public async Task No_script_means_nothing_to_do()
    {
        Assert.False((await InstallAsync()).Ran);
        Assert.Empty(_windows.Commands);
    }

    private Task<SetupReport> InstallAsync(FakeWindowsEnvironment? windows = null) =>
        _setup.InstallAsync(ProductId, Install, "en-US", windows ?? _windows, cancellationToken: TestContext.Current.CancellationToken);

    private void InstalledBuild(string buildId) => File.WriteAllText(
        Path.Combine(Install, $"goggame-{ProductId}.info"),
        $$"""{ "gameId": "{{ProductId}}", "buildId": "{{buildId}}", "playTasks": [] }""");

    private void Script(params string[] entries) => File.WriteAllText(
        Path.Combine(Install, $"goggame-{ProductId}.script"),
        $$"""{ "productId": "{{ProductId}}", "actions": [{{string.Join(",", entries)}}] }""");

    private static string Registry(string name, string conditions = "") =>
        $$"""{ "name": "{{name}}", "install": { "action": "setRegistry", "arguments": { {{conditions}} "root": "HKCU", "subkey": "Software\\Test", "valueName": "{{name}}", "valueData": "1", "valueType": "dword" } } }""";
}
