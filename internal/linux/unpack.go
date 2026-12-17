package linux

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/angelospanag/goggles/internal/download"
)

// gamePrefix is where the game is in an installer; the rest is the installer itself.
const gamePrefix = "data/noarch/"

// unpacked is what came out of an installer.
type unpacked struct {
	// files are relative to the install directory, links included.
	files []string
	bytes int64
}

// entry is a zip entry and where it goes.
type entry struct {
	*zip.File
	// to is native and relative to the install directory.
	to string
}

// openZip opens the zip behind an installer's script.
//
// Its offsets do not count the script. archive/zip allows for that, except in the zip64 form used
// past 4 GB, whose own directory it looks for at the uncorrected offset.
func openZip(r io.ReaderAt, size int64) (*zip.Reader, error) {
	z, err := zip.NewReader(r, size)
	if !errors.Is(err, zip.ErrFormat) {
		return z, err
	}
	start, ok := zip64Start(r, size)
	if !ok {
		return nil, err
	}
	return zip.NewReader(io.NewSectionReader(r, start, size-start), size-start)
}

// zip64Start works out where a zip64 file starts. It ends with a directory record, the record's
// locator and the plain end record, so where the record is and where the locator says differ by
// what comes before the zip.
func zip64Start(r io.ReaderAt, size int64) (int64, bool) {
	const (
		recordLen, locatorLen, endLen = 56, 20, 22
		recordSig, locatorSig, endSig = 0x06064b50, 0x07064b50, 0x06054b50
		tailLen                       = recordLen + locatorLen + endLen
		locatorOffset                 = 8
	)
	if size < tailLen {
		return 0, false
	}
	tail := make([]byte, tailLen)
	if _, err := r.ReadAt(tail, size-tailLen); err != nil && !errors.Is(err, io.EOF) {
		return 0, false
	}
	record, locator, end := tail, tail[recordLen:], tail[recordLen+locatorLen:]
	le := binary.LittleEndian
	if le.Uint32(record) != recordSig || le.Uint32(locator) != locatorSig ||
		le.Uint32(end) != endSig {
		return 0, false
	}
	said := le.Uint64(locator[locatorOffset:])
	at := size - tailLen
	if said >= uint64(at) {
		return 0, false
	}
	return at - int64(said), true
}

// gameEntries returns the game's files, folders and links, refusing an installer with a path that
// would leave the install, or without GOG's start script.
func gameEntries(z *zip.Reader) ([]entry, error) {
	var out []entry
	found := false
	for _, f := range z.File {
		rel, ok := strings.CutPrefix(f.Name, gamePrefix)
		if rel = strings.TrimSuffix(rel, "/"); !ok || rel == "" {
			continue
		}
		to, err := filepath.Localize(rel)
		if err != nil {
			return nil, fmt.Errorf("%w: it has a file named %q", ErrLayout, f.Name)
		}
		found = found || rel == startScript
		out = append(out, entry{f, to})
	}
	if !found {
		return nil, fmt.Errorf("%w: it has no %s", ErrLayout, startScript)
	}
	return out, nil
}

// unpack writes entries into dir. Everything goes through an os.Root, which refuses to follow a
// link out of it, and links come last, so that nothing is written through one.
func unpack(
	ctx context.Context,
	entries []entry,
	dir string,
	progress func(download.Progress),
) (unpacked, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return unpacked{}, fmt.Errorf("linux: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return unpacked{}, fmt.Errorf("linux: %w", err)
	}
	defer func() { _ = root.Close() }()

	w := &watcher{ctx: ctx, report: progress, done: download.Progress{Unpacking: true}}
	for _, e := range entries {
		if e.Mode().IsRegular() {
			w.done.TotalChunks++
			w.done.TotalBytes += int64(e.UncompressedSize64)
		}
	}

	var u unpacked
	var links []entry
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return u, err
		}
		switch mode := e.Mode(); {
		case mode.IsDir():
			err = root.MkdirAll(e.to, 0o750)
		case mode.IsRegular():
			w.done.Path = e.to
			err = writeEntry(root, e, w)
			w.settle()
			u.files = append(u.files, e.to)
		case mode&fs.ModeSymlink != 0:
			links = append(links, e)
		}
		if err != nil {
			return u, fmt.Errorf("linux: unpacking %q: %w", e.to, err)
		}
	}
	for _, e := range links {
		if err := link(root, e); err != nil {
			return u, fmt.Errorf("linux: unpacking %q: %w", e.to, err)
		}
		u.files = append(u.files, e.to)
	}
	u.bytes = w.done.Bytes
	if u.files, err = join(ctx, root, u.files); err != nil {
		return u, fmt.Errorf("linux: joining split files: %w", err)
	}
	return u, nil
}

