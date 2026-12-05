using System.Diagnostics;
using System.Text.Json;
using Goggles.Core.Manifests;

namespace Goggles.Core.Launching;

/// <summary>
/// Starts an installed game, using the play tasks GOG ships with the build.
/// </summary>
public sealed class GameLauncher
{
    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        PropertyNameCaseInsensitive = true,
    };

    /// <summary>
    /// Finds the <c>goggame-{productId}.info</c> file for an install, or null if it has none.
    /// </summary>
    /// <remarks>
    /// macOS builds put it inside the application bundle rather than at the install root.
    /// </remarks>
    public static string? FindInfoFile(string installDirectory, long productId)
    {
        var name = $"goggame-{productId}.info";

        string[] candidates =
        [
            Path.Combine(installDirectory, name),
            Path.Combine(installDirectory, "Contents", "Resources", name),
        ];

        return candidates.FirstOrDefault(File.Exists);
    }

    public static async Task<GameInfo?> ReadInfoAsync(
        string installDirectory,
        long productId,
        CancellationToken cancellationToken = default)
    {
        if (FindInfoFile(installDirectory, productId) is not { } path)
        {
            return null;
        }

        await using var stream = File.OpenRead(path);

        try
        {
            return await JsonSerializer
                .DeserializeAsync<GameInfo>(stream, JsonOptions, cancellationToken)
                .ConfigureAwait(false);
        }
        catch (JsonException exception)
        {
            throw new InvalidDataException($"Could not read '{path}': {exception.Message}", exception);
        }
    }

    /// <summary>
    /// Works out what "Play" should start: the primary runnable task, or the first runnable one if
    /// the build never marks a primary.
    /// </summary>
    public static LaunchTarget? ResolveTarget(GameInfo info, string installDirectory)
    {
        var runnable = info.PlayTasks.Where(task => task.IsRunnable).ToList();
        var task = runnable.FirstOrDefault(candidate => candidate.IsPrimary) ?? runnable.FirstOrDefault();

        if (task?.Path is not { Length: > 0 } path)
        {
            return null;
        }

        // The info file is content shipped by a third party; a path escaping the install directory
        // is treated the same way as one in a manifest.
        var executable = Path.Combine(installDirectory, ManifestResolver.ToRelativePath(path));

        var workingDirectory = task.WorkingDir is { Length: > 0 } relative
            ? Path.Combine(installDirectory, ManifestResolver.ToRelativePath(relative))
            : Path.GetDirectoryName(executable) ?? installDirectory;

        return new LaunchTarget
        {
            Name = task.Name ?? info.Name ?? "Game",
            Executable = executable,
            Arguments = task.Arguments,
            WorkingDirectory = workingDirectory,
            // A macOS build is an application bundle: handing the bundle to LaunchServices gets the
            // dock icon, activation and entitlements that exec'ing the inner binary does not.
            Bundle = FindEnclosingBundle(installDirectory, executable),
        };
    }

    /// <summary>Convenience: read the info file and resolve in one step.</summary>
    public static async Task<LaunchTarget?> ResolveTargetAsync(
        string installDirectory,
        long productId,
        CancellationToken cancellationToken = default)
    {
        var info = await ReadInfoAsync(installDirectory, productId, cancellationToken).ConfigureAwait(false);

        return info is null ? null : ResolveTarget(info, installDirectory);
    }

    /// <summary>Starts the game and returns the process, or null if the platform detached it.</summary>
    /// <param name="target">What to start, from <see cref="ResolveTarget"/>.</param>
    /// <param name="runner">
    /// Runs a Windows build through Wine or CrossOver; null to start the build natively.
    /// </param>
    /// <param name="logPath">
    /// Where to write everything the game (or its runner) prints, replacing any earlier log; null to
    /// discard it. This is how a runner that fails at once becomes visible.
    /// </param>
    /// <exception cref="FileNotFoundException">
    /// The executable named by the play task is missing, or the runner is no longer installed.
    /// </exception>
    public Process? Launch(LaunchTarget target, WindowsRunner? runner = null, string? logPath = null)
    {
        if (!File.Exists(target.Executable))
        {
            throw new FileNotFoundException(
                $"'{target.Name}' points at {target.Executable}, which is not there.",
                target.Executable);
        }

        if (runner is not null)
        {
            if (!runner.IsAvailable)
            {
                throw new FileNotFoundException(
                    $"{runner.DisplayName} is not installed at {runner.Executable} any more.",
                    runner.Executable);
            }

            // A Windows .exe needs no executable bit and no bundle handling; the runner owns how
            // it starts.
            return StartDetached(runner.CreateStartInfo(target), logPath);
        }

        EnsureExecutable(target.Executable);

        // With a log wanted, the bundle's binary is run directly instead: `open` hands the process to
        // LaunchServices, and its output never comes back to us.
        if (target.Bundle is { Length: > 0 } bundle && OperatingSystem.IsMacOS() && logPath is null)
        {
            // Deliberately without -n: if the game is already running, bring it to the front rather
            // than starting a second copy of it. -W keeps `open` running until the app quits, so the
            // returned process says when the game has exited — what cloud saves sync after.
            var open = new ProcessStartInfo("open");
            open.ArgumentList.Add("-W");
            open.ArgumentList.Add(bundle);

            return StartDetached(open, logPath: null);
        }

        var startInfo = new ProcessStartInfo(target.Executable)
        {
            WorkingDirectory = target.WorkingDirectory,
        };

        if (target.Arguments is { Length: > 0 } arguments)
        {
            startInfo.Arguments = arguments;
        }

        return StartDetached(startInfo, logPath);
    }

    /// <summary>
    /// Starts a child without letting it share our console.
    /// </summary>
    /// <remarks>
    /// An inherited pipe that nobody drains fills after a few dozen kilobytes and then blocks the
    /// writer. Games log freely, so a launched game can sit there doing nothing until the parent
    /// exits and the pipe breaks — which looks exactly like "it only starts when I close Goggles".
    /// Both streams are therefore always redirected and drained — into the log when there is one,
    /// otherwise nowhere — and stdin is closed so nothing can block waiting to be typed at.
    /// </remarks>
    private static Process? StartDetached(ProcessStartInfo startInfo, string? logPath)
    {
        startInfo.UseShellExecute = false;
        startInfo.RedirectStandardInput = true;
        startInfo.RedirectStandardOutput = true;
        startInfo.RedirectStandardError = true;

        var log = logPath is null ? null : LaunchLog.Create(logPath, startInfo);
        var process = new Process { StartInfo = startInfo };

        try
        {
            if (!process.Start())
            {
                log?.Close("the process did not start");
                process.Dispose();
                return null;
            }
        }
        catch (Exception exception)
        {
            log?.Close($"could not start: {exception.Message}");
            process.Dispose();
            throw;
        }

        if (log is null)
        {
            process.OutputDataReceived += static (_, _) => { };
            process.ErrorDataReceived += static (_, _) => { };
        }
        else
        {
            process.OutputDataReceived += (_, line) => log.Write(line.Data);
            process.ErrorDataReceived += (_, line) => log.Write(line.Data);
        }

        process.BeginOutputReadLine();
        process.BeginErrorReadLine();
        process.StandardInput.Close();

        if (log is not null)
        {
            _ = CloseWhenFinishedAsync(process, log);
        }

        return process;
    }

    /// <summary>
    /// Closes the log once the process has exited and both streams have drained. Deliberately not
    /// the Exited event: a process that exits at once can raise it before the readers have even
    /// started, and the log would be closed ahead of the output (seen on CI's Linux runner). Awaited
    /// only after both readers are running, this wait includes them.
    /// </summary>
    private static async Task CloseWhenFinishedAsync(Process process, LaunchLog log)
    {
        try
        {
            await process.WaitForExitAsync().ConfigureAwait(false);
            log.Close($"exited with code {process.ExitCode}");
        }
        catch (Exception exception) when (exception is InvalidOperationException or ObjectDisposedException)
        {
            // The caller disposed the Process first; the exit code is gone with it.
            log.Close("finished");
        }
    }

    /// <summary>
    /// The download engine sets the executable bit from manifest flags, but a build that neglects
    /// to flag its own entry point would otherwise be unlaunchable.
    /// </summary>
    private static void EnsureExecutable(string path)
    {
        if (OperatingSystem.IsWindows())
        {
            return;
        }

        var mode = File.GetUnixFileMode(path);

        if (!mode.HasFlag(UnixFileMode.UserExecute))
        {
            File.SetUnixFileMode(path, mode | UnixFileMode.UserExecute);
        }
    }

    /// <summary>Walks up from the executable to the outermost <c>.app</c> within the install.</summary>
    private static string? FindEnclosingBundle(string installDirectory, string executable)
    {
        var root = Path.GetFullPath(installDirectory);
        var current = Path.GetFullPath(executable);
        string? bundle = null;

        while (current.StartsWith(root, StringComparison.Ordinal))
        {
            if (current.EndsWith(".app", StringComparison.OrdinalIgnoreCase))
            {
                bundle = current;
            }

            if (Path.GetDirectoryName(current) is not { } parent || parent == current)
            {
                break;
            }

            current = parent;
        }

        return bundle;
    }
}

