// Package manifest works out which files make up a game's build.
//
// Resolver picks a build, keeps the depots that match the language, bitness and products owned, and
// flattens them into a Build: files with their chunks and offsets, ready to download. RelativePath
// makes GOG's paths safe to use.
//
// Only generation 2 manifests are read. They are undocumented; shapes were captured from live
// answers.
package manifest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/angelospanag/goggles/internal/gog/contentsystem"
)

var (
	// ErrNoBuild is returned when no build matches the options.
	ErrNoBuild = errors.New("manifest: no matching build")
	// ErrUnsupportedGeneration is returned for a generation 1 build.
	ErrUnsupportedGeneration = errors.New("manifest: only generation 2 builds are supported")
)

// Build is a build flattened into exactly what the download engine needs.
type Build struct {
	ID string
	// VersionName is the publisher's version label from the build list, as "gog-3.8.1".
	VersionName string
	Platform    string
	// InstallDirectory is the folder the build expects; on macOS, the application bundle itself.
	InstallDirectory string
	// The game's own Galaxy client, for achievements and cloud saves. ClientID is not the product
	// id.
	ClientID     string
	ClientSecret string
	Files        []File
	// Dependencies are redistributables the build needs (DirectX, VC++ runtimes and such).
	Dependencies []string
}

// Size returns how many bytes the build takes on disk.
func (b Build) Size() int64 { return sum(b.Files, File.Size) }

// DownloadSize returns how many bytes fetching the build transfers.
func (b Build) DownloadSize() int64 { return sum(b.Files, File.DownloadSize) }

// ChunkCount returns how many chunks the build has.
func (b Build) ChunkCount() int {
	n := 0
	for _, f := range b.Files {
		n += len(f.Chunks)
	}
	return n
}

// File is one file of a Build.
type File struct {
	// Path is native and relative: to the install directory, or for a support file to the support
	// directory, as {productId}/{path}.
	Path string
	// ProductID is the product that signs the file's chunks: a DLC's own, not the game's.
	ProductID int64
	// SHA256 is the whole file's hash; some entries have none.
	SHA256 string
	// Flags seen: executable, support, hidden.
	Flags  []string
	Chunks []Chunk
}

// Size returns the file's size.
func (f File) Size() int64 { return sum(f.Chunks, func(c Chunk) int64 { return c.Size }) }

// DownloadSize returns how many bytes fetching the file transfers.
func (f File) DownloadSize() int64 {
	return sum(f.Chunks, func(c Chunk) int64 { return c.CompressedSize })
}

// Executable reports whether the file must be made executable.
func (f File) Executable() bool { return f.hasFlag("executable") }

// Support reports whether the file is for the install script, and so kept outside the install.
func (f File) Support() bool { return f.hasFlag("support") }

func (f File) hasFlag(flag string) bool {
	return slices.ContainsFunc(f.Flags, func(s string) bool { return strings.EqualFold(s, flag) })
}

// Chunk is a slice of a file, at most 10 MiB, fetched by CompressedMD5.
type Chunk struct {
	CompressedMD5  string
	MD5            string
	Size           int64
	CompressedSize int64
	// Offset is where the chunk starts in its file.
	Offset int64
}

// Options select a build and its depots.
type Options struct {
	// OS is "windows" or "osx"; GOG has no "linux" builds.
	OS string
	// Branch is "" for the default, public branch.
	Branch string
	// BuildID pins an exact build; otherwise the newest on Branch is used.
	BuildID string
	// Language is a tag such as "en-US"; "" means "en-US".
	Language string
	// Bitness is "32" or "64"; "" means "64".
	Bitness string
	// Owned are the products the account owns. GOG refuses (403) to sign others, so their depots
	// are skipped, except the base product's. Nil keeps every depot.
	Owned map[int64]bool
}

// Resolver resolves builds through GOG's content system.
type Resolver struct {
	Builds *contentsystem.Client
	CDN    *contentsystem.CDN
}

