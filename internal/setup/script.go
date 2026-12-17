// Package setup applies the install scripts (goggame-{productId}.script) that Windows builds ship:
// the registry keys, INI values, support files and helper programs Galaxy sets up after an install.
// Some games will not start without them.
//
// ParseScript reads a script and Installer runs it in an Environment: Windows itself, or a game's
// Wine prefix. Records remembers where each build's has run. An action Goggles does not know is
// skipped and reported, never guessed at.
package setup

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ErrInvalidScript is returned for a script that cannot be read at all.
var ErrInvalidScript = errors.New("setup: invalid script")

// Script is a parsed goggame-{productId}.script.
//
// Undocumented; shapes are from a survey of real scripts (2026-12-06). GOG varies the case of
// names, and whether conditions are a list or "".
type Script struct {
	ProductID int64
	Entries   []Entry
}

// Entry is one named step of a script, with what to do on install and on uninstall.
type Entry struct {
	Name string
	// Languages are tags (en-US, en) or *; none means every language.
	Languages []string
	// OSBitness is 64 or 32; none means either.
	OSBitness []string
	// Install and Uninstall are nil when the entry does nothing then.
	Install, Uninstall *Step
}

// AppliesTo reports whether the entry is for this language and bitness.
func (e Entry) AppliesTo(language string, is64Bit bool) bool {
	bitness := "32"
	if is64Bit {
		bitness = "64"
	}
	return (len(e.Languages) == 0 || slices.ContainsFunc(e.Languages, func(tag string) bool {
		return tag == "*" || sameLanguage(tag, language)
	})) && (len(e.OSBitness) == 0 || slices.Contains(e.OSBitness, bitness))
}

// sameLanguage matches en-US with en: scripts tag languages either way, depending on their age.
func sameLanguage(tag, language string) bool {
	primary := func(s string) string { s, _, _ = strings.Cut(s, "-"); return s }
	return strings.EqualFold(tag, language) || strings.EqualFold(primary(tag), primary(language))
}

// Conditions say when a step runs again after the first install; none means every setup.
type Conditions uint8

const (
	// OnlyOnce runs a step only the first time in a given Windows environment.
	OnlyOnce Conditions = 1 << iota
	// OnLanguageChange runs a step the first time, and when the install's language changes.
	OnLanguageChange
	// OnVersionChange runs a step the first time, and when the installed build changes.
	OnVersionChange
)

// Step is an install or uninstall step. Paths and values may hold placeholders; see Paths.
type Step struct {
	Action     Action
	Conditions Conditions
}

// String says what the step does and when it runs again, as a dry run lists it.
func (s Step) String() string {
	d := s.Action.describe()
	var when []string
	if s.Conditions&OnlyOnce != 0 {
		when = append(when, "only once")
	}
	if s.Conditions&OnLanguageChange != 0 {
		when = append(when, "on language change")
	}
	if s.Conditions&OnVersionChange != 0 {
		when = append(when, "on version change")
	}
	if len(when) > 0 {
		d += " (" + strings.Join(when, ", ") + ")"
	}
	return d
}

// Action is what a step does: *SetRegistry, *SupportData, *Execute and the rest below.
type Action interface {
	// describe says what the action does, for the setup log.
	describe() string
}

// Root is a registry hive.
type Root uint8

// Registry hives scripts write to.
const (
	LocalMachine Root = iota
	CurrentUser
)

func (r Root) String() string {
	if r == LocalMachine {
		return "HKEY_LOCAL_MACHINE"
	}
	return "HKEY_CURRENT_USER"
}

// ValueType is a registry value's type.
type ValueType uint8

// Registry value types scripts use. String is also what an untyped value is written as.
const (
	String ValueType = iota
	DWord
	Binary
)

// SetRegistry (setRegistry) sets a value, or with no Value creates the key.
type SetRegistry struct {
	Root Root
	// Subkey is separated by \ or /; GOG uses both.
	Subkey string
	// Value is nil to create the key only.
	Value *RegistryValue
	// DeleteSubkeys deletes the key, subkeys included, before setting anything.
	DeleteSubkeys bool
}

