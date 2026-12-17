package launch

import (
	"debug/macho"
	"encoding/binary"
	"io"
	"os"
	"runtime"
)

// Arch is a set of CPU architectures a Mach-O executable has code for.
type Arch uint8

// The architectures Goggles cares about.
const (
	ArchX86 Arch = 1 << iota
	ArchX64
	ArchARM64
)

// Rosetta 2 runs Intel code on Apple Silicon, and is not preinstalled. Without it an Intel program
// fails with only "Bad CPU type". Every Wine on macOS is x86_64, so Windows builds always need it.
const (
	// RosettaRuntime is present once Rosetta is installed.
	RosettaRuntime = "/Library/Apple/usr/libexec/oah/libRosettaRuntime"
	// RosettaInstallCommand installs it; macOS asks for its licence to be accepted.
	RosettaInstallCommand = "softwareupdate --install-rosetta --agree-to-license"
)

// AppleSilicon reports whether Goggles runs natively on an Apple Silicon Mac.
func AppleSilicon() bool { return runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" }

// RosettaInstalled reports whether Rosetta is installed.
func RosettaInstalled() bool {
	_, err := os.Stat(RosettaRuntime)
	return err == nil
}

// NeedsRosetta reports whether starting t needs Rosetta on this Mac.
func NeedsRosetta(t Target, runner Runner) bool {
	if !AppleSilicon() {
		return false
	}
	if runner != nil {
		return true
	}
	arch := Architectures(t.Executable)
	return arch&ArchX64 != 0 && arch&ArchARM64 == 0
}

// Architectures reads a Mach-O header, thin or universal; none for anything else. debug/macho would
// refuse a binary with a slice it cannot parse.
func Architectures(path string) Arch {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	header := make([]byte, 8)
	if _, err := io.ReadFull(f, header); err != nil {
		return 0
	}
	switch binary.LittleEndian.Uint32(header) {
	case macho.Magic32, macho.Magic64:
		return archOf(macho.Cpu(binary.LittleEndian.Uint32(header[4:])))
	}
	// Universal headers are big-endian whatever the machine.
	entrySize := 0
	switch binary.BigEndian.Uint32(header) {
	case macho.MagicFat:
		entrySize = 20
	case magicFat64:
		entrySize = 32
	default:
		return 0
	}
	// Java class files share the magic number; their "count" is a version in the forties.
	count := binary.BigEndian.Uint32(header[4:])
	if count == 0 || count > 16 {
		return 0
	}
	var arch Arch
	entry := make([]byte, entrySize)
	for range count {
		if _, err := io.ReadFull(f, entry); err != nil {
			break
		}
		arch |= archOf(macho.Cpu(binary.BigEndian.Uint32(entry)))
	}
	return arch
}

// magicFat64 is a universal binary with 64-bit offsets, which debug/macho does not name.
const magicFat64 = 0xcafebabf

func archOf(cpu macho.Cpu) Arch {
	switch cpu {
	case macho.Cpu386:
		return ArchX86
	case macho.CpuAmd64:
		return ArchX64
	case macho.CpuArm64:
		return ArchARM64
	}
	return 0
}
