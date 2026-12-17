// Package remoteconfig is a client of remote-config.gog.com, which says where each game keeps its
// cloud saves.
//
// It is public and undocumented (captured 2026-12-05). Settings are per platform: a game can have
// cloud saves on Windows and none on macOS.
package remoteconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/angelospanag/goggles/internal/gog"
)

// componentVersion is the version gogdl asks for; the answer's shape may depend on it.
const componentVersion = "2.0.45"

// Client is a client of remote-config.gog.com.
type Client struct {
	http *http.Client
}

// New returns a client that sends its requests through c.
func New(c *http.Client) *Client { return &Client{http: c} }

// CloudSaves are a game's cloud-save settings on one platform.
type CloudSaves struct {
	// Enabled is set per platform: The Coma 2 has cloud saves on Windows and not on macOS.
	Enabled   bool
	Locations []Location
	// Quota is how many bytes the game may store, 0 if GOG says nothing.
	Quota int64
}

// Location is one save folder.
type Location struct {
	// Name prefixes every file name in cloud storage ("saves/…").
	Name string
	// Template is a path such as <?APPLICATION_SUPPORT?>/unity.Funselektor Labs Inc..Absolute Drift/GOG_cloud.
	Template string
}

type rawPlatform struct {
	CloudStorage struct {
		Enabled   bool `json:"enabled"`
		Locations []struct {
			Name     string `json:"name"`
			Location string `json:"location"`
		} `json:"locations"`
	} `json:"cloudStorage"`
}

// CloudSaves returns a client's cloud-save settings on os, disabled if GOG has none for it.
func (c *Client) CloudSaves(ctx context.Context, clientID, os string) (CloudSaves, error) {
	if clientID == "" {
		return CloudSaves{}, errors.New("remoteconfig: no client id")
	}
	var raw struct {
		Content struct {
			MacOS   *rawPlatform `json:"MacOS"`
			Windows *rawPlatform `json:"Windows"`
			// Linux has not been seen; it is named after the others.
			Linux        *rawPlatform `json:"Linux"`
			CloudStorage struct {
				Quota int64 `json:"quota"`
			} `json:"cloudStorage"`
		} `json:"content"`
	}
	u := fmt.Sprintf(
		"%s/components/galaxy_client/clients/%s?component_version=%s",
		gog.RemoteConfigHost,
		url.PathEscape(clientID),
		componentVersion,
	)
	data, err := gog.GetJSON(ctx, c.http, u)
	if err != nil {
		return CloudSaves{}, err
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return CloudSaves{}, fmt.Errorf("remoteconfig: reading client %s: %w", clientID, err)
	}
	platform := raw.Content.Windows
	switch os {
	case "osx":
		platform = raw.Content.MacOS
	case "linux":
		platform = raw.Content.Linux
	}
	saves := CloudSaves{Quota: raw.Content.CloudStorage.Quota}
	if platform == nil {
		return saves, nil
	}
	saves.Enabled = platform.CloudStorage.Enabled
	for _, l := range platform.CloudStorage.Locations {
		if l.Name != "" && l.Location != "" {
			saves.Locations = append(saves.Locations, Location{Name: l.Name, Template: l.Location})
		}
	}
	return saves, nil
}
