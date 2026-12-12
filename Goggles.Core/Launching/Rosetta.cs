using System.Buffers.Binary;
using System.Runtime.InteropServices;

namespace Goggles.Core.Launching;

/// <summary>The CPU architectures a Mach-O executable carries code for.</summary>
[Flags]
public enum MachOArchitectures
{
    /// <summary>Not a Mach-O file, or none this knows.</summary>
    None = 0,
    X86 = 1,
    X64 = 2,
    Arm64 = 4,
}

/// <summary>
/// Rosetta 2: what lets an Apple Silicon Mac run Intel code. macOS does not ship it installed, and
/// without it an Intel-only program fails with nothing more than "Bad CPU type in executable" — so
/// the game page says so before Play rather than after.
/// </summary>
/// <remarks>
/// A macOS bundle started through <c>open</c> gets macOS's own offer to install Rosetta; a game
/// started directly (Play with logs) or through Wine does not. Every Wine on macOS today — CrossOver's,
/// Homebrew's, Wine.app — is x86_64, so a Windows build always needs Rosetta there.
/// </remarks>
public static class Rosetta
{
    /// <summary>Rosetta's runtime, present once it is installed.</summary>
    public const string RuntimePath = "/Library/Apple/usr/libexec/oah/libRosettaRuntime";

    /// <summary>The command that installs it; macOS asks for the licence to be accepted.</summary>
    public const string InstallCommand = "softwareupdate --install-rosetta --agree-to-license";

    private const uint MachO64 = 0xFEEDFACF;
    private const uint MachO32 = 0xFEEDFACE;
    private const uint Fat = 0xCAFEBABE;
    private const uint Fat64 = 0xCAFEBABF;
    private const int CpuX86 = 7;
    private const int CpuX64 = 0x01000007;
    private const int CpuArm64 = 0x0100000C;

    public static bool IsAppleSilicon =>
        OperatingSystem.IsMacOS() && RuntimeInformation.OSArchitecture == Architecture.Arm64;

    public static bool IsInstalled(string runtimePath = RuntimePath) => File.Exists(runtimePath);

    /// <summary>
    /// Whether starting <paramref name="target"/> — natively, or with <paramref name="runner"/> — needs
    /// Rosetta on this Mac. False off Apple Silicon, and for anything with code of its own for arm64.
    /// </summary>
    public static bool IsNeededFor(LaunchTarget target, WindowsRunner? runner)
    {
        if (!IsAppleSilicon)
        {
            return false;
        }

        if (runner is not null)
        {
            return true;
        }

        var architectures = ReadArchitectures(target.Executable);
        return architectures.HasFlag(MachOArchitectures.X64) && !architectures.HasFlag(MachOArchitectures.Arm64);
    }

    /// <summary>
    /// Reads the architectures from a Mach-O header: a single one for a thin binary, every slice of a
    /// universal ("fat") one. <see cref="MachOArchitectures.None"/> for anything else, including a
    /// shell script a game starts through.
    /// </summary>
    public static MachOArchitectures ReadArchitectures(string path)
    {
        try
        {
            using var stream = File.OpenRead(path);
            Span<byte> header = stackalloc byte[8];
            if (stream.ReadAtLeast(header, header.Length, throwOnEndOfStream: false) < header.Length)
            {
                return MachOArchitectures.None;
            }

            var magic = BinaryPrimitives.ReadUInt32LittleEndian(header);
            if (magic is MachO64 or MachO32)
            {
                return ToArchitecture(BinaryPrimitives.ReadInt32LittleEndian(header[4..]));
            }

            // Universal binaries keep their header big-endian, whatever the machine.
            var fatMagic = BinaryPrimitives.ReadUInt32BigEndian(header);
            if (fatMagic is not (Fat or Fat64))
            {
                return MachOArchitectures.None;
            }

            // Java class files share 0xCAFEBABE; their "count" is a version number in the forties.
            var count = BinaryPrimitives.ReadUInt32BigEndian(header[4..]);
            if (count is 0 or > 16)
            {
                return MachOArchitectures.None;
            }

            var entrySize = fatMagic == Fat64 ? 32 : 20;
            Span<byte> entry = stackalloc byte[32];
            var architectures = MachOArchitectures.None;
            for (var i = 0; i < count; i++)
            {
                if (stream.ReadAtLeast(entry[..entrySize], entrySize, throwOnEndOfStream: false) < entrySize)
                {
                    break;
                }

                architectures |= ToArchitecture(BinaryPrimitives.ReadInt32BigEndian(entry));
            }

            return architectures;
        }
        catch (Exception exception) when (exception is IOException or UnauthorizedAccessException)
        {
            return MachOArchitectures.None;
        }
    }

    private static MachOArchitectures ToArchitecture(int cpuType) => cpuType switch
    {
        CpuX86 => MachOArchitectures.X86,
        CpuX64 => MachOArchitectures.X64,
        CpuArm64 => MachOArchitectures.Arm64,
        _ => MachOArchitectures.None,
    };
}
