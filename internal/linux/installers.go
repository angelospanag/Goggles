// Package linux installs games from GOG's offline Linux installers, the only form Linux versions
// come in: the content system has no Linux builds.
//
// An installer is a shell script with a zip behind it. Installers.Resolve describes the current one
// as a manifest.Build, so the rest of Goggles can treat it as any other; Download fetches it,
// unpacks the game out of it without running it, and deletes it. Unlike a build's, an unfinished
// install is never mistaken for a game: the info file that marks one is written last.
package linux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/angelospanag/goggles/internal/atomicfile"
	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/gog/contentsystem"
	"github.com/angelospanag/goggles/internal/gog/products"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/manifest"
)

// Platform is what builds made from a Linux installer carry.
const Platform = "linux"

var (
	// ErrNoInstaller is returned for a product GOG has no Linux installer of, whatever its store
	// page says: films are marked as working everywhere.
	ErrNoInstaller = errors.New("linux: GOG has no Linux installer")
	// ErrReplaced is returned when GOG has put out another installer since a build was resolved.
	ErrReplaced = errors.New("linux: GOG has replaced this installer with a newer one")
	// ErrLayout is returned for an installer that is not laid out as GOG's are.
	ErrLayout = errors.New("linux: the installer is not one Goggles can unpack")
)

const (
	// startScript is GOG's own, at the top of every game: it picks the binary and its libraries.
	startScript = "start.sh"
	// fileList records what the installer put there, for an update to know what it dropped.
	fileList = "goggles-files.json"
	// partialSuffix follows the install directory's name in the installer's.
	partialSuffix = ".installer"
)

// Installers resolves and installs Linux installers.
type Installers struct {
	Products *products.Client
	Engine   *download.Engine
}

// Resolve returns the product's current Linux installer as a build of one file.
func (in *Installers) Resolve(ctx context.Context, productID int64) (manifest.Build, error) {
	p, i, err := in.find(ctx, productID)
	if err != nil {
		return manifest.Build{}, err
	}
	link, err := in.Products.Link(ctx, i.Files[0])
	if err != nil {
		return manifest.Build{}, err
	}
	sum, err := in.Products.Checksum(ctx, link)
	if err != nil {
		return manifest.Build{}, err
	}
	f := manifest.File{Path: filepath.Base(sum.Name), ProductID: productID}
	for _, c := range sum.Chunks {
		size := c.To - c.From + 1
		f.Chunks = append(f.Chunks, manifest.Chunk{
			MD5: c.Hash, Size: size, CompressedSize: size, Offset: c.From,
		})
	}
	return manifest.Build{
		ID:               buildID(i),
		VersionName:      i.Version,
		Platform:         Platform,
		InstallDirectory: directory(p.Title, productID),
		Files:            []manifest.File{f},
	}, nil
}

// CheckUpdate compares the installed build with the current installer.
func (in *Installers) CheckUpdate(
	ctx context.Context,
	productID int64,
	installed string,
) (install.Status, error) {
	_, i, err := in.find(ctx, productID)
	if err != nil {
		return install.Status{}, err
	}
	latest := contentsystem.Build{BuildID: buildID(i), VersionName: i.Version}
	return install.Status{
		Installed: installed,
		Latest:    &latest,
		Available: latest.BuildID != installed,
	}, nil
}

// Download fetches the installer b describes and unpacks it into dir, over what is there. Files the
// user or the game added stay; those only the last version had go. The installer is kept beside dir
// until it is unpacked, so an interrupted download resumes. Linux installers have no support files,
// so the support directory is not used.
func (in *Installers) Download(
	ctx context.Context, b manifest.Build, dir, _ string, progress func(download.Progress),
) (download.Report, error) {
	started := time.Now()
	if len(b.Files) != 1 {
		return download.Report{}, fmt.Errorf("%w: it has %d files", ErrLayout, len(b.Files))
	}
	productID, partial := b.Files[0].ProductID, dir+partialSuffix
	_, err := in.Engine.DownloadFile(
		ctx, b.Files[0], partial,
		func(ctx context.Context) (string, error) { return in.address(ctx, productID, b.ID) },
		progress,
	)
	if err != nil {
		return download.Report{}, err
	}

	u, err := unpackInstaller(ctx, partial, dir, productID, b, progress)
	if err != nil {
		return download.Report{}, err
	}
	if err := os.Remove(partial); err != nil {
		return download.Report{}, fmt.Errorf("linux: %w", err)
	}
	return download.Report{
		Files: len(u.files), Downloaded: len(u.files), BytesWritten: u.bytes,
		Duration: time.Since(started),
	}, nil
}

// address signs the installer's address, as long as it is still the one resolved.
func (in *Installers) address(ctx context.Context, productID int64, id string) (string, error) {
	_, i, err := in.find(ctx, productID)
	if err != nil {
		return "", err
	}
	if buildID(i) != id {
		return "", ErrReplaced
	}
	link, err := in.Products.Link(ctx, i.Files[0])
	return link.URL, err
}

