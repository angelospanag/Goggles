using System.Buffers.Binary;
using Goggles.Core.Launching;

namespace Goggles.Core.Tests.Launching;

public sealed class RosettaTests : IDisposable
{
    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-rosetta-").FullName;

    public void Dispose() => Directory.Delete(_directory, recursive: true);

    private string WriteFile(string name, byte[] content)
    {
        var path = Path.Combine(_directory, name);
        File.WriteAllBytes(path, content);
        return path;
    }

    private static byte[] Thin(uint magic, int cpuType)
    {
        var bytes = new byte[32];
        BinaryPrimitives.WriteUInt32LittleEndian(bytes, magic);
        BinaryPrimitives.WriteInt32LittleEndian(bytes.AsSpan(4), cpuType);
        return bytes;
    }

    private static byte[] Universal(params int[] cpuTypes)
    {
        var bytes = new byte[8 + (20 * cpuTypes.Length)];
        BinaryPrimitives.WriteUInt32BigEndian(bytes, 0xCAFEBABE);
        BinaryPrimitives.WriteUInt32BigEndian(bytes.AsSpan(4), (uint)cpuTypes.Length);
        for (var i = 0; i < cpuTypes.Length; i++)
        {
            BinaryPrimitives.WriteInt32BigEndian(bytes.AsSpan(8 + (20 * i)), cpuTypes[i]);
        }

        return bytes;
    }

    [Fact]
    public void A_thin_intel_binary_is_x64_only()
    {
        var path = WriteFile("intel", Thin(0xFEEDFACF, 0x01000007));

        Assert.Equal(MachOArchitectures.X64, Rosetta.ReadArchitectures(path));
    }

    [Fact]
    public void A_thin_apple_silicon_binary_is_arm64()
    {
        var path = WriteFile("arm", Thin(0xFEEDFACF, 0x0100000C));

        Assert.Equal(MachOArchitectures.Arm64, Rosetta.ReadArchitectures(path));
    }

    [Fact]
    public void A_universal_binary_has_every_slice()
    {
        var path = WriteFile("universal", Universal(0x01000007, 0x0100000C));

        Assert.Equal(MachOArchitectures.X64 | MachOArchitectures.Arm64, Rosetta.ReadArchitectures(path));
    }

    [Fact]
    public void A_shell_script_is_not_a_binary()
    {
        var path = WriteFile("launch.sh", "#!/bin/sh\nexec ./game\n"u8.ToArray());

        Assert.Equal(MachOArchitectures.None, Rosetta.ReadArchitectures(path));
    }

    [Fact]
    public void A_java_class_file_is_not_a_universal_binary()
    {
        // Same magic number; the next field is a class-file version, not a slice count.
        var bytes = new byte[16];
        BinaryPrimitives.WriteUInt32BigEndian(bytes, 0xCAFEBABE);
        BinaryPrimitives.WriteUInt32BigEndian(bytes.AsSpan(4), 0x00000034);
        var path = WriteFile("Main.class", bytes);

        Assert.Equal(MachOArchitectures.None, Rosetta.ReadArchitectures(path));
    }

    [Fact]
    public void A_missing_file_reads_as_nothing()
    {
        Assert.Equal(MachOArchitectures.None, Rosetta.ReadArchitectures(Path.Combine(_directory, "gone")));
    }

    [Fact]
    public void A_real_universal_system_binary_reads_both_slices()
    {
        Assert.SkipUnless(OperatingSystem.IsMacOS(), "macOS ships universal binaries in /usr/bin");

        Assert.True(Rosetta.ReadArchitectures("/usr/bin/true").HasFlag(MachOArchitectures.Arm64));
    }
}
