using System.Diagnostics;
using Goggles.Core.Launching;

namespace Goggles.Core.Setup;

/// <summary>
/// The Windows a build's script is applied to: a Wine prefix or CrossOver bottle, or Windows itself.
/// </summary>
public interface IWindowsEnvironment
{
    /// <summary>
    /// Identifies this environment across runs — what <see cref="SetupRecord"/> keys its state by, since
    /// each bottle has its own registry and so needs the script applied separately.
    /// </summary>
    string Id { get; }

    /// <summary>The Windows user's profile folder, as a path on this machine.</summary>
    string UserProfile { get; }

    bool Is64Bit { get; }

    /// <summary>Whether <c>sdbinst</c> means anything here; Wine has no compatibility databases.</summary>
    bool SupportsCompatibilityDatabases { get; }

    /// <summary>The path a Windows program sees for <paramref name="nativePath"/>.</summary>
    string ToWindowsPath(string nativePath);

    /// <summary>Runs a program and waits for it; returns its exit code.</summary>
    /// <param name="output">Receives what it prints, line by line; null discards it.</param>
    Task<int> RunAsync(WindowsCommand command, TextWriter? output, CancellationToken cancellationToken);
}

/// <param name="Executable">A path on this machine, or a Windows built-in such as <c>reg</c> or <c>cmd</c>.</param>
/// <param name="Arguments">Passed through unchanged; Windows paths among them already converted.</param>
/// <param name="WorkingDirectory">A path on this machine.</param>
/// <param name="Elevated">Run as administrator — meaningful on Windows only; everyone is one under Wine.</param>
public sealed record WindowsCommand(string Executable, IReadOnlyList<string> Arguments, string WorkingDirectory, bool Elevated = false);

/// <summary>A Wine prefix or CrossOver bottle, driven through the game's <see cref="WindowsRunner"/>.</summary>
public sealed class WineEnvironment : IWindowsEnvironment
{
    private readonly WindowsRunner _runner;
    private readonly string _prefix;
    private readonly Lazy<IReadOnlyList<(string Letter, string Target)>> _drives;

    /// <exception cref="InvalidOperationException">The runner's prefix is not known.</exception>
    public WineEnvironment(WindowsRunner runner)
    {
        _runner = runner;
        _prefix = runner.PrefixPath ?? throw new InvalidOperationException($"{runner.DisplayName} has no known prefix.");
        UserProfile = runner.UserProfile ?? Path.Combine(_prefix, "drive_c", "users", Environment.UserName);
        _drives = new Lazy<IReadOnlyList<(string, string)>>(() => ReadDrives(_prefix));
    }

    public string Id => _runner.Id;

    public string UserProfile { get; }

    /// <summary>A prefix Wine has not created yet will be 64-bit, Wine's default.</summary>
    public bool Is64Bit =>
        !Directory.Exists(Path.Combine(_prefix, "drive_c", "windows")) ||
        Directory.Exists(Path.Combine(_prefix, "drive_c", "windows", "syswow64"));

    public bool SupportsCompatibilityDatabases => false;

    /// <summary>
    /// Through the prefix's drive letters (<c>dosdevices/c: → ../drive_c</c>, <c>z: → /</c>), taking
    /// the most specific; <c>Z:</c> is assumed for anything else, as Wine maps it by default.
    /// </summary>
    public string ToWindowsPath(string nativePath)
    {
        var full = Path.GetFullPath(nativePath);
        foreach (var (letter, target) in _drives.Value)
        {
            if (full == target || full.StartsWith(target.TrimEnd('/') + "/", StringComparison.Ordinal))
            {
                return letter + ":\\" + full[target.TrimEnd('/').Length..].TrimStart('/').Replace('/', '\\');
            }
        }

        return "Z:" + full.Replace('/', '\\');
    }

    public async Task<int> RunAsync(WindowsCommand command, TextWriter? output, CancellationToken cancellationToken)
    {
        var startInfo = _runner.CreateStartInfo(new LaunchTarget
        {
            Name = Path.GetFileName(command.Executable),
            Executable = command.Executable,
            WorkingDirectory = command.WorkingDirectory,
            Arguments = WindowsCommandLine.Join(command.Arguments),
        });

        return await ProcessRunner.RunAsync(startInfo, output, cancellationToken).ConfigureAwait(false);
    }

