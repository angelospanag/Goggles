package install

import (
	"slices"
	"strings"

	"github.com/angelospanag/goggles/internal/gog/contentsystem"
	"github.com/angelospanag/goggles/internal/manifest"
)

// Status is whether an installed build is the newest on its branch.
type Status struct {
	Installed string
	// Latest is the newest build on the installed branch, nil if none can be installed.
	Latest    *contentsystem.Build
	Available bool
}

// CheckUpdate compares the installed build with the newest on its branch, which only GOG's list
// tells. A build missing from the list is compared with the default branch.
func CheckUpdate(list contentsystem.BuildList, installed string) Status {
	items := slices.DeleteFunc(slices.Clone(list.Items), func(b contentsystem.Build) bool {
		return b.Generation != 2 || b.BuildID == ""
	})
	at := slices.IndexFunc(
		items,
		func(b contentsystem.Build) bool { return b.BuildID == installed },
	)
	branch := ""
	if at >= 0 {
		branch = items[at].BranchName()
	}
	latestAt := slices.IndexFunc(
		items,
		func(b contentsystem.Build) bool { return b.BranchName() == branch },
	)
	s := Status{Installed: installed}
	if latestAt >= 0 {
		s.Latest = &items[latestAt]
		// Newest first: a latest listed before the installed build is newer.
		s.Available = s.Latest.BuildID != installed && (at < 0 || latestAt < at)
	}
	return s
}

// Diff is what changes between two builds, file by file. The engine already keeps matching chunks;
// what it needs this for is the files to delete.
type Diff struct {
	Added     []manifest.File
	Changed   []manifest.File
	Unchanged int
	// Removed are paths, relative to the install directory, that only the old build has.
	Removed []string
}

// DownloadSize returns the bytes of every added or changed file: an upper bound.
func (d Diff) DownloadSize() int64 {
	var n int64
	for _, f := range slices.Concat(d.Added, d.Changed) {
		n += f.DownloadSize()
	}
	return n
}

// Compare compares two builds, ignoring the case of paths. Support files are left out, since they
// live outside the install.
func Compare(installed, next manifest.Build) Diff {
	old := map[string]manifest.File{}
	for _, f := range installed.Files {
		if !f.Support() {
			old[strings.ToLower(f.Path)] = f
		}
	}
	var d Diff
	for _, f := range next.Files {
		if f.Support() {
			continue
		}
		key := strings.ToLower(f.Path)
		previous, ok := old[key]
		delete(old, key)
		switch {
		case !ok:
			d.Added = append(d.Added, f)
		case sameContent(previous, f):
			d.Unchanged++
		default:
			d.Changed = append(d.Changed, f)
		}
	}
	for _, f := range old {
		d.Removed = append(d.Removed, f.Path)
	}
	slices.SortFunc(
		d.Removed,
		func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) },
	)
	return d
}

// sameContent compares whole-file hashes when both builds have them, otherwise the chunks'.
func sameContent(a, b manifest.File) bool {
	if a.SHA256 != "" && b.SHA256 != "" {
		return strings.EqualFold(a.SHA256, b.SHA256)
	}
	return a.Size() == b.Size() &&
		slices.EqualFunc(
			a.Chunks,
			b.Chunks,
			func(x, y manifest.Chunk) bool { return x.MD5 == y.MD5 },
		)
}
