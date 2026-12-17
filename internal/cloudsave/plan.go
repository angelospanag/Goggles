package cloudsave

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/atomicfile"
	"github.com/angelospanag/goggles/internal/gog/cloudstorage"
)

// localFile is a save on disk, named as cloud storage names it (saves/SaveGame.dat).
type localFile struct {
	Name     string
	Path     string
	Size     int64
	Modified time.Time
}

// action is which way a file goes.
type action int

const (
	upload action = iota + 1
	download
	// conflict: both sides changed since the last sync, or there is no last sync to tell by.
	conflict
)

type step struct {
	Name   string
	Action action
}

// plan decides which way each file goes, by comparing both sides with the last sync's record.
// Nothing is deleted: a file missing on one side is copied back from the other.
func plan(local []localFile, cloud []cloudstorage.File, record map[string]synced) []step {
	mine := map[string]localFile{}
	for _, f := range local {
		mine[f.Name] = f
	}
	theirs := map[string]cloudstorage.File{}
	for _, f := range cloud {
		theirs[f.Name] = f
	}
	names := slices.Sorted(maps.Keys(mine))
	for name := range theirs {
		if _, ok := mine[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	var steps []step
	for _, name := range names {
		l, onDisk := mine[name]
		c, inCloud := theirs[name]
		s, recorded := record[name]
		var a action
		switch {
		case onDisk && !inCloud:
			a = upload
		case !onDisk && inCloud:
			a = download
		case !recorded:
			// A first sync, or a lost record. Sync settles the ones whose contents match.
			a = conflict
		default:
			localChanged := l.Size != s.Size || !l.Modified.Equal(s.Modified)
			cloudChanged := c.Hash != s.CloudHash
			switch {
			case localChanged && cloudChanged:
				a = conflict
			case localChanged:
				a = upload
			case cloudChanged:
				a = download
			}
		}
		if a != 0 {
			steps = append(steps, step{name, a})
		}
	}
	return steps
}

// synced is one file as the last sync left it: the cloud's hash, and the local size and time.
//
// The cloud hash covers gzip output, so it cannot be compared with a local file, and the listing's
// last_modified is the upload time. This record is the only way to tell what changed.
type synced struct {
	CloudHash string    `json:"cloudHash"`
	Size      int64     `json:"size"`
	Modified  time.Time `json:"modified"`
}

// recordFormat is bumped when the stored shape changes: an old record is ignored, not misread.
const recordFormat = 3

type record struct {
	path  string
	files map[string]synced
}

type storedRecord struct {
	Version int               `json:"version"`
	Files   map[string]synced `json:"files"`
}

// loadRecord reads the record of a game's saves in one scope; a missing or unreadable one is empty.
func loadRecord(root, userID, clientID, scope string) record {
	r := record{
		path:  filepath.Join(root, userID, clientID+scopeSuffix(scope)+".json"),
		files: map[string]synced{},
	}
	data, err := os.ReadFile(r.path)
	if err != nil {
		return r
	}
	var stored storedRecord
	if err := json.Unmarshal(data, &stored); err == nil && stored.Version == recordFormat &&
		stored.Files != nil {
		r.files = stored.Files
	}
	return r
}

func (r record) save() error {
	data, err := json.MarshalIndent(storedRecord{Version: recordFormat, Files: r.files}, "", "  ")
	if err != nil {
		return fmt.Errorf("cloudsave: %w", err)
	}
	return atomicfile.Write(r.path, data)
}

// scopeSuffix tells scopes apart in a file name, by hash since a scope is a path.
func scopeSuffix(scope string) string {
	if scope == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(scope))
	return "-" + hex.EncodeToString(sum[:])[:12]
}

// scan lists the saves in a folder, skipping links, Finder's .DS_Store and unfinished writes.
func scan(folder Folder) []localFile {
	var files []localFile
	_ = filepath.WalkDir(folder.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || d.Name() == ".DS_Store" ||
			strings.HasSuffix(d.Name(), temporarySuffix) {
			return nil // what cannot be read is not a save to sync
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(folder.Dir, path)
		if err != nil {
			return nil
		}
		files = append(files, localFile{
			Name: folder.Name + "/" + filepath.ToSlash(
				rel,
			),
			Path:     path,
			Size:     info.Size(),
			Modified: info.ModTime().UTC(),
		})
		return nil
	})
	return files
}