// RegistryValue is a value SetRegistry writes.
type RegistryValue struct {
	// Name is "" for the key's default value.
	Name string
	Type ValueType
	// Data is a string, a dword (decimal, or hex after $) or base64 binary; see RegistryFile.
	Data string
}

func (a *SetRegistry) describe() string {
	if a.Value != nil {
		return "registry " + a.Subkey + " [" + a.Value.Name + "]"
	}
	return "registry " + a.Subkey
}

// DeleteRegistry (delRegistry) deletes a key and its subkeys.
type DeleteRegistry struct {
	Root   Root
	Subkey string
}

func (a *DeleteRegistry) describe() string { return "delete registry " + a.Subkey }

// SetINI (setIni) sets one key in an INI file, creating the file or section if needed.
type SetINI struct {
	File, Section, Key, Value string
	// UTF8 writes UTF-8 rather than the ANSI code page.
	UTF8 bool
}

func (a *SetINI) describe() string { return a.File + " [" + a.Section + "] " + a.Key }

// SupportData copies a file or folder to Target, or with no Source creates the Target folder.
type SupportData struct {
	Source, Target string
	Folder         bool
	// Overwrite replaces files already there; otherwise they are kept.
	Overwrite bool
}

func (a *SupportData) describe() string {
	return cmp.Or(a.Source, "(new folder)") + " → " + a.Target
}

// DeleteData (deleteData) deletes a file or folder.
type DeleteData struct {
	Target string
	Folder bool
}

func (a *DeleteData) describe() string { return "delete " + a.Target }

// SavePath says where the game keeps its saves. Nothing is installed.
type SavePath struct{ Path string }

func (a *SavePath) describe() string { return "saves in " + a.Path }

// Execute runs a program and waits for it. A bare name is looked up in {supportDir}, then {app}.
type Execute struct {
	Executable string
	// Arguments is a Windows command line.
	Arguments  string
	WorkingDir string
	RunAsAdmin bool
}

func (a *Execute) describe() string { return "run " + a.Executable }

// InstallSDB (installSDB) installs a Windows application-compatibility database.
type InstallSDB struct{ File string }

func (a *InstallSDB) describe() string { return "compatibility database " + a.File }

// Unknown is an action Goggles does not know or cannot follow.
type Unknown struct{ Action string }

func (a *Unknown) describe() string { return a.Action }

// object is a JSON object with case-insensitive keys: GOG writes valueData and ValueData.
type object map[string]json.RawMessage

