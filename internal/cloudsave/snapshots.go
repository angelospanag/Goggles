package cloudsave

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/jsonfile"
)

// ErrNoSnapshot is returned for a snapshot that is not there, or whose contents are gone.
var ErrNoSnapshot = errors.New("cloudsave: no such snapshot")

// Snapshot is a game's local saves as they were at one moment.
type Snapshot struct {
	// ID sorts by time and is unique per game: 20261212-093518-007.
	ID      string    `json:"id"`
	TakenAt time.Time `json:"takenAt"`
	// Reason is why it was taken, in words for the restore list: "Before sync", "After sync", ….
	Reason string         `json:"reason"`
	Files  []SnapshotFile `json:"files"`
}

// Size returns the bytes of the snapshot's files.
func (s Snapshot) Size() int64 {
	var n int64
	for _, f := range s.Files {
		n += f.Size
	}
	return n
}

// SnapshotFile is one file of a Snapshot, named as in cloud storage.
type SnapshotFile struct {
	Name     string
	Size     int64
	SHA256   string
	Modified time.Time
}

// storedSnapshotFile is a SnapshotFile as it is stored: the time in ticks, as in the record.
type storedSnapshotFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	Modified int64  `json:"modifiedUtcTicks"`
}

// MarshalJSON writes the file as it is stored.
func (f SnapshotFile) MarshalJSON() ([]byte, error) {
	stored := storedSnapshotFile{f.Name, f.Size, f.SHA256, ticks(f.Modified)}
	return json.Marshal(stored)
}

// UnmarshalJSON reads the file as it is stored.
func (f *SnapshotFile) UnmarshalJSON(data []byte) error {
	var v storedSnapshotFile
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*f = SnapshotFile{v.Name, v.Size, v.SHA256, fromTicks(v.Modified)}
	return nil
}

// Snapshots keeps copies of a game's local saves, so a bad sync can be undone. One is taken around
// every sync that changes anything, and before a restore.
//
// Contents are stored once each, by SHA-256, and nothing is taken when nothing changed. Saves
// another machine uploaded and this one never downloaded are not covered.
type Snapshots struct {
	// Root holds them under {userId}/snapshots/.
	Root string
}

// Dir returns where a game's snapshots are: per user, Galaxy client and scope.
func (s Snapshots) Dir(userID, clientID, scope string) (string, error) {
	if !digits(userID) || !digits(clientID) {
		return "", fmt.Errorf("cloudsave: not a GOG id: user %q, client %q", userID, clientID)
	}
	return filepath.Join(s.Root, userID, "snapshots", clientID+scopeSuffix(scope)), nil
}

// List returns a game's snapshots, newest first. Unreadable ones are skipped.
func (s Snapshots) List(userID, clientID, scope string) ([]Snapshot, error) {
	dir, err := s.Dir(userID, clientID, scope)
	if err != nil {
		return nil, err
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var out []Snapshot
	for _, p := range paths {
		var snap Snapshot
		if jsonfile.Read(p, &snap) == nil && snap.ID != "" {
			out = append(out, snap)
		}
	}
	slices.SortFunc(out, func(a, b Snapshot) int { return strings.Compare(b.ID, a.ID) })
	return out, nil
}

// Take copies what is in folders and prunes to the newest keep. It returns false when there was
// nothing to keep, or nothing new, and then returns the latest snapshot.
func (s Snapshots) Take(
	userID, clientID, scope string,
	folders []Folder,
	reason string,
	keep int,
) (Snapshot, bool, error) {
	dir, err := s.Dir(userID, clientID, scope)
	if err != nil {
		return Snapshot{}, false, err
	}
	objects := filepath.Join(dir, "objects")
	var local []localFile
	for _, f := range folders {
		local = append(local, scan(f)...)
	}
	slices.SortFunc(local, func(a, b localFile) int { return strings.Compare(a.Name, b.Name) })

	var files []SnapshotFile
	for _, l := range local {
		data, err := os.ReadFile(l.Path)
		if err != nil {
			// A file the game holds open is skipped, rather than failing the sync it protects.
			continue
		}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])
		if err := store(filepath.Join(objects, hash), data); err != nil {
			return Snapshot{}, false, err
		}
		files = append(
			files,
			SnapshotFile{Name: l.Name, Size: int64(len(data)), SHA256: hash, Modified: l.Modified},
		)
	}
	if len(files) == 0 {
		return Snapshot{}, false, nil
	}
	existing, _ := s.List(userID, clientID, scope)
	if len(existing) > 0 && sameFiles(existing[0].Files, files) {
		return existing[0], false, nil
	}

	now := time.Now().UTC()
	snap := Snapshot{ID: uniqueID(dir, now), TakenAt: now, Reason: reason, Files: files}
	if err := jsonfile.Write(filepath.Join(dir, snap.ID+".json"), snap); err != nil {
		return Snapshot{}, false, err
	}
	return snap, true, s.Prune(userID, clientID, scope, keep)
}

