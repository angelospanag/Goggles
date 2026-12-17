package setup

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/angelospanag/goggles/internal/launch"
)

// fakeWindows records what it runs. reg import files are read then, as setup deletes them after.
type fakeWindows struct {
	root      string
	id        string
	sdb       bool
	exitCodes map[string]int // by program file name
	commands  []Command
	imports   []string
}

func newFakeWindows(root string) *fakeWindows {
	return &fakeWindows{root: root, id: "fake:bottle", exitCodes: map[string]int{}}
}

func (f *fakeWindows) ID() string { return f.id }

func (f *fakeWindows) UserProfile() string          { return filepath.Join(f.root, "users", "player") }
func (f *fakeWindows) Is64Bit() bool                { return true }
func (f *fakeWindows) CompatibilityDatabases() bool { return f.sdb }

func (f *fakeWindows) WindowsPath(native string) string {
	if rel, err := filepath.Rel(f.root, native); err == nil && filepath.IsLocal(rel) {
		return `C:\` + strings.ReplaceAll(rel, "/", `\`)
	}
	return "Z:" + strings.ReplaceAll(native, "/", `\`)
}

func (f *fakeWindows) Run(_ context.Context, c Command, _ io.Writer) (int, error) {
	f.commands = append(f.commands, c)
	if c.Executable == "reg" {
		data, err := os.ReadFile(strings.ReplaceAll(strings.TrimPrefix(c.Args[1], "Z:"), `\`, "/"))
		if err != nil {
			return 0, err
		}
		f.imports = append(f.imports, fromUTF16(data))
	}
	name := c.Executable
	if name == "cmd" {
		name = strings.ReplaceAll(c.Args[1], `\`, "/")
	}
	return f.exitCodes[strings.ToLower(filepath.Base(name))], nil
}

func fromUTF16(b []byte) string {
	units := make([]uint16, 0, len(b)/2)
	for i := 2; i+1 < len(b); i += 2 {
		units = append(units, uint16(b[i])|uint16(b[i+1])<<8)
	}
	return string(utf16.Decode(units))
}

const productID = 1117508714

type harness struct {
	t       *testing.T
	root    string
	windows *fakeWindows
	setup   *Installer
}

func newHarness(t *testing.T) *harness {
	root := t.TempDir()
	h := &harness{
		t:       t,
		root:    root,
		windows: newFakeWindows(filepath.Join(root, "bottle")),
		setup: &Installer{
			Records:     NewRecords(filepath.Join(root, "record")),
			SupportRoot: filepath.Join(root, "support"),
		},
	}
	h.mkdir(h.install())
	h.installedBuild("build-1")
	return h
}

func (h *harness) install() string { return filepath.Join(h.root, "install") }

func (h *harness) support() string {
	return filepath.Join(h.root, "support", strconv.Itoa(productID), strconv.Itoa(productID))
}

func (h *harness) mkdir(dir string) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) write(path, content string) {
	h.mkdir(filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

func (h *harness) installedBuild(id string) {
	h.write(filepath.Join(h.install(), fmt.Sprintf("goggame-%d.info", productID)),
		fmt.Sprintf(`{"gameId": "%d", "buildId": "%s", "playTasks": []}`, productID, id))
}

func (h *harness) script(entries ...string) {
	h.write(filepath.Join(h.install(), fmt.Sprintf("goggame-%d.script", productID)),
		fmt.Sprintf(`{"productId": "%d", "actions": [%s]}`, productID, strings.Join(entries, ",")))
}

func (h *harness) run(env ...Environment) Report {
	h.t.Helper()
	var e Environment = h.windows
	if len(env) > 0 {
		e = env[0]
	}
	r, err := h.setup.Install(h.t.Context(), productID, h.install(), "en-US", e, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func registry(name, conditions string) string {
	return fmt.Sprintf(
		`{"name": %q, "install": {"action": "setRegistry", "arguments": {%s "root": "HKCU", "subkey": "Software\\Test", "valueName": %q, "valueData": "1", "valueType": "dword"}}}`,
		name,
		conditions,
		name,
	)
}

func TestRegistryKeysAreImportedOnceInThe32BitView(t *testing.T) {
	h := newHarness(t)
	// Trimmed from Hercules, which refuses to start without these.
	h.script(
		`{"name": "registryKey0", "install": {"action": "setRegistry", "arguments": {"deleteSubkeys": true, "root": "HKLM", "subkey": "Software\\Disney Interactive\\Hercules"}}}`,
		`{"name": "registryKey1", "install": {"action": "setRegistry", "arguments": {"root": "HKLM", "subkey": "Software\\Disney Interactive\\Hercules\\1.00", "valueData": "DATA\\", "valueName": "DATA", "valueType": "string"}}}`,
	)

	r := h.run()

	if len(h.windows.commands) != 1 || len(h.windows.imports) != 1 {
		t.Fatalf("commands %+v", h.windows.commands)
	}
	if args := h.windows.commands[0].Args; args[0] != "import" || args[2] != "/reg:32" ||
		!h.windows.commands[0].Elevated {
		t.Errorf("import %+v", h.windows.commands[0])
	}
	reg := h.windows.imports[0]
	if !strings.Contains(reg, `[-HKEY_LOCAL_MACHINE\Software\Disney Interactive\Hercules]`) ||
		!strings.Contains(reg, `"DATA"="DATA\\"`) {
		t.Errorf("imported %q", reg)
	}
	if r.Applied != 2 || len(r.Problems) != 0 {
		t.Errorf("report %+v", r)
	}
	if entries, _ := filepath.Glob(
		filepath.Join(os.TempDir(), "goggles-setup-*.reg"),
	); len(
		entries,
	) != 0 {
		t.Errorf("left %v behind", entries)
	}
}

func TestRunsOncePerBuildAndEnvironment(t *testing.T) {
	h := newHarness(t)
	h.script(registry("a", ""))

	other := newFakeWindows(filepath.Join(h.root, "bottle2"))
	other.id = "fake:other"
	if !h.run().Ran || h.run().Ran || !h.run(other).Ran {
		t.Fatal("ran when it should not, or not when it should")
	}
	h.installedBuild("build-2")
	if !h.run().Ran {
		t.Error("did not run for a new build")
	}
}

func TestEntriesFollowTheirConditionsAfterTheFirstRun(t *testing.T) {
	h := newHarness(t)
	h.script(
		registry("always", ""),
		registry("once", `"conditions": ["onlyOnce"],`),
		registry("language", `"conditions": ["onLanguageChange"],`),
		registry("version", `"conditions": ["onVersionChange"],`))
	h.run()
	if first := h.windows.imports[0]; !strings.Contains(first, "once") ||
		!strings.Contains(first, "language") {
		t.Fatalf("first run %q", first)
	}
	h.installedBuild("build-2")
	h.run()

	second := h.windows.imports[len(h.windows.imports)-1]
	for word, want := range map[string]bool{"always": true, "version": true, "once": false, "language": false} {
		if strings.Contains(second, `"`+word+`"`) != want {
			t.Errorf("%s in second run: %v", word, !want)
		}
	}
}

func TestEntriesForOtherLanguagesAndBitnessAreSkipped(t *testing.T) {
	h := newHarness(t)
	ini := func(name, filter string) string {
		return fmt.Sprintf(
			`{"name": %q, %s, "install": {"action": "setIni", "arguments": {"filename": "{app}/%s.ini", "section": "s", "keyName": "k", "keyValue": "v"}}}`,
			name,
			filter,
			name,
		)
	}
	h.script(
		ini("en", `"languages": ["en"]`),
		ini("de", `"languages": ["de-DE"]`),
		ini("32", `"osBitness": ["32"]`),
	)
	h.run()
	for name, want := range map[string]bool{"en": true, "de": false, "32": false} {
		if exists(filepath.Join(h.install(), name+".ini")) != want {
			t.Errorf("%s.ini written: %v", name, !want)
		}
	}
}

func TestINIValuesGetWindowsPaths(t *testing.T) {
	h := newHarness(t)
	h.script(
		`{"name": "ini", "install": {"action": "setIni", "arguments": {"filename": "{app}\\System\\game.ini", "section": "Engine", "keyName": "Path", "keyValue": "{app}\\Data"}}}`,
	)
	h.run()
	want := "Path=" + h.windows.WindowsPath(h.install()) + `\Data`
	if got := h.read(
		filepath.Join(h.install(), "System", "game.ini"),
	); !strings.Contains(
		got,
		want,
	) {
		t.Errorf("%q has no %q", got, want)
	}
}

func TestSupportFilesAreCopiedKeepingWhatIsThere(t *testing.T) {
	h := newHarness(t)
	h.write(filepath.Join(h.support(), "app", "lure.ini"), "default")
	h.write(filepath.Join(h.support(), "app", "saves.dat"), "template")
	h.write(filepath.Join(h.install(), "saves.dat"), "the player's")
	h.script(
		`{"name": "config", "install": {"action": "supportData", "arguments": {"source": "{supportDir}/app", "target": "{app}", "type": "folder"}}}`,
		`{"name": "folder", "install": {"action": "supportData", "arguments": {"target": "{userdocs}/../Saved Games/Game", "type": "folder"}}}`,
	)

	if r := h.run(); len(r.Problems) != 0 {
		t.Fatal(r.Problems)
	}
	if h.read(filepath.Join(h.install(), "lure.ini")) != "default" ||
		h.read(filepath.Join(h.install(), "saves.dat")) != "the player's" {
		t.Error("wrong files")
	}
	if !exists(filepath.Join(h.windows.UserProfile(), "Saved Games", "Game")) {
		t.Error("folder not created")
	}
}

func TestHelpersRunFromSupportFilesAndBatchFilesThroughCmd(t *testing.T) {
	h := newHarness(t)
	h.write(filepath.Join(h.support(), "galaxy_game_2.0.exe"), "")
	h.write(filepath.Join(h.install(), "directplay.cmd"), "")
	h.script(
		`{"name": "helper", "install": {"action": "Execute", "arguments": {"executable": "galaxy_game_2.0.exe", "runAsAdmin": true}}}`,
		`{"name": "dplay", "install": {"action": "Execute", "arguments": {"executable": "directplay.cmd", "runAsAdmin": true}}}`,
	)

	r := h.run()

	c := h.windows.commands
	if len(c) != 2 || c[0].Executable != filepath.Join(h.support(), "galaxy_game_2.0.exe") ||
		!c[0].Elevated {
		t.Fatalf("commands %+v", c)
	}
	if want := []string{
		"/c",
		h.windows.WindowsPath(filepath.Join(h.install(), "directplay.cmd")),
	}; c[1].Executable != "cmd" ||
		!slices.Equal(c[1].Args, want) {
		t.Errorf("batch file %+v", c[1])
	}
	if r.Applied != 2 {
		t.Errorf("report %+v", r)
	}
}

func TestAFailingHelperIsReportedButNotRetried(t *testing.T) {
	h := newHarness(t)
	h.write(filepath.Join(h.install(), "firewall.cmd"), "")
	h.windows.exitCodes["firewall.cmd"] = 1
	h.script(
		`{"name": "firewall", "install": {"action": "Execute", "arguments": {"executable": "{app}/firewall.cmd"}}}`,
	)

	r := h.run()
	if !slices.Contains(r.Problems, "firewall: firewall.cmd exited with 1") || r.Incomplete {
		t.Errorf("report %+v", r)
	}
	if h.run().Ran {
		t.Error("retried")
	}
}

func TestAFailedRegistryImportIsRetried(t *testing.T) {
	h := newHarness(t)
	h.windows.exitCodes["reg"] = 1
	h.script(registry("a", ""))
	if !h.run().Incomplete {
		t.Fatal("not incomplete")
	}
	h.windows.exitCodes["reg"] = 0
	if !h.run().Ran {
		t.Error("not retried")
	}
}

func TestPathsOutsideTheGamesFoldersAreRefused(t *testing.T) {
	h := newHarness(t)
	h.write(filepath.Join(h.root, "important.txt"), "keep")
	h.script(
		`{"name": "escape", "install": {"action": "deleteData", "arguments": {"target": "{app}/../important.txt", "type": "file"}}}`,
	)
	r := h.run()
	if !exists(filepath.Join(h.root, "important.txt")) || !r.Incomplete || len(r.Problems) != 1 {
		t.Errorf("report %+v", r)
	}
}

func TestAWholeRootIsNeverDeleted(t *testing.T) {
	h := newHarness(t)
	h.mkdir(h.windows.UserProfile())
	h.script(
		`{"name": "app", "install": {"action": "deleteData", "arguments": {"target": "{app}", "type": "folder"}}}`,
		`{"name": "profile", "install": {"action": "deleteData", "arguments": {"target": "{userdocs}/..", "type": "folder"}}}`,
	)
	if r := h.run(); len(r.Problems) != 2 || !exists(h.install()) ||
		!exists(h.windows.UserProfile()) {
		t.Errorf("report %+v", r)
	}
}

func TestActionsItDoesNotKnowAreReported(t *testing.T) {
	h := newHarness(t)
	h.script(`{"name": "mystery", "install": {"action": "rebootComputer", "arguments": {}}}`)
	if r := h.run(); !slices.Equal(
		r.Problems,
		[]string{"mystery: unknown action 'rebootComputer', skipped"},
	) {
		t.Errorf("problems %q", r.Problems)
	}
}

func TestCompatibilityDatabasesAreSkippedUnderWine(t *testing.T) {
	h := newHarness(t)
	h.script(
		`{"name": "sdb", "install": {"action": "installSDB", "arguments": {"sdbFile": "{app}/game.sdb"}}}`,
	)
	if r := h.run(); len(h.windows.commands) != 0 || len(r.Problems) != 0 {
		t.Errorf("report %+v, commands %+v", r, h.windows.commands)
	}
}

func TestUninstallingRunsTheUninstallStepsAndForgetsTheGame(t *testing.T) {
	h := newHarness(t)
	h.mkdir(h.support())
	h.script(
		`{"name": "key", "uninstall": {"action": "delRegistry", "arguments": {"root": "HKEY_CURRENT_USER", "subkey": "Software/Studio/Game"}}}`,
	)
	h.run()

	if _, err := h.setup.Uninstall(
		t.Context(),
		productID,
		h.install(),
		"en-US",
		h.windows,
		nil,
	); err != nil {
		t.Fatal(err)
	}
	if len(h.windows.imports) != 1 ||
		!strings.Contains(h.windows.imports[0], `[-HKEY_CURRENT_USER\Software\Studio\Game]`) {
		t.Errorf("imports %q", h.windows.imports)
	}
	if exists(filepath.Dir(h.support())) {
		t.Error("support files kept")
	}
	if !h.run().Ran {
		t.Error("still recorded")
	}
}

func TestNoScriptMeansNothingToDo(t *testing.T) {
	h := newHarness(t)
	if h.run().Ran || len(h.windows.commands) != 0 {
		t.Error("did something")
	}
}

func TestParsingEveryActionSeenInRealScripts(t *testing.T) {
	s, err := ParseScript([]byte(`{
	  "productId": "42",
	  "actions": [
	    {"name": "r", "install": {"action": "setRegistry", "arguments": {"root": "HKEY_LOCAL_MACHINE", "subkey": "SOFTWARE/GOG.com/Games/{productID}", "valueName": "SKU", "valueData": "DIGITAL", "valueType": "String"}}},
	    {"name": "d", "uninstall": {"action": "delRegistry", "arguments": {"root": "HKCU", "subkey": "Software\\Studio"}}},
	    {"name": "i", "install": {"action": "setIni", "arguments": {"filename": "{app}/a.ini", "section": "S", "keyName": "K", "keyValue": "V", "keyType": "string", "utf8": false}}},
	    {"name": "s", "install": {"action": "supportData", "arguments": {"source": "{supportDir}/app", "target": "{app}", "type": "folder", "overwrite": true}}},
	    {"name": "x", "install": {"action": "deleteData", "arguments": {"target": "{app}/x.ini", "type": "file"}}},
	    {"name": "p", "install": {"action": "savePath", "arguments": {"savePath": "{userdocs}/Game", "type": "folder"}}},
	    {"name": "e", "install": {"action": "Execute", "arguments": {"executable": "galaxy_game.exe", "argument": "", "runAsAdmin": true, "workingDir": ""}}},
	    {"name": "b", "install": {"action": "installSDB", "arguments": {"GUID": "{8acc20fc}", "sdbFile": "{app}/game.sdb"}}}
	  ]
	}`))
	if err != nil || s.ProductID != 42 || len(s.Entries) != 8 {
		t.Fatalf("%+v, %v", s, err)
	}
	actions := make([]Action, len(s.Entries))
	for i, e := range s.Entries {
		actions[i] = cmpStep(e.Install, e.Uninstall).Action
	}
	if a, ok := actions[0].(*SetRegistry); !ok || a.Root != LocalMachine || a.Value == nil ||
		a.Value.Type != String ||
		a.Value.Data != "DIGITAL" {
		t.Errorf("setRegistry %+v", actions[0])
	}
	if a, ok := actions[1].(*DeleteRegistry); !ok || a.Root != CurrentUser {
		t.Errorf("delRegistry %+v", actions[1])
	}
	if a, ok := actions[2].(*SetINI); !ok || a.Key != "K" {
		t.Errorf("setIni %+v", actions[2])
	}
	if a, ok := actions[3].(*SupportData); !ok || !a.Overwrite || !a.Folder {
		t.Errorf("supportData %+v", actions[3])
	}
	if a, ok := actions[4].(*DeleteData); !ok || a.Folder {
		t.Errorf("deleteData %+v", actions[4])
	}
	if a, ok := actions[5].(*SavePath); !ok || a.Path != "{userdocs}/Game" {
		t.Errorf("savePath %+v", actions[5])
	}
	if a, ok := actions[6].(*Execute); !ok || !a.RunAsAdmin || a.Arguments != "" ||
		a.WorkingDir != "" {
		t.Errorf("execute %+v", actions[6])
	}
	if a, ok := actions[7].(*InstallSDB); !ok || a.File != "{app}/game.sdb" {
		t.Errorf("installSDB %+v", actions[7])
	}
}

func cmpStep(a, b *Step) *Step {
	if a != nil {
		return a
	}
	return b
}

func TestParsingIsLenientAboutCaseAndEmptyConditions(t *testing.T) {
	// Seen: ValueData capitalised, "conditions": "" instead of a list, and "action": "" on the entry.
	s, err := ParseScript([]byte(`{"productId": 7, "actions": [
	  {"name": "a", "action": "", "install": {"action": "setRegistry", "arguments": {"root": "HKLM", "subkey": "S", "ValueName": "N", "ValueData": "$00000032", "ValueType": "DWORD", "conditions": ""}}},
	  {"name": "b", "install": {"action": "setIni", "arguments": {"conditions": ["onLanguageChange", "onlyOnce"], "filename": "f", "section": "s", "keyName": "k", "keyValue": "v"}}}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	reg := s.Entries[0].Install
	if v := reg.Action.(*SetRegistry).Value; v == nil ||
		*v != (RegistryValue{"N", DWord, "$00000032"}) ||
		reg.Conditions != 0 {
		t.Errorf("registry %+v", reg)
	}
	if c := s.Entries[1].Install.Conditions; c != OnLanguageChange|OnlyOnce {
		t.Errorf("conditions %v", c)
	}
}

func TestAMalformedEntryDoesNotSinkTheScript(t *testing.T) {
	s, err := ParseScript([]byte(`{"productId": "1", "actions": [
	  {"name": "broken", "install": {"action": "setRegistry", "arguments": {"root": "HKXX", "subkey": "S"}}},
	  {"name": "missing", "install": {"action": "setIni", "arguments": {"filename": "f"}}},
	  {"name": "fine", "install": {"action": "savePath", "arguments": {"savePath": "{app}"}}}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := s.Entries[0].Install.Action.(*Unknown); !ok || !strings.Contains(a.Action, "HKXX") {
		t.Errorf("broken %+v", s.Entries[0].Install.Action)
	}
	if a, ok := s.Entries[1].Install.Action.(*Unknown); !ok ||
		!strings.Contains(a.Action, "section, keyName") {
		t.Errorf("missing %+v", s.Entries[1].Install.Action)
	}
	if _, ok := s.Entries[2].Install.Action.(*SavePath); !ok {
		t.Errorf("fine %+v", s.Entries[2].Install.Action)
	}
}

func TestAScriptWithoutAProductIsRefused(t *testing.T) {
	for _, data := range []string{`{"actions": []}`, `[]`, `not json`} {
		if _, err := ParseScript([]byte(data)); !errors.Is(err, ErrInvalidScript) {
			t.Errorf("%s: %v", data, err)
		}
	}
}

func TestLanguagesMatchByTagOrPrimaryLanguage(t *testing.T) {
	tests := []struct {
		languages []string
		language  string
		want      bool
	}{
		{nil, "en-US", true},
		{[]string{"*"}, "de-DE", true},
		{[]string{"en"}, "en-US", true},
		{[]string{"en-US"}, "en", true},
		{[]string{"de-DE"}, "en-US", false},
	}
	for _, tt := range tests {
		if got := (Entry{Languages: tt.languages}).AppliesTo(tt.language, true); got != tt.want {
			t.Errorf("%v for %s: %v", tt.languages, tt.language, got)
		}
	}
	e := Entry{OSBitness: []string{"64"}}
	if !e.AppliesTo("en-US", true) || e.AppliesTo("en-US", false) {
		t.Error("bitness")
	}
}

func TestINI(t *testing.T) {
	tests := []struct {
		name, before, section, key, value, want string
		utf8                                    bool
	}{
		{
			"replaces a key case-insensitively, keeping line endings",
			"[Engine]\r\nlanguage=int\r\nOther=1\r\n",
			"engine",
			"Language",
			"fra",
			"[Engine]\r\nLanguage=fra\r\nOther=1\r\n",
			false,
		},
		{
			"adds a missing key at the end of its section", "[A]\nx=1\n\n[B]\ny=2\n",
			"A", "z", "3", "[A]\nx=1\nz=3\n\n[B]\ny=2\n", true,
		},
		{
			"creates the file and section", "",
			"Localization", "SpeechLanguage", "EN", "[Localization]\r\nSpeechLanguage=EN\r\n", true,
		},
		{
			"appends a missing section", "[A]\nx=1\n",
			"B", "y", "2", "[A]\nx=1\n\n[B]\ny=2\n", true,
		},
		{
			"keeps Latin-1 as Latin-1", "[A]\nname=Andr\xe9\n",
			"A", "city", "Montr\u00e9al", "[A]\nname=Andr\xe9\ncity=Montr\xe9al\n", false,
		},
	}
	for _, tt := range tests {
		path := filepath.Join(t.TempDir(), "Config", "game.ini")
		if tt.before != "" {
			_ = os.MkdirAll(filepath.Dir(path), 0o750)
			_ = os.WriteFile(path, []byte(tt.before), 0o600)
		}
		if err := setINI(path, tt.section, tt.key, tt.value, tt.utf8); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != tt.want {
			t.Errorf("%s: %q", tt.name, got)
		}
	}
}

func TestRegistryFile(t *testing.T) {
	var f RegistryFile
	set := func(subkey string, v *RegistryValue, data string) {
		if err := f.Set(
			SetRegistry{Root: LocalMachine, Subkey: subkey, Value: v},
			data,
		); err != nil {
			t.Fatal(err)
		}
	}
	set(`Software/Studio\Game`, &RegistryValue{Name: "Path"}, `C:\Games\"Game"`)
	set(`Software\Studio\Game`, &RegistryValue{}, "default")
	want := "Windows Registry Editor Version 5.00\r\n\r\n" +
		"[HKEY_LOCAL_MACHINE\\Software\\Studio\\Game]\r\n\"Path\"=\"C:\\\\Games\\\\\\\"Game\\\"\"\r\n\r\n" +
		"[HKEY_LOCAL_MACHINE\\Software\\Studio\\Game]\r\n@=\"default\"\r\n\r\n"
	if f.String() != want {
		t.Errorf("%q", f.String())
	}

	// Deleting subkeys clears the key and creates nothing when no value follows.
	f.Reset()
	if err := f.Set(
		SetRegistry{Root: LocalMachine, Subkey: `Software\Game`, DeleteSubkeys: true},
		"",
	); err != nil {
		t.Fatal(err)
	}
	if s := f.String(); !strings.HasSuffix(s, "[-HKEY_LOCAL_MACHINE\\Software\\Game]\r\n\r\n") ||
		strings.Contains(s, "[HKEY_LOCAL_MACHINE") {
		t.Errorf("%q", s)
	}

	// A dword that is not one fails without adding anything.
	f.Reset()
	if err := f.Set(
		SetRegistry{Subkey: "S", Value: &RegistryValue{Name: "n", Type: DWord}},
		"lots",
	); err == nil ||
		!f.Empty() {
		t.Errorf("err %v, %q", err, f.String())
	}

	if b := f.Bytes(); b[0] != 0xFF || b[1] != 0xFE ||
		!strings.HasPrefix(fromUTF16(b), "Windows Registry Editor") {
		t.Errorf("% x", b[:8])
	}
}

func TestDWords(t *testing.T) {
	for data, want := range map[string]uint32{"768": 768, "$00000032": 0x32, "00000000": 0, "\t1\r\n": 1} {
		if got, err := parseDWord(data); err != nil || got != want {
			t.Errorf("%q: %d, %v", data, got, err)
		}
	}
	for _, data := range []string{"", "$", "4294967296", "-1", "0x10"} {
		if _, err := parseDWord(data); err == nil {
			t.Errorf("%q accepted", data)
		}
	}
}

func TestBinaryValues(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString
	// The start of Hercules' Config value: 05 CA AB 07, encoded as 05 C3 8A C2 AB 07.
	if got, _ := parseBinary(
		b64([]byte{0x05, 0xC3, 0x8A, 0xC2, 0xAB, 0x07}),
	); !slices.Equal(
		got,
		[]byte{0x05, 0xCA, 0xAB, 0x07},
	) {
		t.Errorf("latin-1 in utf-8: % x", got)
	}
	raw := []byte{0x01, 0xFF, 0x80, 0x00}
	if got, _ := parseBinary(b64(raw)); !slices.Equal(got, raw) {
		t.Errorf("raw: % x", got)
	}
	if _, err := parseBinary("not base64!"); err == nil {
		t.Error("accepted")
	}
}

func TestPaths(t *testing.T) {
	root := t.TempDir()
	windows := newFakeWindows(filepath.Join(root, "bottle"))
	p, err := NewPaths(filepath.Join(root, "game"), filepath.Join(root, "support", "7"), 7, windows)
	if err != nil {
		t.Fatal(err)
	}
	file := func(template, relativeTo string) string {
		t.Helper()
		got, err := p.File(template, relativeTo)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := file(
		`{app}\System\game.ini`,
		"",
	); got != filepath.Join(
		root,
		"game",
		"System",
		"game.ini",
	) {
		t.Error(got)
	}
	// Dishonored 2: saves are beside Documents, not in it.
	if got := file(
		"{userdocs}/../Saved Games/Arkane",
		"",
	); got != filepath.Join(
		windows.UserProfile(),
		"Saved Games",
		"Arkane",
	) {
		t.Error(got)
	}
	if got := file(
		"galaxy.exe",
		p.Support,
	); got != filepath.Join(
		root,
		"support",
		"7",
		"galaxy.exe",
	) {
		t.Error(got)
	}
	if got := file("{APP}/x", ""); got != filepath.Join(root, "game", "x") {
		t.Error("placeholders are not case-insensitive:", got)
	}
	for _, template := range []string{"{app}/../../etc/passwd", "{userdocs}/../../../outside", "/etc/passwd", "{windir}/system32", "setup.exe", "{app}/../game2"} {
		if got, err := p.File(template, ""); err == nil {
			t.Errorf("%s: %s", template, got)
		}
	}
	want := `C:\users\player\Documents\Game {5146ab8cb6b1ce11920c00aa006c4972} 7 {unknown}`
	if got := p.Value(
		`{userdocs}\Game {5146ab8cb6b1ce11920c00aa006c4972} {productID} {unknown}`,
	); got != want {
		t.Errorf("value %q", got)
	}
}

// prefix lays out a CrossOver bottle: drives c:, y: and z:, and a raw device that is not a drive.
func prefix(t *testing.T, drives bool) (*Wine, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Wine prefixes exist only on macOS and Linux")
	}
	dir := filepath.Join(t.TempDir(), "Games")
	if err := os.MkdirAll(filepath.Join(dir, "drive_c", "windows", "syswow64"), 0o750); err != nil {
		t.Fatal(err)
	}
	if drives {
		dosdevices := filepath.Join(dir, "dosdevices")
		_ = os.Mkdir(dosdevices, 0o750)
		for name, target := range map[string]string{"c:": "../drive_c", "y:": filepath.Dir(dir), "z:": "/", "d::": "/dev/null"} {
			if err := os.Symlink(target, filepath.Join(dosdevices, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return NewWine(
		launch.CrossOver{App: "/Applications/CrossOver.app", Bottle: "Games", BottlePath: dir},
	), dir
}

func TestWinePrefixes(t *testing.T) {
	w, dir := prefix(t, true)
	if got := w.WindowsPath(
		filepath.Join(dir, "drive_c", "users", "crossover", "Documents"),
	); got != `C:\users\crossover\Documents` {
		t.Error(got)
	}
	if got := w.WindowsPath(filepath.Join(dir, "drive_c")); got != `C:\` {
		t.Error(got)
	}
	if got := w.WindowsPath(filepath.Join(dir, "game")); got != `Y:\Games\game` {
		t.Error(got)
	}
	if !w.Is64Bit() || w.ID() != "crossover:Games" || w.CompatibilityDatabases() {
		t.Error("wrong environment")
	}
	if w.UserProfile() != filepath.Join(dir, "drive_c", "users", "crossover") {
		t.Error(w.UserProfile())
	}
	bare, _ := prefix(t, false)
	if got := bare.WindowsPath("/opt/games/x.exe"); got != `Z:\opt\games\x.exe` {
		t.Error(got)
	}
}

func TestHelperOutputIsLoggedIndented(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	var log strings.Builder
	code, err := runProcess(
		t.Context(),
		exec.Command("sh", "-c", `echo one; printf 'two\r\nthree' >&2; exit 3`),
		&log,
	)
	if err != nil || code != 3 || log.String() != "    one\n    two\n    three\n" {
		t.Errorf("code %d, %v, %q", code, err, log.String())
	}
}

func TestAStuckHelperIsStoppedWithWhatItStarted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	marker := filepath.Join(t.TempDir(), "survived")
	start := time.Now()
	// The child outlives its shell unless the whole group is stopped.
	_, err := runProcess(ctx, exec.Command("sh", "-c", "(sleep 1; touch "+marker+") & wait"), nil)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Errorf("err %v after %v", err, time.Since(start))
	}
	time.Sleep(1500 * time.Millisecond)
	if exists(marker) {
		t.Error("the helper's child kept running")
	}
}

func TestAStepSaysWhatItDoesAndWhen(t *testing.T) {
	s, err := ParseScript([]byte(`{"productId": "1", "actions": [
	  {"name": "a", "install": {"action": "deleteData", "arguments": {"target": "{app}/x.dat",
	    "conditions": ["onlyOnce", "onVersionChange"]}}},
	  {"name": "b", "install": {"action": "savePath", "arguments": {"savePath": "{userdocs}/Game"}}}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{
		"delete {app}/x.dat (only once, on version change)",
		"saves in {userdocs}/Game",
	} {
		if got := s.Entries[i].Install.String(); got != want {
			t.Errorf("entry %d = %q, want %q", i, got, want)
		}
	}
}