// Resolve resolves a product's build.
func (r Resolver) Resolve(ctx context.Context, productID int64, opts Options) (Build, error) {
	opts.Language = cmp.Or(opts.Language, "en-US")
	opts.Bitness = cmp.Or(opts.Bitness, "64")

	list, err := r.Builds.Builds(ctx, productID, opts.OS)
	if err != nil {
		return Build{}, err
	}
	// Builds come newest first across every branch, so the first is often a beta.
	i := slices.IndexFunc(list.Items, func(b contentsystem.Build) bool {
		if opts.BuildID != "" {
			return b.BuildID == opts.BuildID
		}
		return b.BranchName() == opts.Branch
	})
	if i < 0 || list.Items[i].Link == "" {
		return Build{}, fmt.Errorf(
			"%w: product %d on %s, branch %q, build %q",
			ErrNoBuild,
			productID,
			opts.OS,
			cmp.Or(opts.Branch, "default"),
			cmp.Or(opts.BuildID, "newest"),
		)
	}
	listed := list.Items[i]
	if listed.Generation != 2 {
		return Build{}, fmt.Errorf(
			"%w: build %s is generation %d",
			ErrUnsupportedGeneration,
			listed.BuildID,
			listed.Generation,
		)
	}

	data, err := r.CDN.MetaAt(ctx, listed.Link)
	if err != nil {
		return Build{}, err
	}
	var blob buildBlob
	if err := json.Unmarshal(data, &blob); err != nil {
		return Build{}, fmt.Errorf("manifest: reading build %s: %w", listed.BuildID, err)
	}
	build := Build{
		ID:               listed.BuildID,
		VersionName:      listed.VersionName,
		Platform:         cmp.Or(blob.Platform, opts.OS),
		InstallDirectory: blob.InstallDirectory,
		ClientID:         blob.ClientID,
		ClientSecret:     blob.ClientSecret,
		Dependencies:     blob.Dependencies,
	}

	seen := map[string]bool{}
	for _, depot := range blob.Depots {
		if depot.Manifest == "" || !depot.wanted(opts, productID) {
			continue
		}
		u, err := contentsystem.MetaURL(depot.Manifest)
		if err != nil {
			return Build{}, err
		}
		data, err := r.CDN.MetaAt(ctx, u)
		if err != nil {
			return Build{}, err
		}
		var contents depotBlob
		if err := json.Unmarshal(data, &contents); err != nil {
			return Build{}, fmt.Errorf("manifest: reading depot %s: %w", depot.Manifest, err)
		}
		owner := productID
		if id, err := strconv.ParseInt(depot.ProductID, 10, 64); err == nil {
			owner = id
		}
		for _, item := range contents.Depot.Items {
			file, ok, err := flatten(item, owner)
			if err != nil {
				return Build{}, err
			}
			// Depots can overlap: the first to claim a path owns it. Windows and macOS ignore case,
			// and so does this.
			key := strings.ToLower(file.Path)
			if file.Support() {
				key = "support:" + key
			}
			if ok && !seen[key] {
				seen[key] = true
				build.Files = append(build.Files, file)
			}
		}
	}
	return build, nil
}

// RelativePath turns a depot path, maybe backslash-separated, into a native relative one. One that
// would leave the install directory is refused.
func RelativePath(p string) (string, error) {
	slashed := strings.TrimLeft(strings.ReplaceAll(p, `\`, "/"), "/")
	if slashed == "" {
		return "", fmt.Errorf("manifest: empty depot path %q", p)
	}
	if slices.Contains(strings.Split(slashed, "/"), "..") {
		return "", fmt.Errorf("manifest: depot path %q leaves the install directory", p)
	}
	local, err := filepath.Localize(path.Clean(slashed))
	if err != nil {
		return "", fmt.Errorf("manifest: depot path %q: %w", p, err)
	}
	return local, nil
}

// flatten turns a depot item into a file, and false for a directory or link.
func flatten(item depotItem, productID int64) (File, bool, error) {
	if !strings.EqualFold(item.Type, "DepotFile") || item.Path == "" {
		return File{}, false, nil
	}
	rel, err := RelativePath(item.Path)
	if err != nil {
		return File{}, false, err
	}
	file := File{Path: rel, ProductID: productID, SHA256: item.SHA256, Flags: item.Flags}
	// Kept per product, as each product's script sees only its own.
	if file.Support() {
		file.Path = filepath.Join(strconv.FormatInt(productID, 10), rel)
	}
	var offset int64
	for _, c := range item.Chunks {
		if c.CompressedMD5 == "" {
			return File{}, false, fmt.Errorf(
				"manifest: a chunk of %q has no compressedMd5 to fetch it by",
				item.Path,
			)
		}
		file.Chunks = append(file.Chunks, Chunk{
			CompressedMD5:  c.CompressedMD5,
			MD5:            c.MD5,
			Size:           c.Size,
			CompressedSize: c.CompressedSize,
			Offset:         offset,
		})
		offset += c.Size
	}
	return file, true, nil
}

func sum[T any](items []T, size func(T) int64) int64 {
	var n int64
	for _, item := range items {
		n += size(item)
	}
	return n
}
