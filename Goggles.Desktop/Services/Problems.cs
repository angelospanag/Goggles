using System.Diagnostics;
using System.Globalization;
using System.Text;
using Avalonia;
using Avalonia.Controls.ApplicationLifetimes;
using Avalonia.Input.Platform;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;

namespace Goggles.Desktop.Services;

/// <summary>
/// The error screen: something went wrong that the user should see in full, with a way to hand it
/// on. Inline messages stay for the expected failures (offline, a refused sign-in); this is for an
/// install that failed, a game that would not start, and anything nobody caught.
/// </summary>
public sealed partial class Problems : ObservableObject
{
    /// <summary>The problem showing, or null.</summary>
    [ObservableProperty]
    public partial ProblemReport? Current { get; private set; }

    /// <summary>
    /// Shows a problem. Safe from any thread. <paramref name="logPath"/> is the log that explains
    /// it, if there is one: the game's own, the setup log, galaxy.log.
    /// </summary>
    public void Report(string title, string message, string? details = null, string? logPath = null)
    {
        var report = new ProblemReport(this, title, message, details, logPath, DateTimeOffset.Now);
        Append(report);
        Avalonia.Threading.Dispatcher.UIThread.Post(() => Current = report);
    }

    /// <summary>For exceptions nothing else caught: the message up front, the stack below.</summary>
    public void ReportUnexpected(Exception exception) =>
        Report("Something went wrong", exception.Message, exception.ToString(), AppPaths.ErrorLogPath);

    internal void Dismiss(ProblemReport report)
    {
        if (ReferenceEquals(Current, report))
        {
            Current = null;
        }
    }

    /// <summary>Kept in errors.log too, so a problem dismissed in a hurry can still be found.</summary>
    private static void Append(ProblemReport report)
    {
        try
        {
            Directory.CreateDirectory(AppPaths.LogsDirectory);
            File.AppendAllText(AppPaths.ErrorLogPath, report.ToText() + Environment.NewLine);
        }
        catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
        {
        }
    }
}

/// <summary>One problem as the error screen shows it.</summary>
public sealed partial class ProblemReport(
    Problems owner,
    string title,
    string message,
    string? details,
    string? logPath,
    DateTimeOffset when) : ObservableObject
{
    /// <summary>The most of a log copied at once — the end of it, where the failure is.</summary>
    private const int MaxLogCharacters = 1_000_000;

    public string Title { get; } = title;

    public string Message { get; } = message;

    public string? Details { get; } = details;

    public string? LogPath { get; } = logPath;

    public bool HasLog => LogPath is not null && File.Exists(LogPath);

    public bool HasDetails => Details is not null;

    /// <summary>A short confirmation after a copy, e.g. "Copied".</summary>
    [ObservableProperty]
    public partial string? Feedback { get; private set; }

    public string ToText()
    {
        var text = new StringBuilder()
            .AppendLine(CultureInfo.InvariantCulture, $"[{when:yyyy-MM-dd HH:mm:ss zzz}] {Title}")
            .AppendLine(Message);
        if (Details is not null)
        {
            text.AppendLine(Details);
        }

        text.AppendLine(CultureInfo.InvariantCulture, $"Goggles {typeof(Problems).Assembly.GetName().Version} on {Environment.OSVersion}, {System.Runtime.InteropServices.RuntimeInformation.OSArchitecture}");
        return text.ToString();
    }

    [RelayCommand]
    private async Task CopyDetailsAsync()
    {
        await SetClipboardAsync(ToText());
        Feedback = "Details copied";
    }

    [RelayCommand]
    private async Task CopyLogAsync()
    {
        if (LogPath is null)
        {
            return;
        }

        try
        {
            var log = await File.ReadAllTextAsync(LogPath);
            if (log.Length > MaxLogCharacters)
            {
                log = "…" + log[^MaxLogCharacters..];
            }

            await SetClipboardAsync(log);
            Feedback = "Log copied";
        }
        catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
        {
            Feedback = $"Could not read the log: {exception.Message}";
        }
    }

    [RelayCommand]
    private void OpenLogs()
    {
        Directory.CreateDirectory(AppPaths.LogsDirectory);
        Process.Start(new ProcessStartInfo(AppPaths.LogsDirectory) { UseShellExecute = true })?.Dispose();
    }

    [RelayCommand]
    private void Dismiss() => owner.Dismiss(this);

    private static async Task SetClipboardAsync(string text)
    {
        if (Application.Current?.ApplicationLifetime is IClassicDesktopStyleApplicationLifetime { MainWindow.Clipboard: { } clipboard })
        {
            await clipboard.SetTextAsync(text);
        }
    }
}
