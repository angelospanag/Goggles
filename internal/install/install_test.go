package install

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/angelospanag/goggles/internal/gog/contentsystem"
	"github.com/angelospanag/goggles/internal/manifest"
)

const productID = 1136126792

const marker = `{
  "buildId": "56635440836961629", "gameId": "1136126792", "name": "Absolute Drift",
  "playTasks": [{"isPrimary": true, "path": "Contents/MacOS/absolutedrift", "type": "FileTask"}],
  "version": 1
}`

func writeFile(t *testing.T, p, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fakeInstall puts a marker for id in root/name, or in its Contents/Resources for a bundle.
func fakeInstall(t *testing.T, root, name string, bundle bool, id int64) string {
	t.Helper()
	dir := filepath.Join(root, name)
	markerDir := dir
	if bundle {
		markerDir = filepath.Join(dir, "Contents", "Resources")
	}
	writeFile(t, filepath.Join(markerDir, "goggame-"+strconv.FormatInt(id, 10)+".info"),
		strings.ReplaceAll(marker, "1136126792", strconv.FormatInt(id, 10)))
	return dir
}

func TestInstallPath(t *testing.T) {
	l := Library{Root: t.TempDir()}
	if got, err := l.Path(
		productID,
		"absolutedrift.app",
	); err != nil ||
		got != filepath.Join(l.Root, "absolutedrift.app") {
		t.Errorf("got %q, %v", got, err)
	}
	// A build that names no directory goes under its product id.
	if got, err := l.Path(productID, ""); err != nil || got != filepath.Join(l.Root, "1136126792") {
		t.Errorf("got %q, %v", got, err)
	}
	// The name is GOG's input.
	for _, bad := range []string{"../elsewhere", "/Applications/Evil.app", "a/../../b"} {
		if got, err := l.Path(productID, bad); err == nil {
			t.Errorf("%q became %q", bad, got)
		}
	}
}

func TestScanFindsInstalls(t *testing.T) {
	root := t.TempDir()
	fakeInstall(t, root, "absolutedrift.app", true, productID)
	fakeInstall(t, root, "Baldur's Gate", false, 1207658930)
	// Not installs: a folder of screenshots, and a marker that cannot be read.
	writeFile(t, filepath.Join(root, "Screenshots", "2026", "shot.png"), "not a game")
	writeFile(t, filepath.Join(root, "Broken", "goggame-1.info"), "{ not json")

	l := Library{Root: root}
	if n := len(l.Scan()); n != 2 {
		t.Errorf("%d installs", n)
	}
	// Play-task paths are relative to the bundle, not to Contents/Resources.
	drift, ok := l.Find(productID)
	if !ok || drift.Path != filepath.Join(root, "absolutedrift.app") ||
		drift.Name != "Absolute Drift" ||
		drift.BuildID != "56635440836961629" {
		t.Errorf("found %+v, %v", drift, ok)
	}
	if bg, ok := l.Find(1207658930); !ok || bg.Path != filepath.Join(root, "Baldur's Gate") {
		t.Errorf("found %+v, %v", bg, ok)
	}
	if _, ok := l.Find(42); ok {
		t.Error("found a game that is not there")
	}
	if got := (Library{Root: filepath.Join(root, "nowhere")}).Scan(); got != nil {
		t.Errorf("absent root holds %v", got)
	}
}

func TestHasInfo(t *testing.T) {
	root := t.TempDir()
	dir := fakeInstall(t, root, "absolutedrift.app", true, productID)
	if !HasInfo(dir, productID) || HasInfo(dir, 42) ||
		HasInfo(filepath.Join(root, "nothing"), productID) {
		t.Error("wrong answer")
	}
	info, err := ReadInfo(dir, productID)
	if err != nil || len(info.PlayTasks) != 1 || !info.PlayTasks[0].Runnable() {
		t.Errorf("info %+v, %v", info, err)
	}
}

// game makes an install of exactly size bytes.
func game(t *testing.T, root, name string, size int, id int64) string {
	t.Helper()
	dir := filepath.Join(root, name)
	writeFile(t, filepath.Join(dir, "goggame-"+strconv.FormatInt(id, 10)+".info"), "")
	writeFile(t, filepath.Join(dir, "data", "content.bin"), strings.Repeat("x", size))
	return dir
}

func TestUninstallRemovesAnInstall(t *testing.T) {
	root := t.TempDir()
	dir := game(t, root, "Absolute Drift", 2048, productID)
	if Size(dir) != 2048 || Size(filepath.Join(root, "nothing")) != 0 {
		t.Errorf("size %d", Size(dir))
	}
	got, err := Uninstall(root, dir, productID)
	if err != nil || !got.Removed || got.BytesFreed != 2048 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("still there")
	}

	bundle := fakeInstall(t, root, "absolutedrift.app", true, productID)
	if got, err := Uninstall(root, bundle, productID); err != nil || !got.Removed {
		t.Errorf("bundle: %+v, %v", got, err)
	}
	// An install already gone is not an error.
	if got, err := Uninstall(
		root,
		filepath.Join(root, "Never Installed"),
		productID,
	); err != nil ||
		got.Removed {
		t.Errorf("gone: %+v, %v", got, err)
	}
}