// Restore puts snapshot id's files back with their own times, after a snapshot of what is there
// now. It deletes nothing, and returns how many files it wrote. The next sync uploads them.
func (s Snapshots) Restore(
	userID, clientID, scope, id string,
	folders []Folder,
	keep int,
) (int, error) {
	list, err := s.List(userID, clientID, scope)
	if err != nil {
		return 0, err
	}
	i := slices.IndexFunc(list, func(snap Snapshot) bool { return snap.ID == id })
	if i < 0 {
		return 0, fmt.Errorf("%w: %s", ErrNoSnapshot, id)
	}
	dir, _ := s.Dir(userID, clientID, scope)

	// Check everything before writing anything, so a missing piece changes nothing.
	type copyOp struct {
		file           SnapshotFile
		source, target string
	}
	var ops []copyOp
	for _, f := range list[i].Files {
		folder, ok := folderFor(folders, f.Name)
		if !ok {
			continue
		}
		target, ok := pathFor(folder, f.Name)
		if !ok {
			return 0, fmt.Errorf("cloudsave: snapshot file %q is not inside its folder", f.Name)
		}
		source := filepath.Join(dir, "objects", f.SHA256)
		if _, err := os.Stat(source); err != nil {
			return 0, fmt.Errorf("%w: its copy of %s is missing", ErrNoSnapshot, f.Name)
		}
		ops = append(ops, copyOp{f, source, target})
	}

	if _, _, err := s.Take(userID, clientID, scope, folders, "Before restore", keep+1); err != nil {
		return 0, err
	}
	for _, op := range ops {
		if err := copyInto(op.source, op.target, op.file.Modified); err != nil {
			return 0, err
		}
	}
	return len(ops), nil
}

// Prune keeps the newest keep snapshots, at least one, and the contents they use.
func (s Snapshots) Prune(userID, clientID, scope string, keep int) error {
	dir, err := s.Dir(userID, clientID, scope)
	if err != nil {
		return err
	}
	list, err := s.List(userID, clientID, scope)
	if err != nil {
		return err
	}
	keep = max(keep, 1)
	used := map[string]bool{}
	for i, snap := range list {
		if i >= keep {
			if err := os.Remove(filepath.Join(dir, snap.ID+".json")); err != nil {
				return err
			}
			continue
		}
		for _, f := range snap.Files {
			used[f.SHA256] = true
		}
	}
	objects, _ := os.ReadDir(filepath.Join(dir, "objects"))
	for _, o := range objects {
		if !used[o.Name()] {
			if err := os.Remove(filepath.Join(dir, "objects", o.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// store writes content-addressed data unless it is there already.
func store(path string, data []byte) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return writeAtomically(path, data, time.Time{})
}

func copyInto(source, target string, modified time.Time) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	return writeAtomically(target, data, modified)
}

// writeAtomically writes beside path and renames into place, with time modified unless it is zero.
func writeAtomically(path string, data []byte, modified time.Time) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	temporary := path + ".goggles-tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	if !modified.IsZero() {
		if err := os.Chtimes(temporary, modified, modified); err != nil {
			return err
		}
	}
	return os.Rename(temporary, path)
}

func sameFiles(a, b []SnapshotFile) bool {
	return slices.EqualFunc(
		a,
		b,
		func(x, y SnapshotFile) bool { return x.Name == y.Name && x.SHA256 == y.SHA256 },
	)
}

// uniqueID is time-ordered, with a counter for two snapshots in the same millisecond.
func uniqueID(dir string, now time.Time) string {
	id := now.Format("20060102-150405.000")
	id = strings.Replace(id, ".", "-", 1)
	candidate := id
	for n := 2; ; n++ {
		if _, err := os.Stat(filepath.Join(dir, candidate+".json")); err != nil {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", id, n)
	}
}

func digits(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}
