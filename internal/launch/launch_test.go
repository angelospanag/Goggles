package launch

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/angelospanag/goggles/internal/install"
)

const productID = 1136126792

// windowsInfo was captured from a real Windows install.
const windowsInfo = `{
  "buildId": "56631974714622235", "clientId": "52472569771423029", "gameId": "1136126792",
  "language": "English", "name": "Absolute Drift", "osBitness": ["64"],
  "playTasks": [{"category": "game", "isPrimary": true, "languages": ["en-US"], "name": "Absolute Drift",
                 "path": "absolutedrift.exe", "type": "FileTask"}],
  "rootGameId": "1136126792", "version": 1
}`

// macInfo was captured from the same game's macOS install, where it lives in the bundle.
const macInfo = `{
  "buildId": "56635440836961629", "gameId": "1136126792", "name": "Absolute Drift",
  "playTasks": [{"category": "game", "isPrimary": true, "name": "Absolute Drift",
                 "path": "Contents/MacOS/absolutedrift", "type": "FileTask"}],
  "version": 1
}`

func writeFile(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestResolvingAnInstall(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "goggame-1136126792.info"), []byte(windowsInfo))
	target, err := ResolveInstall(dir, productID)
	if err != nil {
		t.Fatal(err)
	}
	if target.Name != "Absolute Drift" ||
		target.Executable != filepath.Join(dir, "absolutedrift.exe") ||
		target.WorkingDir != dir ||
		target.Bundle != "" {
		t.Errorf("target %+v", target)
	}

	if _, err := ResolveInstall(t.TempDir(), productID); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no info file: %v", err)
	}
	broken := t.TempDir()
	writeFile(t, filepath.Join(broken, "goggame-1136126792.info"), []byte("{ not json"))
	if _, err := ResolveInstall(
		broken,
		productID,
	); err == nil ||
		!strings.Contains(err.Error(), "reading") {
		t.Errorf("corrupt info file: %v", err)
	}
}

func TestTheEnclosingBundleIsFound(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "absolutedrift.app")
	writeFile(
		t,
		filepath.Join(bundle, "Contents", "Resources", "goggame-1136126792.info"),
		[]byte(macInfo),
	)
	target, err := ResolveInstall(bundle, productID)
	if err != nil || target.Bundle != bundle {
		t.Errorf("target %+v, %v", target, err)
	}
}

func TestChoosingAPlayTask(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name  string
		tasks []install.PlayTask
		want  string
	}{
		{"primary over earlier ones", []install.PlayTask{
			{Name: "Config", Path: "config.exe", Type: "FileTask"},
			{Name: "Game", Path: "game.exe", Type: "FileTask", IsPrimary: true},
		}, "Game"},
		{"first runnable without a primary", []install.PlayTask{
			{Name: "Manual", Link: "https://gog.com", Type: "URLTask"},
			{Name: "Game", Path: "game.exe", Type: "FileTask"},
		}, "Game"},
	}
	for _, tt := range tests {
		got, err := Resolve(install.Info{PlayTasks: tt.tasks}, dir)
		if err != nil || got.Name != tt.want {
			t.Errorf("%s: %+v, %v", tt.name, got, err)
		}
	}
	if _, err := Resolve(
		install.Info{
			PlayTasks: []install.PlayTask{
				{Name: "Support", Link: "https://gog.com", Type: "URLTask"},
			},
		},
		dir,
	); !errors.Is(
		err,
		ErrNoPlayTask,
	) {
		t.Errorf("URL tasks only: %v", err)
	}
	if _, err := Resolve(
		install.Info{
			PlayTasks: []install.PlayTask{
				{Path: `..\..\..\usr\bin\evil`, Type: "FileTask", IsPrimary: true},
			},
		},
		dir,
	); err == nil {
		t.Error("a play task outside the install was accepted")
	}
	got, err := Resolve(
		install.Info{
			PlayTasks: []install.PlayTask{
				{Path: "bin/game.exe", WorkingDir: "data", Type: "FileTask"},
			},
		},
		dir,
	)
	if err != nil || got.WorkingDir != filepath.Join(dir, "data") {
		t.Errorf("working dir %q, %v", got.WorkingDir, err)
	}
}

