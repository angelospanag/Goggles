package setup

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// RegistryFile collects registry changes as a .reg file, to import in one go. The zero value is
// ready.
type RegistryFile struct {
	body strings.Builder
}

// Empty reports whether nothing has been added since the last Reset.
func (f *RegistryFile) Empty() bool { return f.body.Len() == 0 }

// Reset starts a new batch, once the last one has been imported.
func (f *RegistryFile) Reset() { f.body.Reset() }

// DeleteKey deletes subkey and everything under it.
func (f *RegistryFile) DeleteKey(root Root, subkey string) {
	f.body.WriteString("[-" + keyPath(root, subkey) + "]\r\n\r\n")
}

// Set adds a SetRegistry step with its expanded data, which must fit the value's type.
func (f *RegistryFile) Set(a SetRegistry, data string) error {
	var value string
	if a.Value != nil {
		v, err := encodeValue(a.Value.Type, data)
		if err != nil {
			return err
		}
		name := quote(a.Value.Name)
		if a.Value.Name == "" {
			name = "@"
		}
		value = name + "=" + v + "\r\n"
	}
	if a.DeleteSubkeys {
		f.DeleteKey(a.Root, a.Subkey)
		// Clears the key for the values that follow, rather than leave an empty one if none do.
		if a.Value == nil {
			return nil
		}
	}
	f.body.WriteString("[" + keyPath(a.Root, a.Subkey) + "]\r\n" + value + "\r\n")
	return nil
}

func (f *RegistryFile) String() string {
	return "Windows Registry Editor Version 5.00\r\n\r\n" + f.body.String()
}

// Bytes returns the file as regedit writes one: UTF-16 with a byte-order mark.
func (f *RegistryFile) Bytes() []byte {
	units := utf16.Encode([]rune(f.String()))
	out := make([]byte, 0, 2+2*len(units))
	out = binary.LittleEndian.AppendUint16(out, 0xFEFF)
	for _, u := range units {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

func keyPath(root Root, subkey string) string {
	parts := strings.FieldsFunc(subkey, func(r rune) bool { return r == '\\' || r == '/' })
	return root.String() + `\` + strings.Join(parts, `\`)
}

func encodeValue(t ValueType, data string) (string, error) {
	switch t {
	case DWord:
		n, err := parseDWord(data)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("dword:%08x", n), nil
	case Binary:
		b, err := parseBinary(data)
		if err != nil {
			return "", err
		}
		hex := make([]string, len(b))
		for i, c := range b {
			hex[i] = fmt.Sprintf("%02x", c)
		}
		return "hex:" + strings.Join(hex, ","), nil
	default:
		return quote(data), nil
	}
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// parseDWord reads decimal (768) or hex after a $ ($00000032); both are seen.
func parseDWord(data string) (uint32, error) {
	s := strings.TrimSpace(data)
	base := 10
	if hex, ok := strings.CutPrefix(s, "$"); ok {
		s, base = hex, 16
	}
	n, err := strconv.ParseUint(s, base, 32)
	if err != nil {
		return 0, fmt.Errorf("%q is not a dword", data)
	}
	return uint32(n), nil
}

// parseBinary reads base64. Some scripts encode the bytes; others, as Hercules', encode them as
// Latin-1 written out in UTF-8 (C3 BF for FF). Bytes that read as the second are taken as it.
// Inferred from the data, not checked against Galaxy.
func parseBinary(data string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(data))
	if err != nil {
		return nil, fmt.Errorf("binary value is not base64: %w", err)
	}
	if !utf8.Valid(b) {
		return b, nil
	}
	latin1 := make([]byte, 0, len(b))
	for _, r := range string(b) {
		if r > 0xFF {
			return b, nil
		}
		latin1 = append(latin1, byte(r)) // at most 0xFF, checked above
	}
	return latin1, nil
}
