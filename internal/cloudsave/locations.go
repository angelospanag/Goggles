// Package cloudsave keeps a game's saves in step with GOG's cloud storage, before it starts and
// after it exits.
//
// Syncer compares the local files, the cloud's and a record of the last sync, and copies whichever
// side changed; if both did, it reports a conflict. Locations finds the save folders, natively or
// inside a Wine prefix. Snapshots keeps restorable copies of the local saves.
//
// A sync never deletes a save on either side.
package cloudsave

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/angelospanag/goggles/internal/gog/remoteconfig"
	"github.com/angelospanag/goggles/internal/launch"
)

// Folder is a save location resolved to a folder on this machine.
type Folder struct {
	// Name prefixes the location's files in cloud storage.
	Name string
	Dir  string
}

// Locations turns remote-config's save templates (<?APPLICATION_SUPPORT?>/…) into folders, for one
// game on one platform.
//
// Only APPLICATION_SUPPORT and APPLICATION_DATA_LOCAL_LOW have been seen live; the other names are
// from gogdl.
type Locations struct {
	roots map[string]string
	// Scope is the Windows profile the saves are in, "" for a native build. Sync records are kept
	// per scope, or moving a game between bottles would make stale saves look new.
	Scope string
}

// MacLocations are a native macOS build's, for the user whose home is home.
func MacLocations(install, home string) Locations {
	return Locations{roots: map[string]string{
		"INSTALL":             install,
		"APPLICATION_SUPPORT": filepath.Join(home, "Library", "Application Support"),
		"DOCUMENTS":           filepath.Join(home, "Documents"),
	}}
}

// WindowsLocations are a Windows build's, given the Windows user's profile folder.
func WindowsLocations(install, profile string) Locations {
	appData := filepath.Join(profile, "AppData")
	return Locations{roots: map[string]string{
		"INSTALL":                    install,
		"APPLICATION_DATA_ROAMING":   filepath.Join(appData, "Roaming"),
		"APPLICATION_DATA_LOCAL":     filepath.Join(appData, "Local"),
		"APPLICATION_DATA_LOCAL_LOW": filepath.Join(appData, "LocalLow"),
		"DOCUMENTS":                  filepath.Join(profile, "Documents"),
		"SAVED_GAMES":                filepath.Join(profile, "Saved Games"),
	}, Scope: profile}
}

// LinuxLocations are a Linux build's. No Linux template has been seen, so only <?INSTALL?>
// resolves.
func LinuxLocations(install string) Locations {
	return Locations{roots: map[string]string{"INSTALL": install}}
}

// BuildLocations are those of a build of os started through runner, or natively when it is nil. It
// returns false when the runner is missing or its prefix unknown.
func BuildLocations(os, install string, runner launch.Runner) (Locations, bool) {
	if runner == nil {
		return NativeLocations(os, install)
	}
	if profile := runner.UserProfile(); os == "windows" && profile != "" {
		return WindowsLocations(install, profile), true
	}
	return Locations{}, false
}

// NativeLocations are those of a build of os running natively here; false if it cannot.
func NativeLocations(buildOS, install string) (Locations, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Locations{}, false
	}
	switch {
	case buildOS == "osx" && runtime.GOOS == "darwin":
		return MacLocations(install, home), true
	case buildOS == "linux" && runtime.GOOS == "linux":
		return LinuxLocations(install), true
	case buildOS == "windows" && runtime.GOOS == "windows":
		return WindowsLocations(install, home), true
	}
	return Locations{}, false
}

// Resolve returns the folder loc names. It returns false for an unknown placeholder, or a template
// that climbs out of its folder: templates are GOG's input.
func (l Locations) Resolve(loc remoteconfig.Location) (Folder, bool) {
	rest, ok := strings.CutPrefix(loc.Template, "<?")
	if !ok {
		return Folder{}, false
	}
	placeholder, rest, ok := strings.Cut(rest, "?>")
	root, known := l.roots[placeholder]
	if !ok || !known {
		return Folder{}, false
	}
	segments := strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == '\\' })
	if slices.ContainsFunc(segments, func(s string) bool { return s == "." || s == ".." }) {
		return Folder{}, false
	}
	return Folder{Name: loc.Name, Dir: filepath.Join(append([]string{root}, segments...)...)}, true
}

// folderFor returns the folder a cloud file belongs to.
func folderFor(folders []Folder, name string) (Folder, bool) {
	for _, f := range folders {
		if strings.HasPrefix(name, f.Name+"/") {
			return f, true
		}
	}
	return Folder{}, false
}

// pathFor returns where a cloud file goes on disk, refusing a name that climbs out of its folder.
func pathFor(folder Folder, name string) (string, bool) {
	segments := strings.Split(strings.TrimPrefix(name, folder.Name+"/"), "/")
	if slices.ContainsFunc(
		segments,
		func(s string) bool { return s == "" || s == "." || s == ".." },
	) {
		return "", false
	}
	return filepath.Join(append([]string{folder.Dir}, segments...)...), true
}