func TestUninstallRefusesAnythingButThisGamesInstall(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "library")
	outside := game(t, parent, "outside", 1, productID)
	otherGame := game(t, root, "Some Other Game", 10, 999)
	stray := filepath.Join(root, "Documents")
	writeFile(t, filepath.Join(stray, "important.txt"), "do not delete")

	tests := map[string]string{
		"the root itself":         root,
		"outside the root":        outside,
		"climbing out":            filepath.Join(root, "..", "outside"),
		"another game":            otherGame,
		"a folder with no marker": stray,
	}
	if runtime.GOOS != "windows" {
		real := game(t, parent, "real", 1, productID)
		link := filepath.Join(root, "linked")
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		tests["a link"] = link
	}
	for name, dir := range tests {
		if _, err := Uninstall(root, dir, productID); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: err %v", name, err)
		}
	}
	kept := []string{root, outside, otherGame, filepath.Join(stray, "important.txt")}
	if runtime.GOOS != "windows" {
		kept = append(kept, filepath.Join(parent, "real"))
	}
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
}

func TestRemoveFiles(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"winmm.dll", "old/deep/level.dat", "data/kept.dat", "data/gone.dat"} {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(p)), p)
	}
	n, err := RemoveFiles(
		dir,
		[]string{
			"winmm.dll",
			filepath.FromSlash("old/deep/level.dat"),
			filepath.FromSlash("data/gone.dat"),
			"never-downloaded.bin",
		},
	)
	if err != nil || n != 3 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	// Emptied folders go; the install directory and what is still in use stay.
	for p, want := range map[string]bool{"winmm.dll": false, "old": false, "data/kept.dat": true, ".": true} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); (err == nil) != want {
			t.Errorf("%s: exists %v", p, err == nil)
		}
	}
}

func TestRemoveFilesStaysInside(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "install")
	writeFile(t, filepath.Join(parent, "outside.txt"), "keep me")
	if _, err := RemoveFiles(
		dir,
		[]string{filepath.Join("..", "outside.txt")},
	); !errors.Is(
		err,
		ErrRefused,
	) {
		t.Errorf("err %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	elsewhere := filepath.Join(parent, "elsewhere")
	writeFile(t, filepath.Join(elsewhere, "precious.dat"), "keep me")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if n, err := RemoveFiles(
		dir,
		[]string{filepath.Join("linked", "precious.dat")},
	); err != nil ||
		n != 0 {
		t.Errorf("deleted %d through a link, %v", n, err)
	}
	for _, kept := range []string{filepath.Join(parent, "outside.txt"), filepath.Join(elsewhere, "precious.dat")} {
		if _, err := os.Stat(kept); err != nil {
			t.Error(err)
		}
	}
}

func TestUnfinished(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "unfinished-installs.json")
	install := filepath.Join(dir, "Games", "Baldur's Gate II")
	if err := NewUnfinished(path).Mark(1207666373, install); err != nil {
		t.Fatal(err)
	}
	reloaded := NewUnfinished(path)
	if !reloaded.Has(1207666373, install+string(filepath.Separator)) {
		t.Error("lost across a restart")
	}
	// Only the install that was interrupted counts.
	if reloaded.Has(1207666373, filepath.Join(dir, "new-library", "Baldur's Gate II")) ||
		reloaded.Has(2, install) {
		t.Error("another install counts")
	}
	if err := reloaded.Clear(1207666373); err != nil {
		t.Fatal(err)
	}
	if NewUnfinished(path).Has(1207666373, install) {
		t.Error("not cleared")
	}
	writeFile(t, path, "{ not json")
	if NewUnfinished(path).Has(1, dir) {
		t.Error("an unreadable record holds something")
	}
}

func TestTheQueueComesBackInOrder(t *testing.T) {
	q := Queue{Path: filepath.Join(t.TempDir(), "nested", "downloads.json")}
	if len(q.Load()) != 0 {
		t.Error("no file is not an empty queue")
	}
	entry := func(id int64, paused bool) Queued {
		e := Queued{
			ProductID: id,
			Title:     "Game",
			OS:        "osx",
			BuildID:   "build-" + strconv.FormatInt(id, 10),
			Path:      "/Games/x",
			Paused:    paused,
		}
		if id == 2 {
			e.RemoveAfter = []string{"old.dll"}
		}
		return e
	}
	if err := q.Save([]Queued{entry(3, false), entry(1, true), entry(2, false)}); err != nil {
		t.Fatal(err)
	}
	got := q.Load()
	if len(got) != 3 || got[0].ProductID != 3 || got[0].BuildID != "build-3" || !got[1].Paused ||
		!slices.Equal(got[2].RemoveAfter, []string{"old.dll"}) {
		t.Errorf("queue %+v", got)
	}
	writeFile(t, q.Path, "[{")
	if len(q.Load()) != 0 {
		t.Error("a broken file is not an empty queue")
	}
}

