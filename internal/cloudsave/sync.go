package cloudsave

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/cloudstorage"
	"github.com/angelospanag/goggles/internal/gog/remoteconfig"
)

// Choice settles files that changed on both sides.
type Choice int

const (
	// Ask leaves conflicts alone and reports them, so the user can be asked.
	Ask Choice = iota
	// KeepLocal uploads this machine's copy over the cloud's.
	KeepLocal
	// KeepCloud downloads the cloud's copy over this machine's.
	KeepCloud
)

// Request is one game's sync.
type Request struct {
	// The game's own Galaxy client, from its build manifest; the client id is not the product id.
	ClientID     string
	ClientSecret string
	// OS is the installed build's platform: GOG configures save locations per platform.
	OS        string
	Locations Locations
	Conflicts Choice
	// Keep is how many snapshots of the game to keep; 0 means 10.
	Keep int
}

// Result is what a sync did.
type Result struct {
	// Enabled is false when GOG keeps no cloud saves for the game on this platform.
	Enabled    bool
	Uploaded   []string
	Downloaded []string
	// Conflicts changed on both sides and were left alone; sync again with a Choice.
	Conflicts []string
	// Unresolved are location templates this platform has no folder for; they were not synced.
	Unresolved []string
	// Before is the snapshot from before a sync that downloaded something; restoring it undoes
	// that.
	Before *Snapshot
}

// Syncer syncs games' saves. Callers must not sync one game twice at once.
type Syncer struct {
	Auth         *auth.Service
	RemoteConfig *remoteconfig.Client
	// Storage must use an http.Client that neither signs requests nor decompresses them.
	Storage *cloudstorage.Client
	// Root holds sync records and snapshots.
	Root string
}

// Snapshots returns the snapshots kept under the syncer's root.
func (s *Syncer) Snapshots() Snapshots { return Snapshots{Root: s.Root} }

// Folders returns where a game keeps its saves here, whether or not they exist yet; none when GOG
// names no location for the platform. It needs no token.
func (s *Syncer) Folders(
	ctx context.Context,
	clientID, os string,
	loc Locations,
) ([]Folder, error) {
	settings, err := s.RemoteConfig.CloudSaves(ctx, clientID, os)
	if err != nil {
		return nil, err
	}
	var folders []Folder
	for _, l := range settings.Locations {
		if f, ok := loc.Resolve(l); ok {
			folders = append(folders, f)
		}
	}
	return folders, nil
}

// Restore puts a snapshot's files back; see Snapshots.Restore. userID is the signed-in account's.
func (s *Syncer) Restore(ctx context.Context, r Request, userID, id string) (int, error) {
	folders, err := s.Folders(ctx, r.ClientID, r.OS, r.Locations)
	if err != nil {
		return 0, err
	}
	return s.Snapshots().Restore(userID, r.ClientID, r.Locations.Scope, id, folders, keep(r))
}

// game is what each transfer needs.
type game struct{ user, client, token string }