func (o object) raw(name string) (json.RawMessage, bool) {
	for k, v := range o {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return nil, false
}

// text returns a property as text, whatever its JSON kind: "1" and 1 both read as 1.
func (o object) text(name string) string {
	raw, ok := o.raw(name)
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if t := bytes.TrimSpace(raw); !bytes.Equal(t, []byte("null")) {
		return string(t)
	}
	return ""
}

func (o object) flag(name string) bool {
	v, err := strconv.ParseBool(o.text(name))
	return err == nil && v
}

func (o object) object(name string) (object, bool) {
	raw, ok := o.raw(name)
	var obj object
	if !ok || json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// strings returns a list's non-empty items; GOG writes "" for an empty list.
func (o object) strings(name string) []string {
	raw, ok := o.raw(name)
	var items []json.RawMessage
	if !ok || json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []string
	for _, item := range items {
		if s := (object{"v": item}).text("v"); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ParseScript reads a script, keeping an entry it cannot follow as Unknown.
func ParseScript(data []byte) (Script, error) {
	var root object
	if err := json.Unmarshal(data, &root); err != nil || root == nil {
		return Script{}, fmt.Errorf(
			"%w: %v",
			ErrInvalidScript,
			cmp.Or(errorText(err), "not an object"),
		)
	}
	id, err := strconv.ParseInt(root.text("productId"), 10, 64)
	if err != nil {
		return Script{}, fmt.Errorf("%w: no productId", ErrInvalidScript)
	}
	s := Script{ProductID: id}
	raw, _ := root.raw("actions")
	var actions []object
	_ = json.Unmarshal(raw, &actions) // anything but a list of objects means no actions
	for i, a := range actions {
		e := Entry{
			Name:      cmp.Or(a.text("name"), "#"+strconv.Itoa(i)),
			Languages: a.strings("languages"),
			OSBitness: a.strings("osBitness"),
		}
		if step, ok := a.object("install"); ok {
			e.Install = parseStep(step)
		}
		if step, ok := a.object("uninstall"); ok {
			e.Uninstall = parseStep(step)
		}
		s.Entries = append(s.Entries, e)
	}
	return s, nil
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func parseStep(step object) *Step {
	name := step.text("action")
	args, _ := step.object("arguments")
	var conditions Conditions
	for _, c := range args.strings("conditions") {
		switch strings.ToLower(c) {
		case "onlyonce":
			conditions |= OnlyOnce
		case "onlanguagechange":
			conditions |= OnLanguageChange
		case "onversionchange":
			conditions |= OnVersionChange
		}
	}
	action, err := parseAction(name, args)
	if err != nil {
		action = &Unknown{Action: name + " (" + err.Error() + ")"}
	}
	return &Step{Action: action, Conditions: conditions}
}

func parseAction(name string, args object) (Action, error) {
	var missing []string
	required := func(arg string) string {
		v := args.text(arg)
		if v == "" {
			missing = append(missing, arg)
		}
		return v
	}
	var action Action
	switch strings.ToLower(name) {
	case "setregistry":
		a := &SetRegistry{Subkey: required("subkey"), DeleteSubkeys: args.flag("deleteSubkeys")}
		root, err := parseRoot(required("root"))
		if err != nil {
			return nil, err
		}
		a.Root = root
		if _, ok := args.raw("valueName"); ok {
			t, err := parseValueType(args.text("valueType"))
			if err != nil {
				return nil, err
			}
			a.Value = &RegistryValue{
				Name: args.text("valueName"),
				Type: t,
				Data: args.text("valueData"),
			}
		}
		action = a
	case "delregistry":
		root, err := parseRoot(required("root"))
		if err != nil {
			return nil, err
		}
		action = &DeleteRegistry{Root: root, Subkey: required("subkey")}
	case "setini":
		action = &SetINI{
			File:    required("filename"),
			Section: required("section"),
			Key:     required("keyName"),
			Value:   args.text("keyValue"),
			UTF8:    args.flag("utf8"),
		}
	case "supportdata":
		action = &SupportData{
			Source:    args.text("source"),
			Target:    required("target"),
			Folder:    !strings.EqualFold(args.text("type"), "file"),
			Overwrite: args.flag("overwrite"),
		}
	case "deletedata":
		action = &DeleteData{
			Target: required("target"),
			Folder: strings.EqualFold(args.text("type"), "folder"),
		}
	case "savepath":
		action = &SavePath{Path: required("savePath")}
	case "execute":
		action = &Execute{
			Executable: required("executable"),
			Arguments:  args.text("argument"),
			WorkingDir: args.text("workingDir"),
			RunAsAdmin: args.flag("runAsAdmin"),
		}
	case "installsdb":
		action = &InstallSDB{File: required("sdbFile")}
	default:
		return &Unknown{Action: name}, nil
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("no %s", strings.Join(missing, ", "))
	}
	return action, nil
}

func parseRoot(s string) (Root, error) {
	switch strings.ToUpper(s) {
	case "HKLM", "HKEY_LOCAL_MACHINE":
		return LocalMachine, nil
	case "HKCU", "HKEY_CURRENT_USER":
		return CurrentUser, nil
	case "":
		return 0, nil // reported as missing
	}
	return 0, fmt.Errorf("unknown registry root %q", s)
}

// parseValueType reads a value's type; none is a string, as Galaxy writes it.
func parseValueType(s string) (ValueType, error) {
	switch strings.ToLower(s) {
	case "", "string":
		return String, nil
	case "dword":
		return DWord, nil
	case "binary":
		return Binary, nil
	}
	return 0, fmt.Errorf("unknown registry value type %q", s)
}
