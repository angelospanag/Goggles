package setup

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// placeholder matches {word} and %word%. Braces holding digits are GUIDs.
var placeholder = regexp.MustCompile(`\{[A-Za-z]+\}|%[A-Za-z]+%`)

// Paths expands a script's placeholders ({app}, {supportDir}, {userdocs}, …), to paths on this
// machine or as Windows sees them.
//
// Scripts are GOG's input: a path may climb, but must end up inside the install, the support
// directory or the user's profile.
type Paths struct {
	// Install is {app}; Support is {supportDir}, also written %SUPPORT%.
	Install, Support string
	native, windows  map[string]string // by lower-cased placeholder
	roots            []string
}

// NewPaths returns the placeholders of productID's script, set up in env.
func NewPaths(install, support string, productID int64, env Environment) (*Paths, error) {
	install, err := filepath.Abs(install)
	if err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	support, err = filepath.Abs(support)
	if err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	profile, err := filepath.Abs(env.UserProfile())
	if err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	p := &Paths{
		Install: install,
		Support: support,
		native: map[string]string{
			"{app}":          install,
			"{supportdir}":   support,
			"%support%":      support,
			"{userdocs}":     filepath.Join(profile, "Documents"),
			"{userappdata}":  filepath.Join(profile, "AppData", "Roaming"),
			"{localappdata}": filepath.Join(profile, "AppData", "Local"),
		},
		windows: map[string]string{"{productid}": strconv.FormatInt(productID, 10)},
		roots:   []string{install, support, profile},
	}
	for k, v := range p.native {
		p.windows[k] = env.WindowsPath(v)
	}
	p.native["{productid}"] = p.windows["{productid}"]
	return p, nil
}

// Value expands template as Windows sees it, leaving unknown placeholders alone.
func (p *Paths) Value(template string) string {
	return placeholder.ReplaceAllStringFunc(template, func(m string) string {
		if v, ok := p.windows[strings.ToLower(m)]; ok {
			return v
		}
		return m
	})
}

// File expands template to a path on this machine. One with no placeholder is taken from
// relativeTo, or refused when that is "". It fails for a path outside the folders allowed.
func (p *Paths) File(template, relativeTo string) (string, error) {
	var unknown string
	expanded := placeholder.ReplaceAllStringFunc(template, func(m string) string {
		if v, ok := p.native[strings.ToLower(m)]; ok {
			return v
		}
		unknown = m
		return m
	})
	if unknown != "" {
		return "", fmt.Errorf("%q uses %s, which Goggles does not know", template, unknown)
	}
	expanded = filepath.FromSlash(strings.ReplaceAll(expanded, `\`, "/"))
	if !filepath.IsAbs(expanded) {
		if relativeTo == "" {
			return "", fmt.Errorf("%q does not say where it is", template)
		}
		expanded = filepath.Join(relativeTo, expanded)
	}
	full := filepath.Clean(expanded)
	if !slices.ContainsFunc(p.roots, func(root string) bool { return within(full, root) }) {
		return "", fmt.Errorf("%q resolves to %s, outside the game's folders", template, full)
	}
	return full, nil
}

// within reports whether path is root or inside it; both are clean and absolute.
func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
