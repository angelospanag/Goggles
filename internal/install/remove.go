package install

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// ErrRefused is returned, wrapped, when a removal fails a safety check. Nothing was deleted.
var ErrRefused = errors.New("install: refusing to delete")

// Uninstalled is what Uninstall did.
type Uninstalled struct {
	// Removed is false when there was nothing to remove.
	Removed    bool
	BytesFreed int64
	Path       string
}

// Uninstall deletes the install of productID at dir. It refuses unless dir is strictly inside root,
// is not a link, and holds that product's info file.
func Uninstall(root, dir string, productID int64) (Uninstalled, error) {
	target, err := inside(root, dir)
	if err != nil {
		return Uninstalled{}, err
	}
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return Uninstalled{Path: target}, nil
	}
	if err != nil {
		return Uninstalled{}, err
	}
	// Deleting through a link would remove whatever it points at.
	if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
		return Uninstalled{}, fmt.Errorf(
			"%w %s: it is a link or a file, not a real directory",
			ErrRefused,
			target,
		)
	}
	if !HasInfo(target, productID) {
		return Uninstalled{}, fmt.Errorf(
			"%w %s: it has no goggame-%d.info, so it is not this game's install",
			ErrRefused,
			target,
			productID,
		)
	}
	size := Size(target)
	if err := os.RemoveAll(target); err != nil {
		return Uninstalled{}, err
	}
	return Uninstalled{Removed: true, BytesFreed: size, Path: target}, nil
}

// Size returns the bytes in the files under dir, 0 if it is not there.
func Size(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // what cannot be read is not counted
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// RemoveFiles deletes paths, relative to dir, and the folders that leaves empty, and returns how
// many files it deleted. Paths are GOG's input: each must stay inside dir, and links are not
// followed. A missing file is fine.
func RemoveFiles(dir string, paths []string) (int, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	for _, rel := range paths {
		if !filepath.IsLocal(rel) {
			return 0, fmt.Errorf("%w %s: it is outside %s", ErrRefused, rel, root)
		}
	}
	deleted := 0
	folders := map[string]bool{}
	for _, rel := range paths {
		p := filepath.Join(root, rel)
		if underLink(root, p) {
			continue
		}
		info, err := os.Lstat(p)
		if err != nil || info.IsDir() {
			continue
		}
		if err := os.Remove(p); err != nil {
			return deleted, err
		}
		deleted++
		folders[filepath.Dir(p)] = true
	}

	// Deepest first, stopping short of dir itself, which is never removed here.
	sorted := slices.SortedFunc(
		maps.Keys(folders),
		func(a, b string) int { return len(b) - len(a) },
	)
	for _, folder := range sorted {
		for current := folder; len(current) > len(root); current = filepath.Dir(current) {
			// Remove fails on a folder that is not empty, which is where this stops.
			if os.Remove(current) != nil {
				break
			}
		}
	}
	return deleted, nil
}

// underLink reports whether p, or a folder between it and root, is a link.
func underLink(root, p string) bool {
	for current := p; len(current) > len(root); current = filepath.Dir(current) {
		if info, err := os.Lstat(current); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// inside resolves dir and checks that it is strictly inside root.
func inside(root, dir string) (string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	target, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if target == root {
		return "", fmt.Errorf("%w %s: it is the library root itself", ErrRefused, root)
	}
	if rel, err := filepath.Rel(root, target); err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w %s: it is outside the library root %s", ErrRefused, target, root)
	}
	return target, nil
}
