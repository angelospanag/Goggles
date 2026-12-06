using System.ComponentModel;
using System.Globalization;
using Goggles.Core.Launching;

namespace Goggles.Core.Setup;

/// <summary>
/// Applies a Windows build's install scripts (<c>goggame-{productId}.script</c>, one per product at
/// the install root) — what Galaxy does after copying the files, and what some games will not start
/// without: Disney's Hercules says "Run SETUP from the CD" until its registry keys exist.
/// </summary>
/// <remarks>
/// <para>
/// Heroic runs GOG's own <c>scriptinterpreter.exe</c> for this; Goggles interprets the script itself.
/// Every action seen in a survey of real scripts is handled. One it does not know is skipped and
/// reported, never guessed at.
/// </para>
/// <para>
/// Setup runs before Play rather than after a download, because the environment (which bottle) is
/// chosen per game and can change. It runs again when the installed build, the language or the
/// environment differs from the last run recorded in <see cref="SetupRecord"/>, and per entry
/// follows the script's <see cref="ScriptConditions"/>.
/// </para>
/// <para>
/// Registry changes are imported in the 32-bit view (<c>reg import /reg:32</c>): GOG's interpreter is
/// a 32-bit program, so on 64-bit Windows its <c>HKLM\Software</c> keys land in <c>WOW6432Node</c>,
/// which is where the games look for them.
/// </para>
/// </remarks>
public sealed class GameSetup(SetupRecord record, string? supportRoot = null)
{
    public string SupportRoot { get; } = supportRoot ?? DefaultSupportRoot();

