package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/cloudsave"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/launch"
	"github.com/angelospanag/goggles/internal/session"
)

// errConflicts is a sync that left files changed on both sides alone.
var errConflicts = errors.New(
	"saves changed on both sides; sync again with -keep local or -keep cloud",
)

// saveGame is what a save command needs to know about a game.
type saveGame struct {
	productID int64
	os        string
	client    auth.Client
	locations cloudsave.Locations
}

// saves shows where a game's saves live and what the cloud holds, or runs a sync with -sync.
func (a *app) saves(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir, platform, root := dumpFlag(fs), osFlag(fs), libraryFlag(fs)
	sync := fs.Bool("sync", false, "run a real sync, as the desktop app does around Play")
	keep := fs.String("keep", "", "with -sync, settle conflicts by keeping `side`: local or cloud")
	fetch := fs.Bool(
		"download",
		false,
		"fetch each cloud file into -out and compare it with the local one",
	)
	upload := fs.Bool(
		"upload",
		false,
		"upload the local saves first, unconditionally: this writes to the account",
	)
	out := fs.String("out", "fixtures", "where -download saves the files")
	id, s, err := a.openFor(fs, args, dumpDir)
	if err != nil {
		return err
	}
	defer s.Close()

	var choice cloudsave.Choice
	switch *keep {
	case "":
	case "local":
		choice = cloudsave.KeepLocal
	case "cloud":
		choice = cloudsave.KeepCloud
	default:
		return usageError("-keep takes local or cloud")
	}

	g, err := a.saveGame(ctx, s, id, *platform, *root)
	if err != nil {
		return err
	}
	if *sync {
		return a.syncSaves(ctx, s, g, choice)
	}
	return a.inspectSaves(ctx, s, g, *upload, *fetch, *out)
}