// find returns the product's Linux installer: the English one, or else the first.
func (in *Installers) find(
	ctx context.Context,
	productID int64,
) (products.Product, products.Installer, error) {
	p, err := in.Products.Product(ctx, productID)
	if err != nil {
		return products.Product{}, products.Installer{}, err
	}
	linux := slices.DeleteFunc(
		p.Installers,
		func(i products.Installer) bool { return i.OS != "linux" || len(i.Files) == 0 },
	)
	if len(linux) == 0 {
		return p, products.Installer{}, fmt.Errorf("%w of %d", ErrNoInstaller, productID)
	}
	english := slices.IndexFunc(
		linux,
		func(i products.Installer) bool { return i.Language == "en" },
	)
	i := linux[max(english, 0)]
	if len(i.Files) != 1 {
		return p, i, fmt.Errorf("%w: it comes in %d parts", ErrLayout, len(i.Files))
	}
	return p, i, nil
}

// buildID tells installers of a product apart. GOG numbers them only inside the file, and has
// replaced one without changing its version, hence the size.
func buildID(i products.Installer) string {
	return strings.TrimSpace(i.Version + " " + strconv.FormatInt(i.Files[0].Size, 10))
}

// directory names the folder a game goes in: its title, without what upsets shell scripts and
// LD_LIBRARY_PATH, and marked so it never lands in the Windows build's folder.
func directory(title string, productID int64) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" -_.,+!", r) {
			return r
		}
		return -1
	}, title)
	name = strings.TrimLeft(strings.Join(strings.Fields(name), " "), ". ")
	if name == "" {
		name = strconv.FormatInt(productID, 10)
	}
	return name + " - Linux"
}

// unpackInstaller unpacks the installer at file into dir and marks dir as productID's install.
func unpackInstaller(
	ctx context.Context,
	file, dir string,
	productID int64,
	b manifest.Build,
	progress func(download.Progress),
) (unpacked, error) {
	f, err := os.Open(file)
	if err != nil {
		return unpacked{}, fmt.Errorf("linux: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return unpacked{}, fmt.Errorf("linux: %w", err)
	}
	z, err := openZip(f, info.Size())
	if err != nil {
		return unpacked{}, fmt.Errorf("%w: %w", ErrLayout, err)
	}
	entries, err := gameEntries(z)
	if err != nil {
		return unpacked{}, err
	}

	// From here until the end, dir is not an install.
	marker := filepath.Join(dir, fmt.Sprintf("goggame-%d.info", productID))
	if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return unpacked{}, fmt.Errorf("linux: %w", err)
	}
	u, err := unpack(ctx, entries, dir, progress)
	if err != nil {
		return u, err
	}
	if err := removeDropped(dir, u.files); err != nil {
		return u, err
	}
	return u, writeInfo(marker, dir, productID, b)
}

// removeDropped deletes what the last version's installer put in dir and this one's did not, then
// records this one's files.
func removeDropped(dir string, files []string) error {
	list := filepath.Join(dir, fileList)
	var old []string
	if data, err := os.ReadFile(list); err == nil {
		// A list that cannot be read only means old files stay.
		_ = json.Unmarshal(data, &old)
	}
	current := make(map[string]bool, len(files))
	for _, f := range files {
		current[f] = true
	}
	dropped := slices.DeleteFunc(old, func(f string) bool { return current[f] })
	if _, err := install.RemoveFiles(dir, dropped); err != nil {
		return fmt.Errorf("linux: removing what the new version dropped: %w", err)
	}
	data, err := json.Marshal(files)
	if err != nil {
		return fmt.Errorf("linux: %w", err)
	}
	return atomicfile.Write(list, data)
}

// writeInfo writes the info file GOG ships in its builds, and in only some Linux installers: it
// marks the install, and has Play start GOG's script.
func writeInfo(marker, dir string, productID int64, b manifest.Build) error {
	id := strconv.FormatInt(productID, 10)
	name := strings.TrimSuffix(b.InstallDirectory, " - Linux")
	// The title is the first line of what the installer says about itself.
	if data, err := os.ReadFile(filepath.Join(dir, "gameinfo")); err == nil {
		if line, _, _ := strings.Cut(string(data), "\n"); strings.TrimSpace(line) != "" {
			name = strings.TrimSpace(line)
		}
	}
	data, err := json.MarshalIndent(install.Info{
		Version: 1, GameID: id, RootGameID: id, BuildID: b.ID, Name: name, Platform: Platform,
		PlayTasks: []install.PlayTask{{
			Category: "game", IsPrimary: true, Name: name, Path: startScript, Type: "FileTask",
		}},
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("linux: %w", err)
	}
	return atomicfile.Write(marker, data)
}