// Sync syncs one game's saves.
func (s *Syncer) Sync(ctx context.Context, r Request) (result Result, err error) {
	settings, err := s.RemoteConfig.CloudSaves(ctx, r.ClientID, r.OS)
	if err != nil {
		return Result{}, err
	}
	if !settings.Enabled || len(settings.Locations) == 0 {
		return Result{}, nil
	}
	result.Enabled = true
	var folders []Folder
	for _, l := range settings.Locations {
		if f, ok := r.Locations.Resolve(l); ok {
			folders = append(folders, f)
		} else {
			result.Unresolved = append(result.Unresolved, l.Template)
		}
	}

	// A refusal here means the account does not own the game; it never signs the user out.
	tokens, err := s.Auth.TokenForClient(
		ctx,
		auth.Client{ID: r.ClientID, Secret: r.ClientSecret},
		false,
	)
	if err != nil {
		return Result{}, err
	}
	if tokens.UserID == "" {
		return Result{}, fmt.Errorf(
			"cloudsave: the token for client %s carried no user id",
			r.ClientID,
		)
	}
	g := game{tokens.UserID, r.ClientID, tokens.AccessToken}

	listed, err := s.Storage.List(ctx, g.user, g.client, g.token)
	if err != nil {
		return Result{}, err
	}
	// Files under a location this machine cannot resolve are left alone, not put somewhere.
	var cloud []cloudstorage.File
	theirs := map[string]cloudstorage.File{}
	for _, f := range listed {
		if strings.HasSuffix(f.Name, temporarySuffix) {
			continue // uploaded before scan skipped them
		}
		if _, ok := folderFor(folders, f.Name); ok {
			cloud = append(cloud, f)
			theirs[f.Name] = f
		}
	}
	var local []localFile
	mine := map[string]localFile{}
	for _, f := range folders {
		for _, l := range scan(f) {
			local = append(local, l)
			mine[l.Name] = l
		}
	}
	rec := loadRecord(s.Root, g.user, g.client, r.Locations.Scope)
	steps := plan(local, cloud, rec.files)

	snapshots := s.Snapshots()
	var before *Snapshot
	if len(steps) > 0 {
		// Before anything moves, so that a download over a local save can be undone.
		snap, taken, err := snapshots.Take(
			g.user,
			g.client,
			r.Locations.Scope,
			folders,
			"Before sync",
			keep(r),
		)
		if err != nil {
			return Result{}, err
		}
		if taken || snap.ID != "" {
			before = &snap
		}
	}

	defer func() {
		// Record what did transfer even if a later file failed, or the next sync would call it a
		// conflict.
		err = errors.Join(err, rec.save())
	}()
	for _, st := range steps {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		switch st.Action {
		case upload:
			if err := s.upload(ctx, g, mine[st.Name], rec); err != nil {
				return result, err
			}
			result.Uploaded = append(result.Uploaded, st.Name)
		case download:
			content, err := s.Storage.Download(ctx, g.user, g.client, st.Name, g.token)
			if err != nil {
				return result, err
			}
			if err := write(folders, st.Name, theirs[st.Name], content, rec); err != nil {
				return result, err
			}
			result.Downloaded = append(result.Downloaded, st.Name)
		case conflict:
			cloudCopy, err := s.Storage.Download(ctx, g.user, g.client, st.Name, g.token)
			if err != nil {
				return result, err
			}
			l := mine[st.Name]
			localCopy, err := os.ReadFile(l.Path)
			if err != nil {
				return result, err
			}
			switch {
			case bytes.Equal(cloudCopy.Data, localCopy):
				// Most "conflicts" at a first sync are the same save on both sides.
				rec.files[st.Name] = synced{theirs[st.Name].Hash, l.Size, l.Modified}
			case r.Conflicts == KeepLocal:
				if err := s.upload(ctx, g, l, rec); err != nil {
					return result, err
				}
				result.Uploaded = append(result.Uploaded, st.Name)
			case r.Conflicts == KeepCloud:
				if err := write(folders, st.Name, theirs[st.Name], cloudCopy, rec); err != nil {
					return result, err
				}
				result.Downloaded = append(result.Downloaded, st.Name)
			default:
				result.Conflicts = append(result.Conflicts, st.Name)
			}
		}
	}

	// The saves as they now are on both sides.
	if len(result.Uploaded)+len(result.Downloaded) > 0 {
		if _, _, err := snapshots.Take(
			g.user,
			g.client,
			r.Locations.Scope,
			folders,
			"After sync",
			keep(r),
		); err != nil {
			return result, err
		}
	}
	if len(result.Downloaded) > 0 {
		result.Before = before
	}
	return result, nil
}

func (s *Syncer) upload(ctx context.Context, g game, l localFile, rec record) error {
	data, err := os.ReadFile(l.Path)
	if err != nil {
		return err
	}
	hash, err := s.Storage.Upload(ctx, g.user, g.client, l.Name, data, l.Modified, g.token)
	if err != nil {
		return err
	}
	// The scan's size and time, not the bytes read: a write in between then shows as a change next
	// time.
	rec.files[l.Name] = synced{hash, l.Size, l.Modified}
	return nil
}

// write puts a downloaded save in place, with the time its uploader recorded.
func write(
	folders []Folder,
	name string,
	theirs cloudstorage.File,
	content cloudstorage.Content,
	rec record,
) error {
	folder, _ := folderFor(folders, name)
	path, ok := pathFor(folder, name)
	if !ok {
		return fmt.Errorf("cloudsave: cloud save %q does not name a file inside its folder", name)
	}
	modified := content.LocalLastModified
	if modified.IsZero() {
		modified = time.Now()
	}
	if err := writeAtomically(path, content.Data, modified); err != nil {
		return err
	}
	// Read back: file systems round modification times, and the next comparison is with disk.
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	rec.files[name] = synced{theirs.Hash, info.Size(), info.ModTime().UTC()}
	return nil
}

func keep(r Request) int {
	if r.Keep == 0 {
		return 10
	}
	return r.Keep
}
