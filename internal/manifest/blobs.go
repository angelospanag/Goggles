package manifest

import (
	"slices"
	"strconv"
	"strings"
)

// buildBlob is a generation 2 build metadata blob, the top of the manifest tree.
type buildBlob struct {
	Version          int        `json:"version"`
	BaseProductID    string     `json:"baseProductId"`
	BuildID          string     `json:"buildId"`
	Platform         string     `json:"platform"`
	InstallDirectory string     `json:"installDirectory"`
	ClientID         string     `json:"clientId"`
	ClientSecret     string     `json:"clientSecret"`
	Depots           []depotRef `json:"depots"`
	Dependencies     []string   `json:"dependencies"`
}

// depotRef points at a depot manifest, with enough to decide whether it is wanted.
type depotRef struct {
	// Manifest is the hash of the depot's blob.
	Manifest  string `json:"manifest"`
	ProductID string `json:"productId"`
	// Languages are tags such as "en-US", or "*" for any.
	Languages []string `json:"languages"`
	// OSBitness is "32" or "64"; none means any.
	OSBitness []string `json:"osBitness"`
}

func (d depotRef) wanted(opts Options, baseProductID int64) bool {
	return d.owned(opts.Owned, baseProductID) && d.speaks(opts.Language) &&
		(len(d.OSBitness) == 0 || slices.Contains(d.OSBitness, opts.Bitness))
}

func (d depotRef) owned(owned map[int64]bool, baseProductID int64) bool {
	if owned == nil {
		return true
	}
	// A depot with no product of its own belongs to the game being installed.
	id, err := strconv.ParseInt(d.ProductID, 10, 64)
	return err != nil || id == baseProductID || owned[id]
}

func (d depotRef) speaks(wanted string) bool {
	if len(d.Languages) == 0 {
		return true
	}
	primary := func(tag string) string { p, _, _ := strings.Cut(tag, "-"); return p }
	return slices.ContainsFunc(d.Languages, func(l string) bool {
		// Depots are tagged "en-US" or plain "en" depending on the title's vintage.
		return l == "*" || strings.EqualFold(l, wanted) ||
			strings.EqualFold(primary(l), primary(wanted))
	})
}

// depotBlob is a depot metadata blob: the files of one depot and how they are chunked.
type depotBlob struct {
	Version int `json:"version"`
	Depot   struct {
		Items []depotItem `json:"items"`
		// SmallFilesContainer is on most depots; its purpose is unconfirmed, and it is not used.
		SmallFilesContainer *depotItem `json:"smallFilesContainer"`
	} `json:"depot"`
}

type depotItem struct {
	// Path is depot-relative, and backslash-separated on Windows depots.
	Path string `json:"path"`
	// Type seen: DepotFile, DepotDirectory, DepotLink.
	Type   string   `json:"type"`
	SHA256 string   `json:"sha256"`
	Flags  []string `json:"flags"`
	Chunks []struct {
		MD5            string `json:"md5"`
		Size           int64  `json:"size"`
		CompressedMD5  string `json:"compressedMd5"`
		CompressedSize int64  `json:"compressedSize"`
	} `json:"chunks"`
}
