namespace Goggles.Desktop.Services;

/// <summary>Folders the app writes to, for the screens that open them.</summary>
public static class AppPaths
{
    public static string DataDirectory => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData, Environment.SpecialFolderOption.Create),
        "Goggles");

    /// <summary>Game logs, setup logs, galaxy.log and errors.log.</summary>
    public static string LogsDirectory => Path.Combine(DataDirectory, "logs");

    /// <summary>Everything the error screen has shown, appended, so a problem outlives the window.</summary>
    public static string ErrorLogPath => Path.Combine(LogsDirectory, "errors.log");
}
