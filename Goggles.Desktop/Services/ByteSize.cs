using System.Globalization;
using Goggles.Core.Settings;

namespace Goggles.Desktop.Services;

/// <summary>
/// Writes sizes and speeds in the units chosen in Settings: powers of 1024 with MiB, or of 1000 with
/// MB. Labelled honestly either way — "GB" for 1024³ is how a 4 GB download came to look like 3.7.
/// </summary>
public static class ByteSize
{
    private static readonly string[] BinaryUnits = ["B", "KiB", "MiB", "GiB", "TiB"];
    private static readonly string[] DecimalUnits = ["B", "KB", "MB", "GB", "TB"];

    /// <summary>Set from <see cref="AppSettings.SizeUnits"/> at start-up and whenever it changes.</summary>
    public static SizeUnits Units { get; set; } = SizeUnits.Binary;

    public static string Format(long bytes) => Format((double)bytes);

    /// <summary>A transfer rate, e.g. <c>18.4 MiB/s</c>.</summary>
    public static string Rate(double bytesPerSecond) => Format(bytesPerSecond) + "/s";

    private static string Format(double value)
    {
        var (step, units) = Units == SizeUnits.Decimal ? (1000d, DecimalUnits) : (1024d, BinaryUnits);
        var unit = 0;
        while (Math.Abs(value) >= step && unit < units.Length - 1)
        {
            value /= step;
            unit++;
        }

        return unit == 0
            ? $"{value.ToString("N0", CultureInfo.CurrentCulture)} {units[0]}"
            : $"{value.ToString(value >= 100 ? "N0" : "N1", CultureInfo.CurrentCulture)} {units[unit]}";
    }
}