// saveGame reads the game's Galaxy client from its newest public build and maps its save locations.
func (a *app) saveGame(
	ctx context.Context,
	s *session.Session,
	id int64,
	platform, root string,
) (saveGame, error) {
	list, err := s.ContentSystem.Builds(ctx, id, platform)
	if err != nil {
		return saveGame{}, err
	}
	b, ok := pickBuild(list, "", "")
	if !ok || b.Link == "" {
		return saveGame{}, fmt.Errorf("no public build of %d on %s", id, platform)
	}
	data, err := s.CDN.MetaAt(ctx, b.Link)
	if err != nil {
		return saveGame{}, err
	}
	var meta struct {
		ClientID         string `json:"clientId"`
		ClientSecret     string `json:"clientSecret"`
		InstallDirectory string `json:"installDirectory"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return saveGame{}, fmt.Errorf("build metadata: %w", err)
	}
	if meta.ClientID == "" || meta.ClientSecret == "" {
		return saveGame{}, fmt.Errorf("build %s carries no Galaxy client", b.BuildID)
	}
	fmt.Fprintf(
		a.stdout,
		"Product %d, build %s (%s), client %s\n",
		id,
		b.BuildID,
		platform,
		meta.ClientID,
	)

	dir, err := libraryRoot(s, root).Path(id, meta.InstallDirectory)
	if err != nil {
		return saveGame{}, err
	}
	// A Windows build off Windows keeps its saves in the runner the desktop app would use.
	var r launch.Runner
	if platform == "windows" && runtime.GOOS != "windows" {
		r = runner(s, id)
	}
	locations, ok := cloudsave.BuildLocations(platform, dir, r)
	if !ok {
		return saveGame{}, fmt.Errorf(
			"no way to run %s builds here, so no saves: install CrossOver or Wine",
			platform,
		)
	}
	if r != nil {
		fmt.Fprintf(a.stdout, "Saves in %s: %s\n", r.Name(), r.UserProfile())
	}
	fmt.Fprintln(a.stdout)
	return saveGame{
		productID: id,
		os:        platform,
		client:    auth.Client{ID: meta.ClientID, Secret: meta.ClientSecret},
		locations: locations,
	}, nil
}

func (a *app) syncSaves(
	ctx context.Context,
	s *session.Session,
	g saveGame,
	choice cloudsave.Choice,
) error {
	r, err := s.Saves.Sync(ctx, cloudsave.Request{
		ClientID:     g.client.ID,
		ClientSecret: g.client.Secret,
		OS:           g.os,
		Locations:    g.locations,
		Conflicts:    choice,
		Keep:         s.Settings.Load().SnapshotsToKeep,
	})
	if err != nil {
		return err
	}
	if !r.Enabled {
		fmt.Fprintf(a.stdout, "GOG keeps no cloud saves for this game on %s.\n", g.os)
		return nil
	}
	for _, name := range r.Uploaded {
		fmt.Fprintf(a.stdout, "  uploaded   %s\n", name)
	}
	for _, name := range r.Downloaded {
		fmt.Fprintf(a.stdout, "  downloaded %s\n", name)
	}
	for _, name := range r.Conflicts {
		fmt.Fprintf(a.stdout, "  conflict   %s (changed on both sides)\n", name)
	}
	for _, template := range r.Unresolved {
		fmt.Fprintf(a.stdout, "  skipped    %s (no folder for it on this machine)\n", template)
	}
	if r.Before != nil {
		fmt.Fprintf(
			a.stdout,
			"  the local saves before this sync are in snapshot %s\n",
			r.Before.ID,
		)
	}
	if len(r.Uploaded)+len(r.Downloaded)+len(r.Conflicts) == 0 {
		fmt.Fprintln(a.stdout, "  in sync")
	}
	if len(r.Conflicts) > 0 {
		return errConflicts
	}
	return nil
}

// inspectSaves prints where GOG says the saves are and what the cloud holds.
func (a *app) inspectSaves(
	ctx context.Context, s *session.Session, g saveGame, upload, fetch bool, out string,
) error {
	cfg, err := s.RemoteConfig.CloudSaves(ctx, g.client.ID, g.os)
	if err != nil {
		return err
	}
	fmt.Fprintf(
		a.stdout,
		"Cloud saves on %s: %s, quota %s\n",
		g.os,
		says(cfg.Enabled, "on", "off"),
		size(s, cfg.Quota),
	)
	var folders []cloudsave.Folder
	for _, loc := range cfg.Locations {
		f, ok := g.locations.Resolve(loc)
		if !ok {
			fmt.Fprintf(a.stdout, "  %s: %s (no folder for it here)\n", loc.Name, loc.Template)
			continue
		}
		fmt.Fprintf(a.stdout, "  %s: %s\n    %s\n", loc.Name, loc.Template, f.Dir)
		folders = append(folders, f)
	}
	if !cfg.Enabled {
		return nil
	}

	// A token for the game's own client, as the Galaxy service gets one.
	t, err := s.Auth.TokenForClient(ctx, g.client, false)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "\nToken for client %s: user id %s\n", g.client.ID, t.UserID)

	if upload {
		for _, f := range folders {
			if err := a.uploadFolder(ctx, s, g, t, f); err != nil {
				return err
			}
		}
	}

	files, err := s.CloudStorage.List(ctx, t.UserID, g.client.ID, t.AccessToken)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "\n%d file(s) in the cloud:\n", len(files))
	for _, f := range files {
		fmt.Fprintf(a.stdout, "  %s  %d bytes gzipped, hash %s, uploaded %s\n",
			f.Name, f.Bytes, f.Hash, f.Uploaded.Format(time.RFC3339))
	}
	if !fetch {
		fmt.Fprintln(a.stdout, "\nPass -download to fetch them into -out.")
		return nil
	}

	dir := filepath.Join(out, fmt.Sprintf("saves-%d", g.productID))
	for _, f := range files {
		if !filepath.IsLocal(f.Name) {
			fmt.Fprintf(a.stdout, "  skipping %s: it leaves %s\n", f.Name, dir)
			continue
		}
		c, err := s.CloudStorage.Download(ctx, t.UserID, g.client.ID, f.Name, t.AccessToken)
		if err != nil {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(target, c.Data, 0o600); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "  %s: %d bytes inflated, modified %s\n",
			f.Name, len(c.Data), c.LocalLastModified.Format(time.RFC3339Nano))
		if local, ok := localCopy(folders, f.Name); ok {
			mine, err := os.ReadFile(local)
			if err == nil {
				fmt.Fprintf(
					a.stdout,
					"    %s %s\n",
					says(bytes.Equal(mine, c.Data), "matches", "DIFFERS FROM"),
					local,
				)
			}
		}
	}
	fmt.Fprintf(a.stdout, "  -> %s\n", dir)
	return nil
}

// uploadFolder uploads every file in f unconditionally, to probe the storage; it is not a sync.
// Opened as a root, so a link cannot send a file from elsewhere.
func (a *app) uploadFolder(
	ctx context.Context,
	s *session.Session,
	g saveGame,
	t auth.Tokens,
	f cloudsave.Folder,
) error {
	root, err := os.OpenRoot(f.Dir)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(a.stdout, "  %s: %s does not exist\n", f.Name, f.Dir)
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()

	files := root.FS()
	err = fs.WalkDir(files, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == ".DS_Store" {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := fs.ReadFile(files, rel)
		if err != nil {
			return err
		}
		name := path.Join(f.Name, rel)
		hash, err := s.CloudStorage.Upload(
			ctx,
			t.UserID,
			g.client.ID,
			name,
			data,
			info.ModTime(),
			t.AccessToken,
		)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "PUT %s (%d bytes, modified %s): stored as %s\n",
			name, len(data), info.ModTime().UTC().Format(time.RFC3339Nano), hash)
		return nil
	})
	if err != nil {
		return fmt.Errorf("uploading %s: %w", f.Dir, err)
	}
	return nil
}

// localCopy is where a cloud file lives on this machine, by the location name its name starts with.
func localCopy(folders []cloudsave.Folder, name string) (string, bool) {
	location, rest, ok := strings.Cut(name, "/")
	if !ok {
		return "", false
	}
	for _, f := range folders {
		if f.Name == location {
			return filepath.Join(f.Dir, filepath.FromSlash(rest)), true
		}
	}
	return "", false
}