func TestCheckUpdate(t *testing.T) {
	build := func(id, branch string, generation int) contentsystem.Build {
		b := contentsystem.Build{BuildID: id, Generation: generation}
		if branch != "" {
			b.Branch = &branch
		}
		return b
	}
	list := func(builds ...contentsystem.Build) contentsystem.BuildList {
		return contentsystem.BuildList{Items: builds}
	}
	tests := []struct {
		name      string
		list      contentsystem.BuildList
		installed string
		available bool
		latest    string
	}{
		{
			"an older build on the default branch",
			list(build("3", "", 2), build("2", "", 2), build("1", "", 2)),
			"2",
			true,
			"3",
		},
		{"the newest build", list(build("3", "", 2), build("2", "", 2)), "3", false, "3"},
		{
			"a newer beta is not for a default install",
			list(build("4", "beta", 2), build("3", "", 2), build("2", "", 2)),
			"3",
			false,
			"3",
		},
		{
			"a beta install follows its branch",
			list(build("5", "beta", 2), build("4", "", 2), build("3", "beta", 2)),
			"3",
			true,
			"5",
		},
		{
			"a withdrawn build compares with the default branch",
			list(build("4", "beta", 2), build("3", "", 2)),
			"withdrawn",
			true,
			"3",
		},
		{
			"generation 1 is never offered",
			list(build("3", "", 1), build("2", "", 2)),
			"2",
			false,
			"2",
		},
	}
	for _, tt := range tests {
		s := CheckUpdate(tt.list, tt.installed)
		if s.Available != tt.available || s.Latest == nil || s.Latest.BuildID != tt.latest {
			t.Errorf("%s: %+v", tt.name, s)
		}
	}
}

func file(p, content string, compressed int64) manifest.File {
	return manifest.File{
		Path:      filepath.FromSlash(p),
		ProductID: 1,
		SHA256:    "sha-" + content,
		Chunks: []manifest.Chunk{
			{
				CompressedMD5:  "c-" + content,
				MD5:            "m-" + content,
				Size:           64,
				CompressedSize: compressed,
			},
		},
	}
}

func build(files ...manifest.File) manifest.Build { return manifest.Build{ID: "b", Files: files} }

func filePaths(files []manifest.File) []string {
	var out []string
	for _, f := range files {
		out = append(out, filepath.ToSlash(f.Path))
	}
	return out
}

func TestCompare(t *testing.T) {
	d := Compare(
		build(
			file("hercules.exe", "old", 10),
			file("winmm.dll", "w", 10),
			file("data/level1.dat", "l1", 10),
		),
		build(
			file("hercules.exe", "new", 10),
			file("_inmm.dll", "i", 10),
			file("data/level1.dat", "l1", 10),
		),
	)
	if !slices.Equal(filePaths(d.Changed), []string{"hercules.exe"}) ||
		!slices.Equal(filePaths(d.Added), []string{"_inmm.dll"}) ||
		!slices.Equal(d.Removed, []string{"winmm.dll"}) ||
		d.Unchanged != 1 {
		t.Errorf("diff %+v", d)
	}

	// Support files are not in the install, so they are never removed from it.
	support := file("1/app/lure.ini", "s", 10)
	support.Flags = []string{"support"}
	if d := Compare(
		build(file("game.exe", "g", 10), support),
		build(file("game.exe", "g", 10)),
	); len(
		d.Removed,
	) != 0 {
		t.Errorf("removed %v", d.Removed)
	}

	// A path that only changed case is the same file.
	if d := Compare(
		build(file("Data/Level1.dat", "x", 10)),
		build(file("data/level1.dat", "x", 10)),
	); len(d.Removed)+len(d.Added) != 0 ||
		d.Unchanged != 1 {
		t.Errorf("case: %+v", d)
	}

	// Without whole-file hashes, the chunks decide.
	a, b, c := file(
		"game.bin",
		"same",
		10,
	), file(
		"game.bin",
		"same",
		10,
	), file(
		"game.bin",
		"different",
		10,
	)
	a.SHA256, b.SHA256, c.SHA256 = "", "", ""
	if Compare(build(a), build(b)).Unchanged != 1 || len(Compare(build(a), build(c)).Changed) != 1 {
		t.Error("chunks ignored")
	}

	// The download estimate counts only what is new or changed.
	d = Compare(
		build(file("changed.bin", "old", 10), file("same.bin", "s", 1000)),
		build(
			file("changed.bin", "new", 100),
			file("added.bin", "a", 50),
			file("same.bin", "s", 1000),
		),
	)
	if d.DownloadSize() != 150 {
		t.Errorf("estimate %d", d.DownloadSize())
	}
}
