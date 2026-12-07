using Goggles.Core.Setup;

namespace Goggles.Core.Tests.TestDoubles;

/// <summary>
/// A Windows that records what it is asked to run. <c>reg import</c> files are read at the time,
/// since setup deletes them afterwards. Paths map under <c>C:\</c> from <see cref="Root"/>.
/// </summary>
public sealed class FakeWindowsEnvironment(string root) : IWindowsEnvironment
{
    public string Root { get; } = Path.GetFullPath(root);

    public string Id { get; init; } = "fake:bottle";

    public string UserProfile => Path.Combine(Root, "users", "player");

    public bool Is64Bit { get; init; } = true;

    public bool SupportsCompatibilityDatabases { get; init; }

    /// <summary>Exit code for each run, by the program's file name; 0 otherwise.</summary>
    public Dictionary<string, int> ExitCodes { get; } = [with(StringComparer.OrdinalIgnoreCase)];

    public List<WindowsCommand> Commands { get; } = [];

    /// <summary>The text of every imported <c>.reg</c> file, in order.</summary>
    public List<string> RegistryImports { get; } = [];

    public string ToWindowsPath(string nativePath)
    {
        var full = Path.GetFullPath(nativePath);
        return full.StartsWith(Root, StringComparison.Ordinal)
            ? "C:" + full[Root.Length..].Replace('/', '\\')
            : "Z:" + full.Replace('/', '\\');
    }

    public Task<int> RunAsync(WindowsCommand command, TextWriter? output, CancellationToken cancellationToken)
    {
        Commands.Add(command);
        if (command.Executable == "reg")
        {
            var file = command.Arguments[1];
            RegistryImports.Add(File.ReadAllText(Path.Combine(Path.GetTempPath(), file[(file.LastIndexOf('\\') + 1)..]), System.Text.Encoding.Unicode));
        }

        var name = Path.GetFileName(command.Executable == "cmd" ? command.Arguments[1].Replace('\\', '/') : command.Executable);
        return Task.FromResult(ExitCodes.GetValueOrDefault(name));
    }
}