    public static string DefaultSupportRoot() => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles",
        "support");

    /// <summary>
    /// Where a game's support files go — the download engine's support directory. Each product's are
    /// in a subfolder named by its id, which is that product's <c>{supportDir}</c>.
    /// </summary>
    public string SupportDirectoryFor(long productId) =>
        Path.Combine(SupportRoot, productId.ToString(CultureInfo.InvariantCulture));

    /// <summary>
    /// The environment a build of <paramref name="os"/> runs in: Windows itself, or the runner's
    /// prefix. Null when there is none, which includes every non-Windows build.
    /// </summary>
    public static IWindowsEnvironment? EnvironmentFor(string os, WindowsRunner? runner) =>
        os != "windows" ? null
        : OperatingSystem.IsWindows() ? new NativeWindowsEnvironment()
        : runner?.PrefixPath is not null ? new WineEnvironment(runner)
        : null;

    /// <summary>The install's scripts, the base product's first.</summary>
    /// <exception cref="InvalidDataException">A script cannot be read.</exception>
    public static async Task<IReadOnlyList<GameScript>> LoadScriptsAsync(
        string installPath,
        long productId,
        CancellationToken cancellationToken = default)
    {
        if (!Directory.Exists(installPath))
        {
            return [];
        }

        var scripts = new List<GameScript>();
        foreach (var file in Directory.EnumerateFiles(installPath, "goggame-*.script"))
        {
            scripts.Add(GameScript.Parse(await File.ReadAllTextAsync(file, cancellationToken).ConfigureAwait(false)));
        }

        return [.. scripts.OrderBy(script => script.ProductId != productId).ThenBy(script => script.ProductId)];
    }

    /// <summary>
    /// Applies the install's scripts in <paramref name="environment"/> if this build, language and
    /// environment have not had them yet. Cheap when they have: one small file read.
    /// </summary>
    /// <param name="language">The language the build was resolved for, e.g. <c>en-US</c>.</param>
    /// <param name="log">Receives a line per step, and what helper programs print.</param>
    /// <exception cref="InvalidDataException">A script cannot be read.</exception>
    public async Task<SetupReport> InstallAsync(
        long productId,
        string installPath,
        string language,
        IWindowsEnvironment environment,
        TextWriter? log = null,
        CancellationToken cancellationToken = default)
    {
        var scripts = await LoadScriptsAsync(installPath, productId, cancellationToken).ConfigureAwait(false);
        if (scripts.Count == 0)
        {
            return SetupReport.NotNeeded;
        }

        var buildId = (await GameLauncher.ReadInfoAsync(installPath, productId, cancellationToken).ConfigureAwait(false))?.BuildId;
        var previous = record.Read(productId, environment.Id);
        var firstRun = previous is null;
        var versionChanged = previous?.BuildId is null || previous.BuildId != buildId;
        var languageChanged = previous?.Language != language;

        if (!firstRun && !versionChanged && !languageChanged)
        {
            return SetupReport.NotNeeded;
        }

        var doneOnce = new HashSet<string>(previous?.DoneOnce ?? [], StringComparer.Ordinal);
        bool ShouldRun(ScriptConditions conditions, string key) =>
            conditions.HasFlag(ScriptConditions.OnlyOnce) ? !doneOnce.Contains(key)
            : conditions.HasFlag(ScriptConditions.OnLanguageChange) || conditions.HasFlag(ScriptConditions.OnVersionChange)
                ? firstRun ||
                  (conditions.HasFlag(ScriptConditions.OnLanguageChange) && languageChanged) ||
                  (conditions.HasFlag(ScriptConditions.OnVersionChange) && versionChanged)
                : true;

        log?.WriteLine($"Setting up {productId} (build {buildId ?? "unknown"}, {language}) in {environment.Id}");
        var run = new Run(this, productId, installPath, language, environment, log);
        var report = await run.ApplyAsync(scripts, uninstall: false, ShouldRun, doneOnce, cancellationToken).ConfigureAwait(false);

        record.Write(productId, environment.Id, new SetupState
        {
            BuildId = report.Incomplete ? null : buildId,
            Language = language,
            DoneOnce = [.. doneOnce.Order(StringComparer.Ordinal)],
        });

        return report;
    }

    /// <summary>
    /// Runs the scripts' uninstall steps in <paramref name="environment"/> (when there is one), then
    /// deletes the game's support files and forgets its setup. Call before the install is deleted,
    /// since the scripts are read from it.
    /// </summary>
    public async Task<SetupReport> UninstallAsync(
        long productId,
        string installPath,
        string language,
        IWindowsEnvironment? environment,
        TextWriter? log = null,
        CancellationToken cancellationToken = default)
    {
        var report = SetupReport.NotNeeded;
        if (environment is not null)
        {
            var scripts = await LoadScriptsAsync(installPath, productId, cancellationToken).ConfigureAwait(false);
            if (scripts.Count > 0)
            {
                log?.WriteLine($"Removing {productId} from {environment.Id}");
                var run = new Run(this, productId, installPath, language, environment, log);
                report = await run.ApplyAsync(scripts, uninstall: true, (_, _) => true, [], cancellationToken).ConfigureAwait(false);
            }
        }

        var support = SupportDirectoryFor(productId);
        if (Directory.Exists(support))
        {
            Directory.Delete(support, recursive: true);
        }

        record.Forget(productId);
        return report;
    }

    /// <summary>One pass over the scripts, in one environment.</summary>
    private sealed class Run(GameSetup setup, long productId, string installPath, string language, IWindowsEnvironment environment, TextWriter? log)
    {
        private readonly RegistryFile _registry = new();
        private readonly List<string> _registryOnce = [];
        private readonly List<string> _problems = [];
        private int _applied;
        private bool _incomplete;

        public async Task<SetupReport> ApplyAsync(
            IReadOnlyList<GameScript> scripts,
            bool uninstall,
            Func<ScriptConditions, string, bool> shouldRun,
            HashSet<string> doneOnce,
            CancellationToken cancellationToken)
        {
            foreach (var script in scripts)
            {
                var paths = new ScriptPaths(
                    installPath,
                    Path.Combine(setup.SupportDirectoryFor(productId), script.ProductId.ToString(CultureInfo.InvariantCulture)),
                    script.ProductId,
                    environment);

                foreach (var entry in script.Entries)
                {
                    if ((uninstall ? entry.Uninstall : entry.Install) is not { } operation ||
                        !entry.AppliesTo(language, environment.Is64Bit))
                    {
                        continue;
                    }

                    var key = $"{script.ProductId}:{entry.Name}";
                    if (!shouldRun(operation.Conditions, key))
                    {
                        log?.WriteLine($"  - {entry.Name}: already done");
                        continue;
                    }

                    if (await StepAsync(entry.Name, operation, paths, cancellationToken).ConfigureAwait(false) &&
                        operation.Conditions.HasFlag(ScriptConditions.OnlyOnce))
                    {
                        // Registry steps only happen when the batch is imported.
                        (operation is SetRegistry or DeleteRegistry ? _registryOnce : (ICollection<string>)doneOnce).Add(key);
                    }
                }
            }

            if (await FlushRegistryAsync(cancellationToken).ConfigureAwait(false))
            {
                doneOnce.UnionWith(_registryOnce);
            }

            return new SetupReport { Ran = true, Applied = _applied, Problems = _problems, Incomplete = _incomplete };
        }

        /// <summary>One step; false when it was not done. Failures are reported, not thrown.</summary>
        private async Task<bool> StepAsync(string name, ScriptOperation operation, ScriptPaths paths, CancellationToken cancellationToken)
        {
            try
            {
                switch (operation)
                {
                    case SetRegistry set:
                        _registry.Add(
                            set with { Subkey = paths.Value(set.Subkey) },
                            set.Data is null || set.Type is not (null or RegistryValueType.String) ? set.Data : paths.Value(set.Data));
                        break;

                    case DeleteRegistry delete:
                        _registry.DeleteKey(delete.Root, paths.Value(delete.Subkey));
                        break;

                    case SetIni ini:
                        IniFile.Set(paths.File(ini.File), ini.Section, ini.Key, paths.Value(ini.Value), ini.Utf8);
                        break;

                    case SupportData data:
                        CopySupportData(data, paths);
                        break;

                    case DeleteData delete:
                        DeleteData(delete, paths);
                        break;

                    case SavePath:
                        break;

                    case Execute execute:
                        // A helper may read what earlier steps wrote.
                        await FlushRegistryAsync(cancellationToken).ConfigureAwait(false);
                        return await ExecuteAsync(name, execute, paths, cancellationToken).ConfigureAwait(false);

                    case InstallSdb sdb:
                        await FlushRegistryAsync(cancellationToken).ConfigureAwait(false);
                        return await InstallSdbAsync(name, sdb, paths, cancellationToken).ConfigureAwait(false);

                    case UnknownOperation unknown:
                        Report(name, $"unknown action '{unknown.Action}', skipped");
                        return false;
                }

                _applied++;
                log?.WriteLine($"  ✓ {name}: {Describe(operation)}");
                return true;
            }
            catch (Exception exception) when (exception is InvalidDataException or IOException or UnauthorizedAccessException
                                                  or FormatException)
            {
                // A file or registry step that failed would leave the game half set up, so the next
                // Play tries again.
                _incomplete = true;
                Report(name, exception.Message);
                return false;
            }
        }

        private static string Describe(ScriptOperation operation) => operation switch
        {
            SetRegistry set => $"registry {set.Subkey}{(set.ValueName is { } value ? $" [{value}]" : "")}",
            DeleteRegistry delete => $"delete registry {delete.Subkey}",
            SetIni ini => $"{ini.File} [{ini.Section}] {ini.Key}",
            SupportData data => $"{data.Source ?? "(new folder)"} → {data.Target}",
            DeleteData delete => $"delete {delete.Target}",
            SavePath save => $"saves in {save.Path}",
            _ => operation.GetType().Name,
        };

        private static void CopySupportData(SupportData data, ScriptPaths paths)
        {
            var target = paths.File(data.Target);
            if (data.Source is null)
            {
                Directory.CreateDirectory(target);
                return;
            }

            var source = paths.File(data.Source);
            if (!data.IsFolder)
            {
                Directory.CreateDirectory(Path.GetDirectoryName(target)!);
                if (data.Overwrite || !File.Exists(target))
                {
                    File.Copy(source, target, overwrite: true);
                }

                return;
            }

            if (!Directory.Exists(source))
            {
                throw new DirectoryNotFoundException($"{data.Source} is not there to copy.");
            }

            foreach (var file in Directory.EnumerateFiles(source, "*", SearchOption.AllDirectories))
            {
                var destination = Path.Combine(target, Path.GetRelativePath(source, file));
                Directory.CreateDirectory(Path.GetDirectoryName(destination)!);
                if (data.Overwrite || !File.Exists(destination))
                {
                    File.Copy(file, destination, overwrite: true);
                }
            }
        }

        private static void DeleteData(DeleteData delete, ScriptPaths paths)
        {
            var target = paths.File(delete.Target);
            if (delete.IsFolder)
            {
                // Never a whole root: the install, the support directory or the user's profile.
                if (target == paths.InstallPath || target == paths.SupportPath)
                {
                    throw new InvalidDataException($"Refusing to delete {target}.");
                }

                if (Directory.Exists(target))
                {
                    Directory.Delete(target, recursive: true);
                }
            }
            else if (File.Exists(target))
            {
                File.Delete(target);
            }
        }

        /// <summary>
        /// Helpers are best effort: under Wine, <c>firewall.cmd</c> and <c>directplay.cmd</c> fail
        /// harmlessly, and retrying them before every Play would help nothing. So a failure is
        /// reported but does not mark the setup incomplete.
        /// </summary>
        private async Task<bool> ExecuteAsync(string name, Execute execute, ScriptPaths paths, CancellationToken cancellationToken)
        {
            string executable;
            string workingDirectory;
            try
            {
                executable = FindExecutable(execute.Executable, paths);
                workingDirectory = execute.WorkingDirectory is { } directory
                    ? paths.File(directory, paths.InstallPath)
                    : Path.GetDirectoryName(executable)!;
            }
            catch (Exception exception) when (exception is InvalidDataException or FileNotFoundException)
            {
                Report(name, exception.Message);
                return false;
            }

            var arguments = execute.Arguments is { } line ? WindowsCommandLine.Split(paths.Value(line)) : [];
            var command = Path.GetExtension(executable).ToLowerInvariant() is ".cmd" or ".bat"
                ? new WindowsCommand("cmd", ["/c", environment.ToWindowsPath(executable), .. arguments], workingDirectory, execute.RunAsAdmin)
                : new WindowsCommand(executable, arguments, workingDirectory, execute.RunAsAdmin);

            log?.WriteLine($"  > {name}: {execute.Executable}");
            return await RunHelperAsync(name, Path.GetFileName(executable), command, cancellationToken).ConfigureAwait(false);
        }

        private async Task<bool> InstallSdbAsync(string name, InstallSdb sdb, ScriptPaths paths, CancellationToken cancellationToken)
        {
            if (!environment.SupportsCompatibilityDatabases)
            {
                log?.WriteLine($"  - {name}: compatibility database skipped; Wine has none");
                return false;
            }

            string file;
            try
            {
                file = paths.File(sdb.File);
            }
            catch (InvalidDataException exception)
            {
                Report(name, exception.Message);
                return false;
            }

            return await RunHelperAsync(name, "sdbinst", new WindowsCommand("sdbinst", ["-q", file], paths.InstallPath, Elevated: true), cancellationToken)
                .ConfigureAwait(false);
        }

        private async Task<bool> RunHelperAsync(string name, string program, WindowsCommand command, CancellationToken cancellationToken)
        {
            try
            {
                var exitCode = await environment.RunAsync(command, log, cancellationToken).ConfigureAwait(false);
                if (exitCode != 0)
                {
                    Report(name, $"{program} exited with {exitCode}");
                    return false;
                }

                _applied++;
                log?.WriteLine($"  ✓ {name}");
                return true;
            }
            catch (Exception exception) when (exception is Win32Exception or TimeoutException or IOException)
            {
                Report(name, exception.Message);
                return false;
            }
        }

        /// <summary>A bare name is a support file (<c>galaxy_*.exe</c>) or, failing that, the game's.</summary>
        private static string FindExecutable(string template, ScriptPaths paths)
        {
            var path = paths.File(template, paths.SupportPath);
            if (!File.Exists(path) && !template.Contains('{') && !template.Contains('%'))
            {
                path = paths.File(template, paths.InstallPath);
            }

            return File.Exists(path) ? path : throw new FileNotFoundException($"{template} is not in the install or its support files.");
        }

        /// <summary>Imports the registry changes collected so far; false if that failed.</summary>
        private async Task<bool> FlushRegistryAsync(CancellationToken cancellationToken)
        {
            if (_registry.IsEmpty)
            {
                return true;
            }

            var file = Path.Combine(Path.GetTempPath(), $"goggles-setup-{productId}-{Guid.NewGuid():N}.reg");
            try
            {
                await File.WriteAllBytesAsync(file, _registry.ToBytes(), cancellationToken).ConfigureAwait(false);
                log?.WriteLine($"  > importing registry changes");
                var exitCode = await environment.RunAsync(
                    new WindowsCommand("reg", ["import", environment.ToWindowsPath(file), "/reg:32"], installPath, Elevated: true),
                    log,
                    cancellationToken).ConfigureAwait(false);

                if (exitCode != 0)
                {
                    throw new IOException($"reg import exited with {exitCode}");
                }

                return true;
            }
            catch (Exception exception) when (exception is IOException or Win32Exception or TimeoutException or UnauthorizedAccessException)
            {
                _incomplete = true;
                Report("registry", exception.Message);
                return false;
            }
            finally
            {
                _registry.Clear();
                File.Delete(file);
            }
        }

        private void Report(string name, string problem)
        {
            _problems.Add($"{name}: {problem}");
            log?.WriteLine($"  ✗ {name}: {problem}");
        }
    }
}

/// <summary>What a setup did.</summary>
public sealed record SetupReport
{
    public static SetupReport NotNeeded { get; } = new();

    /// <summary>False when there was nothing to do: no scripts, or already applied.</summary>
    public bool Ran { get; init; }

    public int Applied { get; init; }

    /// <summary>Steps skipped or failed, one line each.</summary>
    public IReadOnlyList<string> Problems { get; init; } = [];

    /// <summary>A file or registry step failed, so the next setup runs the script again.</summary>
    public bool Incomplete { get; init; }
}
