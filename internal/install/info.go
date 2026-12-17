// Package install manages what is on disk: where builds go, which games are installed, and removing
// them.
//
// Library lays out the library folder and finds installs by the marker GOG ships in each (Info).
// Uninstall and RemoveFiles delete only what is inside an install. CheckUpdate and Compare say what
// an update changes. Queue and Unfinished are records that outlive a download.
package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Info is the goggame-{productId}.info GOG ships in a build, which says what Play starts.
type Info struct {
	Version    int    `json:"version"`
	GameID     string `json:"gameId"`
	RootGameID string `json:"rootGameId"`
	BuildID    string `json:"buildId"`
	// ClientID is the game's Galaxy client, as in its build manifest.
	ClientID  string     `json:"clientId"`
	Name      string     `json:"name"`
	Language  string     `json:"language"`
	Languages []string   `json:"languages"`
	OSBitness []string   `json:"osBitness"`
	PlayTasks []PlayTask `json:"playTasks"`
	// Platform is "linux" in the info file Goggles writes for an offline installer, and not in
	// GOG's own.
	Platform string `json:"platform,omitempty"`
}

// PlayTask is something the user can start: the game, or an extra such as a settings tool.
type PlayTask struct {
	// Category seen: game, tool, document, launcher.
	Category string `json:"category"`
	// IsPrimary marks the task Play starts; a build normally has one.
	IsPrimary bool   `json:"isPrimary"`
	Name      string `json:"name"`
	// Path is relative to the install directory, and backslash-separated on Windows builds.
	Path string `json:"path"`
	// Type seen: FileTask, URLTask.
	Type string `json:"type"`
	// Arguments are one Windows command line.
	Arguments string `json:"arguments"`
	// WorkingDir is relative, for games that insist on one.
	WorkingDir string `json:"workingDir"`
	// Link is set on URLTask entries such as manuals and support pages.
	Link      string   `json:"link"`
	Languages []string `json:"languages"`
	OSBitness []string `json:"osBitness"`
}

// Runnable reports whether the task starts a program, rather than open a link.
func (t PlayTask) Runnable() bool { return strings.EqualFold(t.Type, "FileTask") && t.Path != "" }

// InfoPath returns where an install's info file is: at its root, or in a bundle's
// Contents/Resources.
func InfoPath(dir string, productID int64) (string, bool) {
	name := "goggame-" + strconv.FormatInt(productID, 10) + ".info"
	for _, p := range []string{filepath.Join(dir, name), filepath.Join(dir, "Contents", "Resources", name)} {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}

// HasInfo reports whether dir holds an install of productID.
func HasInfo(dir string, productID int64) bool {
	_, ok := InfoPath(dir, productID)
	return ok
}

// ReadInfo reads an install's info file.
func ReadInfo(dir string, productID int64) (Info, error) {
	p, ok := InfoPath(dir, productID)
	if !ok {
		return Info{}, fmt.Errorf(
			"install: %s has no goggame-%d.info: %w",
			dir,
			productID,
			os.ErrNotExist,
		)
	}
	return readInfo(p)
}

func readInfo(p string) (Info, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return Info{}, err
	}
	var info Info
	if err := json.Unmarshal(data, &info); err != nil {
		return Info{}, fmt.Errorf("install: reading %s: %w", p, err)
	}
	return info, nil
}
