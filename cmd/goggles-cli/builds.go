package main

import (
	"cmp"
	"context"
	"crypto/md5" // GOG names chunks by MD5; this checks, it does not secure
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/contentsystem"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/linux"
	"github.com/angelospanag/goggles/internal/manifest"
	"github.com/angelospanag/goggles/internal/session"
)

// buildFlags pick a build and its depots.
type buildFlags struct {
	os, branch, build, language, bitness *string
}

func addBuildFlags(fs *flag.FlagSet) buildFlags {
	return buildFlags{
		os: osFlag(fs),
		branch: fs.String(
			"branch",
			"",
			"take the newest build on `branch` (default: the public one)",
		),
		build:    fs.String("build", "", "take build `id` (default: the newest on the branch)"),
		language: fs.String("lang", "en-US", "the depots' `language`"),
		bitness:  fs.String("bitness", "64", "32 or 64"),
	}
}

// options returns f's resolver options. GOG refuses to sign DLC the account does not own, so the
// owned products go along.
func (f buildFlags) options(ctx context.Context, s *session.Session) (manifest.Options, error) {
	ids, err := s.Account.OwnedProductIDs(ctx)
	if err != nil {
		return manifest.Options{}, err
	}
	owned := make(map[int64]bool, len(ids))
	for _, id := range ids {
		owned[id] = true
	}
	return manifest.Options{
		OS:       *f.os,
		Branch:   *f.branch,
		BuildID:  *f.build,
		Language: *f.language,
		Bitness:  *f.bitness,
		Owned:    owned,
	}, nil
}

// engineFlags tune the download engine.
func engineFlags(fs *flag.FlagSet) func() download.Options {
	parallel := fs.Int("parallel", 4, "how many chunks to fetch at once")
	verify := fs.Bool("verify", false, "re-check every finished file's SHA-256")
	return func() download.Options { return download.Options{Parallel: *parallel, VerifyFiles: *verify} }
}

func (a *app) builds(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir, platform := dumpFlag(fs), osFlag(fs)
	id, s, err := a.openFor(fs, args, dumpDir)
	if err != nil {
		return err
	}
	list, err := s.ContentSystem.Builds(ctx, id, *platform)
	if err != nil {
		return err
	}
	a.printf(
		"%d of %d builds for %d on %s\n",
		list.Count,
		list.TotalCount,
		id,
		*platform,
	)
	if list.HasPrivateBranches {
		a.println("(this product has private branches)")
	}
	a.println()
	for _, b := range list.Items {
		published := "?"
		if !b.DatePublished.IsZero() {
			published = b.DatePublished.Format(time.DateOnly)
		}
		var tags string
		if len(b.Tags) > 0 {
			tags = " [" + strings.Join(b.Tags, ",") + "]"
		}
		a.printf(
			"%-22s gen%d  %s  %-10s %s%s\n",
			b.BuildID,
			b.Generation,
			published,
			cmp.Or(b.BranchName(), "public"),
			b.VersionName,
			tags,
		)
	}
	return nil
}

// openFor reads the product id argument and opens a session for it.
func (a *app) openFor(
	fs *flag.FlagSet,
	args []string,
	dumpDir *string,
) (int64, *session.Session, error) {
	pos, err := parse(fs, args, 1)
	if err != nil {
		return 0, nil, err
	}
	id, err := productID(pos[0])
	if err != nil {
		return 0, nil, err
	}
	s, err := a.open(*dumpDir, download.Options{})
	if err != nil {
		return 0, nil, err
	}
	return id, s, nil
}

// pickBuild returns build id if given, or else the newest on branch: GOG lists all branches
// together.
func pickBuild(list contentsystem.BuildList, id, branch string) (contentsystem.Build, bool) {
	i := slices.IndexFunc(list.Items, func(b contentsystem.Build) bool {
		if id != "" {
			return b.BuildID == id
		}
		return b.BranchName() == branch
	})
	if i < 0 {
		return contentsystem.Build{}, false
	}
	return list.Items[i], true
}