/// <summary>Everything needed to start a game.</summary>
public sealed record LaunchTarget
{
    public required string Name { get; init; }

    public required string Executable { get; init; }

    public required string WorkingDirectory { get; init; }

    public string? Arguments { get; init; }

    /// <summary>The enclosing macOS application bundle, when the executable lives inside one.</summary>
    public string? Bundle { get; init; }
}

/// <summary>A launch's output, written line by line as it arrives so a crash still leaves a log.</summary>
internal sealed class LaunchLog
{
    private readonly Lock _gate = new();
    private StreamWriter? _writer;

    private LaunchLog(StreamWriter writer) => _writer = writer;

    public static LaunchLog Create(string path, ProcessStartInfo startInfo)
    {
        Directory.CreateDirectory(Path.GetDirectoryName(Path.GetFullPath(path))!);
        var writer = new StreamWriter(path, append: false) { AutoFlush = true };

        var arguments = startInfo.ArgumentList.Count > 0
            ? string.Join(' ', startInfo.ArgumentList.Select(argument => argument.Contains(' ') ? $"\"{argument}\"" : argument))
            : startInfo.Arguments;
        writer.WriteLine($"# {DateTimeOffset.Now:yyyy-MM-dd HH:mm:ss zzz}");
        writer.WriteLine($"# {startInfo.FileName} {arguments}".TrimEnd());
        writer.WriteLine($"# in {startInfo.WorkingDirectory}");

        return new LaunchLog(writer);
    }

    /// <summary>Appends a line; ignored once the log is closed, or for the null that ends a stream.</summary>
    public void Write(string? line)
    {
        if (line is null)
        {
            return;
        }

        lock (_gate)
        {
            try
            {
                _writer?.WriteLine(line);
            }
            catch (IOException)
            {
                // A full disk loses the log, not the game: this runs on the process's event thread,
                // where an exception would take the whole app down.
                _writer = null;
            }
        }
    }

    public void Close(string reason)
    {
        lock (_gate)
        {
            if (_writer is null)
            {
                return;
            }

            _writer.WriteLine($"# {reason}");
            _writer.Dispose();
            _writer = null;
        }
    }
}
