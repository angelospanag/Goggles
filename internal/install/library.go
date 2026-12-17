package install

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// Library is where games are installed. A build goes under Root in the directory its manifest
// names:
//
//	~/Games/Goggles/Tyranny/…
//	~/Games/Goggles/absolutedrift.app/…
//
// A game is installed when its goggame-{productId}.info is there. One that never finished has that
// too; see Unfinished.
type Library struct {
	Root string
}

// Installed is a game found on disk.
type Installed struct {
	ProductID int64
	// Path is the build's directory, which play-task paths are relative to.
	Path    string
	Name    string
	BuildID string
	// Platform is "linux" for a game unpacked from a Linux installer, else "".
	Platform string
}

// Path returns where a build goes: the directory its manifest names, or else the product id. The
// name is GOG's input, so one that leaves the root is refused.
func (l Library) Path(productID int64, installDirectory string) (string, error) {
	if installDirectory == "" {
		return filepath.Join(l.Root, strconv.FormatInt(productID, 10)), nil
	}
	if !filepath.IsLocal(installDirectory) {
		return "", fmt.Errorf(
			"install: the build of %d wants to install into %q, outside the library",
			productID,
			installDirectory,
		)
	}
	return filepath.Join(l.Root, installDirectory), nil
}

// Scan returns every install under the root, skipping what it cannot read.
func (l Library) Scan() []Installed {
	entries, err := os.ReadDir(l.Root)
	if err != nil {
		return nil
	}
	var out []Installed
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if game, ok := scanOne(filepath.Join(l.Root, e.Name())); ok {
			out = append(out, game)
		}
	}
	return out
}

// Find returns the install of productID, and false if there is none.
func (l Library) Find(productID int64) (Installed, bool) {
	for _, game := range l.Scan() {
		if game.ProductID == productID {
			return game, true
		}
	}
	return Installed{}, false
}

func scanOne(dir string) (Installed, bool) {
	for _, d := range []string{dir, filepath.Join(dir, "Contents", "Resources")} {
		markers, _ := filepath.Glob(filepath.Join(d, "goggame-*.info"))
		if len(markers) == 0 {
			continue
		}
		info, err := readInfo(markers[0])
		if err != nil {
			return Installed{}, false
		}
		id, err := strconv.ParseInt(info.GameID, 10, 64)
		if err != nil {
			return Installed{}, false
		}
		return Installed{
			ProductID: id,
			Path:      dir,
			Name:      info.Name,
			BuildID:   info.BuildID,
			Platform:  info.Platform,
		}, true
	}
	return Installed{}, false
}