func (a *app) manifest(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir, f := dumpFlag(fs), addBuildFlags(fs)
	depots := fs.Bool("depots", false, "follow the depot manifests too")
	out := fs.String("out", "fixtures", "where to save the manifests")
	id, s, err := a.openFor(fs, args, dumpDir)
	if err != nil {
		return err
	}
	list, err := s.ContentSystem.Builds(ctx, id, *f.os)
	if err != nil {
		return err
	}
	b, ok := pickBuild(list, *f.build, *f.branch)
	switch {
	case !ok:
		return fmt.Errorf(
			"no matching build for %d on %s; see goggles-cli builds %d",
			id,
			*f.os,
			id,
		)
	case b.Link == "":
		return fmt.Errorf("build %s has no metadata link", b.BuildID)
	}
	a.printf("Build %s (generation %d, branch %s): %s\n  %s\n\n",
		b.BuildID, b.Generation, cmp.Or(b.BranchName(), "default"), b.VersionName, b.Link)

	data, err := s.CDN.MetaAt(ctx, b.Link)
	if err != nil {
		return err
	}
	saved, err := saveJSON(*out, fmt.Sprintf("build-%d-%s-%s.json", id, *f.os, b.BuildID), data)
	if err != nil {
		return err
	}
	a.printf("Build metadata (%d bytes inflated) -> %s\n", len(data), saved)
	if err := outline(a.stdout, data, 4); err != nil {
		return err
	}
	if !*depots {
		a.println("\nPass -depots to follow the depot manifests too.")
		return nil
	}

	var meta struct {
		Depots []struct {
			Manifest string `json:"manifest"`
		} `json:"depots"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return fmt.Errorf("build metadata: %w", err)
	}
	if len(meta.Depots) == 0 {
		a.println("\nNo depots in this build's metadata.")
		return nil
	}
	n := 0
	for _, d := range meta.Depots {
		if d.Manifest == "" {
			continue
		}
		depot, err := s.CDN.Meta(ctx, d.Manifest)
		if err != nil {
			return err
		}
		saved, err := saveJSON(
			*out,
			fmt.Sprintf("depot-%d-%s-%s.json", id, *f.os, d.Manifest),
			depot,
		)
		if err != nil {
			return err
		}
		n++
		a.printf("\nDepot %d (%d bytes inflated) -> %s\n", n, len(depot), saved)
		// The first is enough to read the shape; the rest are saved for later.
		if n == 1 {
			if err := outline(a.stdout, depot, 4); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *app) secureLink(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir := dumpFlag(fs)
	path := fs.String("path", "/", "the content store `path`")
	out := fs.String("out", "fixtures", "where to save the answer")
	id, s, err := a.openFor(fs, args, dumpDir)
	if err != nil {
		return err
	}
	data, err := s.ContentSystem.SecureLinkJSON(ctx, id, *path)
	if err != nil {
		return err
	}
	saved, err := saveJSON(*out, fmt.Sprintf("securelink-%d.json", id), data)
	if err != nil {
		return err
	}
	a.printf("Secure link for %d, path %s -> %s\n\n", id, *path, saved)
	return outline(a.stdout, data, 5)
}

// errMismatch is downloaded data that does not hash to what GOG says it should.
var errMismatch = errors.New("the chunk does not match its compressedMd5")

func (a *app) chunk(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir := dumpFlag(fs)
	pos, err := parse(fs, args, 2)
	if err != nil {
		return err
	}
	id, err := productID(pos[0])
	if err != nil {
		return err
	}
	want := strings.ToLower(pos[1])
	s, err := a.open(*dumpDir, download.Options{})
	if err != nil {
		return err
	}
	link, err := s.ContentSystem.SecureLink(ctx, id)
	if err != nil {
		return err
	}
	endpoints := link.Endpoints()
	if len(endpoints) == 0 {
		return fmt.Errorf("GOG offers no generation 2 endpoint for %d", id)
	}
	e := endpoints[0]
	u, err := e.ChunkURL(want)
	if err != nil {
		return err
	}
	// The signing token is in the path on some CDNs, so only the host is shown.
	host := ""
	if parsed, err := url.Parse(u); err == nil {
		host = parsed.Host
	}
	a.printf("Endpoint %s (priority %d), %s\n\n", e.Name, e.Priority, host)

	resp, err := gog.Get(ctx, &http.Client{}, u, nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	compressed, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading the chunk: %w", err)
	}
	got := md5Hex(compressed)
	a.printf("Downloaded    %d bytes\n", len(compressed))
	a.printf("compressedMd5 %s  %s\n", got, says(got == want, "OK", "MISMATCH"))

	plain, err := contentsystem.Inflate(compressed)
	if err != nil {
		return err
	}
	a.printf("Inflated      %d bytes\n", len(plain))
	a.printf("md5           %s\n", md5Hex(plain))
	if got != want {
		return errMismatch
	}
	return nil
}

func md5Hex(b []byte) string {
	sum := md5.Sum(b) // GOG names chunks by MD5
	return hex.EncodeToString(sum[:])
}

func (a *app) resolve(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir, f := dumpFlag(fs), addBuildFlags(fs)
	id, s, err := a.openFor(fs, args, dumpDir)
	if err != nil {
		return err
	}
	opts, err := f.options(ctx, s)
	if err != nil {
		return err
	}
	b, err := resolveBuild(ctx, s, id, opts)
	if err != nil {
		return err
	}
	a.printf(
		"Build %s, %s, install directory %q\n",
		b.ID,
		b.Platform,
		b.InstallDirectory,
	)
	a.printf("%d files, %d chunks, %s on disk, %s to download\n",
		len(b.Files), b.ChunkCount(), size(s, b.Size()), size(s, b.DownloadSize()))
	if len(b.Dependencies) > 0 {
		a.printf("Dependencies: %s\n", strings.Join(b.Dependencies, ", "))
	}
	a.println()

	files := slices.Clone(b.Files)
	slices.SortFunc(files, func(x, y manifest.File) int { return cmp.Compare(y.Size(), x.Size()) })
	const shown = 15
	for _, file := range files[:min(shown, len(files))] {
		a.printf("%12s  %4d chunks  %s%s\n",
			size(s, file.Size()), len(file.Chunks), file.Path, says(file.Executable(), " *", ""))
	}
	if len(files) > shown {
		a.printf("… and %d more\n", len(files)-shown)
	}
	return nil
}

// resolveBuild resolves a build, or for Linux the offline installer that stands in for one.
func resolveBuild(
	ctx context.Context,
	s *session.Session,
	productID int64,
	opts manifest.Options,
) (manifest.Build, error) {
	if opts.OS == linux.Platform {
		return s.Installers.Resolve(ctx, productID)
	}
	return s.Manifests.Resolve(ctx, productID, opts)
}

func (a *app) download(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir, f, engine, root := dumpFlag(fs), addBuildFlags(fs), engineFlags(fs), libraryFlag(fs)
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	id, err := productID(pos[0])
	if err != nil {
		return err
	}
	opts := engine()
	s, err := a.open(*dumpDir, opts)
	if err != nil {
		return err
	}
	mo, err := f.options(ctx, s)
	if err != nil {
		return err
	}
	b, err := resolveBuild(ctx, s, id, mo)
	if err != nil {
		return err
	}
	dest, err := libraryRoot(s, *root).Path(id, b.InstallDirectory)
	if err != nil {
		return err
	}
	a.printf(
		"Build %s -> %s\n%d files, %s to fetch (%s installed), %d at a time\n\n",
		b.ID,
		dest,
		len(b.Files),
		size(s, b.DownloadSize()),
		size(s, b.Size()),
		cmp.Or(opts.Parallel, 4),
	)

	if b.Platform == linux.Platform {
		report, err := s.Installers.Download(ctx, b, dest, "", a.progress)
		a.println()
		if err != nil {
			return err
		}
		a.printf("Done in %.1fs: %d files unpacked, %s written.\n",
			report.Duration.Seconds(), report.Files, size(s, report.BytesWritten))
		return nil
	}

	// The record the desktop app keeps too: until this completes, the folder is not an install.
	if err := s.Unfinished.Mark(id, dest); err != nil {
		return err
	}
	report, err := s.Downloads.Download(ctx, b, dest, s.Setup.SupportDir(id), a.progress)
	a.println()
	if err != nil {
		return err
	}
	if err := s.Unfinished.Clear(id); err != nil {
		return err
	}
	a.printf("Done in %.1fs: %d chunks downloaded, %d already there, %s written.\n",
		report.Duration.Seconds(), report.Downloaded, report.Skipped, size(s, report.BytesWritten))
	return nil
}

func (a *app) progress(p download.Progress) {
	a.printf("\r%6.1f%%  %d/%d chunks  %-44s",
		100*p.Fraction(), p.Chunks, p.TotalChunks, truncate(filepath.ToSlash(p.Path), 44))
}

// update downloads the newest build on the installed branch over the old one, then deletes what
// only the old one had.
func (a *app) update(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir, f, engine, root := dumpFlag(fs), addBuildFlags(fs), engineFlags(fs), libraryFlag(fs)
	dryRun := fs.Bool("dry-run", false, "only show what would change")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	id, err := productID(pos[0])
	if err != nil {
		return err
	}
	s, err := a.open(*dumpDir, engine())
	if err != nil {
		return err
	}
	lib := libraryRoot(s, *root)
	installed, ok := lib.Find(id)
	if !ok || installed.BuildID == "" {
		return fmt.Errorf(
			"%d is not installed under %s, or its marker names no build",
			id,
			lib.Root,
		)
	}
	if installed.Platform == linux.Platform {
		return fmt.Errorf(
			"this is a Linux version; goggles-cli download %d -os linux updates it",
			id,
		)
	}
	// A macOS build installs as its bundle; anything else is what -os says.
	if strings.HasSuffix(strings.ToLower(installed.Path), ".app") {
		*f.os = "osx"
	}
	list, err := s.ContentSystem.Builds(ctx, id, *f.os)
	if err != nil {
		return err
	}
	status := install.CheckUpdate(list, installed.BuildID)
	a.printf("%s: installed build %s (%s)\n",
		cmp.Or(installed.Name, strconv.FormatInt(id, 10)), installed.BuildID, *f.os)
	switch {
	case status.Latest == nil:
		a.println("GOG lists no build to compare with.")
		return nil
	case !status.Available:
		a.println("Up to date.")
		return nil
	}
	latest := status.Latest
	a.printf("Update: build %s, %s (%s)\n",
		latest.BuildID, latest.VersionName, latest.DatePublished.Format(time.DateOnly))

	opts, err := f.options(ctx, s)
	if err != nil {
		return err
	}
	opts.BuildID = latest.BuildID
	next, err := s.Manifests.Resolve(ctx, id, opts)
	if err != nil {
		return err
	}
	// Needed only to know what to delete; a build GOG no longer lists leaves its files behind.
	opts.BuildID = installed.BuildID
	current, err := s.Manifests.Resolve(ctx, id, opts)
	var diff install.Diff
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		a.printf(
			"  the installed build cannot be resolved (%v); files only it had will stay\n",
			err,
		)
	} else {
		diff = install.Compare(current, next)
		a.printDiff(s, diff)
	}
	if *dryRun {
		return nil
	}

	dest, err := lib.Path(id, next.InstallDirectory)
	if err != nil {
		return err
	}
	if filepath.Clean(dest) != filepath.Clean(installed.Path) {
		return fmt.Errorf(
			"the new build installs to %q, not where the old one is; not updating in place",
			next.InstallDirectory,
		)
	}
	if err := s.Unfinished.Mark(id, installed.Path); err != nil {
		return err
	}
	report, err := s.Downloads.Download(ctx, next, installed.Path, s.Setup.SupportDir(id), nil)
	if err != nil {
		return err
	}
	// Only after a complete download: a failed update must not remove what the old build needs.
	removed, err := install.RemoveFiles(installed.Path, diff.Removed)
	if err != nil {
		return err
	}
	if err := s.Unfinished.Clear(id); err != nil {
		return err
	}
	a.printf("Updated in %.1fs: %d chunks downloaded, %d kept, %d file(s) removed.\n",
		report.Duration.Seconds(), report.Downloaded, report.Skipped, removed)
	return nil
}

func (a *app) printDiff(s *session.Session, d install.Diff) {
	a.printf(
		"  %d changed, %d added, %d removed, %d unchanged: at most %s to download\n",
		len(d.Changed),
		len(d.Added),
		len(d.Removed),
		d.Unchanged,
		size(s, d.DownloadSize()),
	)
	const shown = 10
	for _, f := range d.Changed[:min(shown, len(d.Changed))] {
		a.printf("    changed %s\n", f.Path)
	}
	for _, f := range d.Added[:min(shown, len(d.Added))] {
		a.printf("    added   %s\n", f.Path)
	}
	for _, p := range d.Removed[:min(shown, len(d.Removed))] {
		a.printf("    removed %s\n", p)
	}
}