// splitLists is how the lists of split files start: the game's, and one per DLC.
const splitLists = "support/split_files"

// join puts files that GOG splits for their size back together, and returns files as they then are.
// The installer's own postinst.sh does this, and nothing else.
func join(ctx context.Context, root *os.Root, files []string) ([]string, error) {
	for _, list := range slices.Clone(files) {
		if !strings.HasPrefix(filepath.ToSlash(list), splitLists) {
			continue
		}
		data, err := root.ReadFile(list)
		if err != nil {
			return files, err
		}
		for line := range strings.Lines(string(data)) {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			whole, err := filepath.Localize(path.Clean(line))
			if err != nil {
				return files, fmt.Errorf("%w: it splits %q", ErrLayout, line)
			}
			isPart := func(f string) bool { return strings.HasPrefix(f, whole+".split") }
			parts := slices.DeleteFunc(
				slices.Clone(files),
				func(f string) bool { return !isPart(f) },
			)
			slices.Sort(parts)
			if len(parts) == 0 {
				continue
			}
			if err := joinParts(ctx, root, whole, parts); err != nil {
				return files, err
			}
			files = append(slices.DeleteFunc(files, isPart), whole)
		}
	}
	return files, nil
}

// joinParts appends to the first part, so that a large file needs no room for a second copy.
func joinParts(ctx context.Context, root *os.Root, whole string, parts []string) error {
	out, err := root.OpenFile(parts[0], os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	for _, part := range parts[1:] {
		if err := ctx.Err(); err != nil {
			return errors.Join(err, out.Close())
		}
		if err := appendPart(root, out, part); err != nil {
			return errors.Join(err, out.Close())
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	return root.Rename(parts[0], whole)
}

func appendPart(root *os.Root, out io.Writer, part string) error {
	in, err := root.Open(part)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, in.Close()); err != nil {
		return err
	}
	return root.Remove(part)
}

// writeEntry writes a file, checked against the zip's CRC as it is read.
func writeEntry(root *os.Root, e entry, w *watcher) error {
	if err := makeWay(root, e.to); err != nil {
		return err
	}
	mode := fs.FileMode(0o644) // game files are not secret
	if e.Mode()&0o111 != 0 {
		mode = 0o755
	}
	src, err := e.Open()
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	f, err := root.OpenFile(e.to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.MultiWriter(f, w), src)
	return errors.Join(err, f.Close())
}

// maxLink bounds a link's target, as Linux does.
const maxLink = 4096

// link makes a link, refusing one that points out of the install.
func link(root *os.Root, e entry) error {
	src, err := e.Open()
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	data, err := io.ReadAll(io.LimitReader(src, maxLink))
	if err != nil {
		return err
	}
	target := string(data)
	if path.IsAbs(target) ||
		!filepath.IsLocal(path.Join(path.Dir(filepath.ToSlash(e.to)), target)) {
		return fmt.Errorf("%w: it links to %q, outside the game", ErrLayout, target)
	}
	if err := makeWay(root, e.to); err != nil {
		return err
	}
	return root.Symlink(target, e.to)
}

// makeWay makes way for a new file at name. Replacing rather than rewriting one leaves a running copy
// alone, and does not write through a link an earlier version left there.
func makeWay(root *os.Root, name string) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		return err
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// watcher is written a copy of what is unpacked, to report it and to stop once cancelled.
type watcher struct {
	ctx    context.Context
	report func(download.Progress)
	done   download.Progress
}

// Write implements io.Writer.
func (w *watcher) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	w.done.Bytes += int64(len(b))
	w.tell()
	return len(b), nil
}

func (w *watcher) settle() {
	w.done.Chunks++
	w.tell()
}

func (w *watcher) tell() {
	if w.report != nil {
		w.report(w.done)
	}
}