    /// <summary>Drive letters and their targets, longest target first.</summary>
    private static IReadOnlyList<(string Letter, string Target)> ReadDrives(string prefix)
    {
        var dosdevices = Path.Combine(prefix, "dosdevices");
        if (!Directory.Exists(dosdevices))
        {
            return [];
        }

        var drives = new List<(string, string)>();
        foreach (var entry in new DirectoryInfo(dosdevices).EnumerateFileSystemInfos())
        {
            // "c:" is a drive; "d::" is the raw device behind one.
            if (entry.Name.Length != 2 || entry.Name[1] != ':' || !char.IsAsciiLetter(entry.Name[0]) || entry.LinkTarget is not { } link)
            {
                continue;
            }

            drives.Add((char.ToUpperInvariant(entry.Name[0]).ToString(), Path.GetFullPath(link, dosdevices)));
        }

        return [.. drives.OrderByDescending(drive => drive.Item2.Length)];
    }
}

/// <summary>Windows itself, when Goggles runs there.</summary>
/// <remarks>
/// Untested on Windows so far. Registry writes to <c>HKLM</c> and <c>runAsAdmin</c> programs need
/// elevation, which <see cref="WindowsCommand.Elevated"/> asks for through UAC; elevated output
/// cannot be captured.
/// </remarks>
public sealed class NativeWindowsEnvironment : IWindowsEnvironment
{
    public string Id => "windows";

    public string UserProfile => Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);

    public bool Is64Bit => Environment.Is64BitOperatingSystem;

    public bool SupportsCompatibilityDatabases => true;

    public string ToWindowsPath(string nativePath) => Path.GetFullPath(nativePath);

    public Task<int> RunAsync(WindowsCommand command, TextWriter? output, CancellationToken cancellationToken)
    {
        var startInfo = new ProcessStartInfo(command.Executable) { WorkingDirectory = command.WorkingDirectory };
        foreach (var argument in command.Arguments)
        {
            startInfo.ArgumentList.Add(argument);
        }

        if (command.Elevated)
        {
            startInfo.UseShellExecute = true;
            startInfo.Verb = "runas";
            return ProcessRunner.RunAsync(startInfo, output: null, cancellationToken);
        }

        return ProcessRunner.RunAsync(startInfo, output, cancellationToken);
    }
}

/// <summary>Starts a setup program and waits for it, copying its output to a log.</summary>
internal static class ProcessRunner
{
    /// <summary>A helper that has not finished by then is assumed stuck — waiting on a dialog, say.</summary>
    private static readonly TimeSpan Timeout = TimeSpan.FromMinutes(5);

    public static async Task<int> RunAsync(ProcessStartInfo startInfo, TextWriter? output, CancellationToken cancellationToken)
    {
        if (!startInfo.UseShellExecute)
        {
            startInfo.RedirectStandardOutput = true;
            startInfo.RedirectStandardError = true;
        }

        using var process = new Process { StartInfo = startInfo };
        var gate = new Lock();
        void Write(object sender, DataReceivedEventArgs line)
        {
            if (line.Data is { } data && output is not null)
            {
                lock (gate)
                {
                    output.WriteLine("    " + data);
                }
            }
        }

        process.OutputDataReceived += Write;
        process.ErrorDataReceived += Write;
        process.Start();

        if (!startInfo.UseShellExecute)
        {
            process.BeginOutputReadLine();
            process.BeginErrorReadLine();
        }

        using var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
        timeout.CancelAfter(Timeout);
        try
        {
            await process.WaitForExitAsync(timeout.Token).ConfigureAwait(false);
        }
        catch (OperationCanceledException)
        {
            process.Kill(entireProcessTree: true);
            if (cancellationToken.IsCancellationRequested)
            {
                throw;
            }

            throw new TimeoutException($"{Path.GetFileName(startInfo.FileName)} did not finish within {Timeout.TotalMinutes:N0} minutes.");
        }

        return process.ExitCode;
    }
}