func TestLaunchingSomethingMissingSaysSo(t *testing.T) {
	dir := t.TempDir()
	if _, err := Start(
		Target{
			Name:       "Absolute Drift",
			Executable: filepath.Join(dir, "missing.exe"),
			WorkingDir: dir,
		},
		nil,
		"",
	); !errors.Is(
		err,
		fs.ErrNotExist,
	) {
		t.Errorf("err %v", err)
	}
	game := filepath.Join(dir, "Game.exe")
	writeFile(t, game, []byte("MZ"))
	runner := Wine{Binary: filepath.Join(dir, "missing-wine"), WinePrefix: dir}
	_, err := Start(Target{Name: "Game", Executable: game, WorkingDir: dir}, runner, "")
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "missing-wine") {
		t.Errorf("err %v", err)
	}
}

func TestPlayingWithLogsKeepsWhatTheGamePrintsAndHowItEnded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs a shell script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "game.sh")
	writeFile(t, script, []byte("#!/bin/sh\necho out-line\necho err-line >&2\nexit 3\n"))
	logPath := filepath.Join(dir, "logs", "game.log")
	p, err := Start(Target{Name: "Game", Executable: script, WorkingDir: dir}, nil, logPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err == nil {
		t.Error("exit code 3 reported as success")
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(log)
	for _, want := range []string{"out-line", "err-line", "# exited with code 3"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if !strings.HasPrefix(text, "# ") {
		t.Errorf("no header:\n%s", text)
	}
}

func target(arguments string) Target {
	return Target{
		Name:       "Tyranny",
		Executable: "/Games/Tyranny/Tyranny.exe",
		WorkingDir: "/Games/Tyranny",
		Arguments:  arguments,
	}
}

func TestCrossOverRunsTheGameInItsBottle(t *testing.T) {
	r := CrossOver{App: "/Applications/CrossOver.app", Bottle: "Games"}
	cmd := r.Command(target("-skipintro"))
	if cmd.Path != filepath.Join(
		"/Applications/CrossOver.app",
		"Contents",
		"SharedSupport",
		"CrossOver",
		"bin",
		"wine",
	) {
		t.Errorf("path %s", cmd.Path)
	}
	if want := []string{
		"--bottle",
		"Games",
		"--workdir",
		"/Games/Tyranny",
		"/Games/Tyranny/Tyranny.exe",
		"-skipintro",
	}; !slices.Equal(
		cmd.Args[1:],
		want,
	) {
		t.Errorf("args %q", cmd.Args[1:])
	}
	if cmd.Dir != "/Games/Tyranny" || r.Name() != "CrossOver (Games)" {
		t.Errorf("dir %q, name %q", cmd.Dir, r.Name())
	}
}

func TestWineRunsTheGameInItsPrefix(t *testing.T) {
	cmd := Wine{Binary: "/opt/homebrew/bin/wine", WinePrefix: "/Users/me/.wine-goggles"}.Command(
		target(`-config "C:\Program Files\cfg.ini" -windowed`))
	if cmd.Path != "/opt/homebrew/bin/wine" || cmd.Dir != "/Games/Tyranny" {
		t.Errorf("path %s, dir %s", cmd.Path, cmd.Dir)
	}
	// The play task's arguments are split rather than passed as one.
	if want := []string{
		"/Games/Tyranny/Tyranny.exe",
		"-config",
		`C:\Program Files\cfg.ini`,
		"-windowed",
	}; !slices.Equal(
		cmd.Args[1:],
		want,
	) {
		t.Errorf("args %q", cmd.Args[1:])
	}
	if !slices.Contains(cmd.Env, "WINEPREFIX=/Users/me/.wine-goggles") {
		t.Error("no WINEPREFIX")
	}
}

func TestSplitCommandLine(t *testing.T) {
	tests := []struct {
		line string
		want []string
	}{
		{"a b  c", []string{"a", "b", "c"}},
		{`"two words" plain`, []string{"two words", "plain"}},
		{`a\\b c:\dir\`, []string{`a\\b`, `c:\dir\`}},
		{`"a\"b"`, []string{`a"b`}},
		{`"a\\" b`, []string{`a\`, "b"}},
		{`"say ""hi"""`, []string{`say "hi"`}},
		{`"" x`, []string{"", "x"}},
		{"   ", nil},
	}
	for _, tt := range tests {
		if got := SplitCommandLine(tt.line); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.line, got, tt.want)
		}
	}
	for _, args := range [][]string{{"import", `Z:\tmp\a b.reg`, "/reg:32"}, {"", `a"b`, `C:\dir\`, `x\\"y`}} {
		if got := SplitCommandLine(JoinCommandLine(args)); !slices.Equal(got, args) {
			t.Errorf("%q came back as %q", args, got)
		}
	}
}

// crossOverAt installs a fake CrossOver with bottles under root.
func crossOverAt(t *testing.T, root string, bottles ...string) (app, bottlesDir string) {
	t.Helper()
	app, bottlesDir = filepath.Join(root, "CrossOver.app"), filepath.Join(root, "Bottles")
	writeFile(
		t,
		filepath.Join(app, "Contents", "SharedSupport", "CrossOver", "bin", "wine"),
		[]byte("#!/bin/sh"),
	)
	for _, b := range bottles {
		writeFile(t, filepath.Join(bottlesDir, b, "cxbottle.conf"), nil)
	}
	return app, bottlesDir
}

func ids(runners []Runner) []string {
	var out []string
	for _, r := range runners {
		out = append(out, r.ID())
	}
	return out
}

func TestFindingRunners(t *testing.T) {
	root := t.TempDir()
	prefix := filepath.Join(root, "prefix")
	wine := filepath.Join(root, "bin", "wine")

	// Bottles without CrossOver itself, and no Wine: nothing.
	writeFile(t, filepath.Join(root, "Bottles", "Orphan", "cxbottle.conf"), nil)
	if got := findRunners(
		filepath.Join(root, "CrossOver.app"),
		filepath.Join(root, "Bottles"),
		[]string{wine},
		prefix,
	); len(
		got,
	) != 0 {
		t.Errorf("found %v", ids(got))
	}

	app, bottles := crossOverAt(t, root, "Steam", "Games")
	// A folder that is not a bottle is not offered.
	if err := os.MkdirAll(filepath.Join(bottles, "not-a-bottle"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, wine, []byte("#!/bin/sh"))
	got := findRunners(app, bottles, []string{filepath.Join(root, "missing", "wine"), wine}, prefix)
	if want := []string{
		"crossover:Games",
		"crossover:Orphan",
		"crossover:Steam",
		"wine:" + wine,
	}; !slices.Equal(
		ids(got),
		want,
	) {
		t.Errorf("found %v, want %v", ids(got), want)
	}
	if w, ok := got[len(got)-1].(Wine); !ok || w.WinePrefix != prefix {
		t.Errorf("wine %+v", got[len(got)-1])
	}
}

func TestUserProfiles(t *testing.T) {
	root := t.TempDir()
	app, bottles := crossOverAt(t, root, "Games", "Other")
	users := func(bottle string) string { return filepath.Join(bottles, bottle, "drive_c", "users") }
	for _, d := range []string{
		filepath.Join(users("Games"), "crossover"), filepath.Join(users("Games"), "Public"),
		filepath.Join(users("Other"), "someone"), filepath.Join(users("Other"), "Public"),
	} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	got := findRunners(app, bottles, nil, "")
	// A bottle's saves are in its crossover user; a prefix with one other user uses that one.
	if got[0].UserProfile() != filepath.Join(users("Games"), "crossover") ||
		got[1].UserProfile() != filepath.Join(users("Other"), "someone") {
		t.Errorf("profiles %q %q", got[0].UserProfile(), got[1].UserProfile())
	}
	// A Wine prefix not created yet expects the user running Goggles.
	prefix := filepath.Join(root, "prefix")
	if got := (Wine{Binary: "wine", WinePrefix: prefix}).UserProfile(); got != filepath.Join(
		prefix,
		"drive_c",
		"users",
		currentUser(),
	) {
		t.Errorf("profile %q", got)
	}
}

func TestPreferences(t *testing.T) {
	games := CrossOver{App: "/CrossOver.app", Bottle: "Games"}
	steam := CrossOver{App: "/CrossOver.app", Bottle: "Steam"}
	wine := Wine{Binary: "/usr/bin/wine", WinePrefix: "/p"}
	path := filepath.Join(t.TempDir(), "nested", "runners.json")
	p := NewPreferences(path)

	if p.Choose(1, nil) != nil {
		t.Error("chose from nothing")
	}
	if p.Choose(1, []Runner{games, wine}) != Runner(games) {
		t.Error("the first available is not offered")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.Remember(1, steam))
	must(p.Remember(2, wine))
	all := []Runner{games, steam, wine}
	// A game keeps its choice across instances; a new one starts with the last picked.
	if NewPreferences(path).Choose(1, all) != Runner(steam) || p.Choose(3, all) != Runner(wine) {
		t.Error("choices lost")
	}
	// A remembered runner that is gone falls back.
	if p.Choose(1, []Runner{games}) != Runner(games) {
		t.Error("no fallback")
	}
	// A default set in settings applies to new games only.
	must(p.SetDefault(games))
	if p.Choose(1, all) != Runner(steam) || p.Choose(4, all) != Runner(games) ||
		NewPreferences(path).Default(all) != Runner(games) {
		t.Error("default misapplied")
	}
	if p.Default([]Runner{wine}) != nil {
		t.Error("a default that is gone is still the default")
	}
	writeFile(t, path, []byte("{ not json"))
	if NewPreferences(path).Choose(1, []Runner{games}) != Runner(games) {
		t.Error("a corrupt file is not treated as no preference")
	}
}

func machO(magic, cpu uint32) []byte {
	b := make([]byte, 32)
	binary.LittleEndian.PutUint32(b, magic)
	binary.LittleEndian.PutUint32(b[4:], cpu)
	return b
}

func universal(cpus ...uint32) []byte {
	b := make([]byte, 8+20*len(cpus))
	binary.BigEndian.PutUint32(b, 0xcafebabe)
	binary.BigEndian.PutUint32(b[4:], uint32(len(cpus)))
	for i, cpu := range cpus {
		binary.BigEndian.PutUint32(b[8+20*i:], cpu)
	}
	return b
}

func TestArchitectures(t *testing.T) {
	dir := t.TempDir()
	javaClass := make([]byte, 16)
	binary.BigEndian.PutUint32(javaClass, 0xcafebabe)
	binary.BigEndian.PutUint32(javaClass[4:], 0x34)
	tests := map[string]struct {
		data []byte
		want Arch
	}{
		"intel":     {machO(0xfeedfacf, 0x01000007), ArchX64},
		"arm":       {machO(0xfeedfacf, 0x0100000c), ArchARM64},
		"universal": {universal(0x01000007, 0x0100000c), ArchX64 | ArchARM64},
		"launch.sh": {[]byte("#!/bin/sh\nexec ./game\n"), 0},
		// Same magic number; the next field is a class-file version, not a slice count.
		"Main.class": {javaClass, 0},
	}
	for name, tt := range tests {
		p := filepath.Join(dir, name)
		writeFile(t, p, tt.data)
		if got := Architectures(p); got != tt.want {
			t.Errorf("%s: %b, want %b", name, got, tt.want)
		}
	}
	if Architectures(filepath.Join(dir, "gone")) != 0 {
		t.Error("a missing file has architectures")
	}
	if runtime.GOOS == "darwin" && Architectures("/usr/bin/true")&ArchARM64 == 0 {
		t.Error("macOS's own universal binaries have no arm64 slice")
	}
}
