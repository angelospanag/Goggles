package launch

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Runner runs a Windows build through a compatibility layer.
type Runner interface {
	// ID identifies the runner across restarts: crossover:Games, wine:/opt/homebrew/bin/wine.
	ID() string
	// Name is a short label for settings and errors, as "CrossOver (Games)".
	Name() string
	// Executable is the program that is started: wine, or CrossOver's wrapper around it.
	Executable() string
	// Command builds the command that runs t, without starting it.
	Command(t Target) *exec.Cmd
	// Prefix is the Wine prefix the runner uses (a CrossOver bottle's folder), "" if unknown.
	Prefix() string
	// UserProfile is C:\Users\name inside the prefix, where saves are; "" if unknown.
	UserProfile() string
}

// Available reports whether r is still installed where it was found.
func Available(r Runner) bool {
	info, err := os.Stat(r.Executable())
	return err == nil && info.Mode().IsRegular()
}

// CrossOver runs a game in one of the user's CrossOver bottles.
//
// Not through --cx-app, which despite its help text looks the path up inside the bottle's C: drive
// and fails (CrossOver 26.2).
type CrossOver struct {
	// App is CrossOver.app.
	App    string
	Bottle string
	// BottlePath is the bottle's folder, its Wine prefix; "" when only its name is known.
	BottlePath string
}

// CrossOverApp is where CrossOver installs.
const CrossOverApp = "/Applications/CrossOver.app"

// ID implements Runner.
func (c CrossOver) ID() string { return "crossover:" + c.Bottle }

// Name implements Runner.
func (c CrossOver) Name() string { return "CrossOver (" + c.Bottle + ")" }

// Executable implements Runner.
func (c CrossOver) Executable() string {
	return filepath.Join(c.App, "Contents", "SharedSupport", "CrossOver", "bin", "wine")
}

// Prefix implements Runner.
func (c CrossOver) Prefix() string { return c.BottlePath }

// UserProfile implements Runner. CrossOver's Windows user is always crossover (seen in 26.2).
func (c CrossOver) UserProfile() string { return userProfile(c.BottlePath, "crossover") }

// Command implements Runner.
func (c CrossOver) Command(t Target) *exec.Cmd {
	args := append(
		[]string{"--bottle", c.Bottle, "--workdir", t.WorkingDir, t.Executable},
		SplitCommandLine(t.Arguments)...)
	cmd := exec.Command(c.Executable(), args...)
	cmd.Dir = t.WorkingDir
	return cmd
}

// Wine is a plain Wine build, running games in a prefix of Goggles' own.
type Wine struct {
	Binary string
	// WinePrefix is created by Wine on first use.
	WinePrefix string
}

// ID implements Runner.
func (w Wine) ID() string { return "wine:" + w.Binary }

// Name implements Runner.
func (w Wine) Name() string { return "Wine (" + w.Binary + ")" }

// Executable implements Runner.
func (w Wine) Executable() string { return w.Binary }

// Prefix implements Runner.
func (w Wine) Prefix() string { return w.WinePrefix }

// UserProfile implements Runner. Wine names the Windows user after the one running it.
func (w Wine) UserProfile() string { return userProfile(w.WinePrefix, currentUser()) }

// Command implements Runner.
func (w Wine) Command(t Target) *exec.Cmd {
	cmd := exec.Command(
		w.Binary,
		append([]string{t.Executable}, SplitCommandLine(t.Arguments)...)...)
	cmd.Dir = t.WorkingDir
	// Wine's debug output is costly and usually discarded.
	cmd.Env = append(os.Environ(), "WINEPREFIX="+w.WinePrefix, "WINEDEBUG=-all")
	return cmd
}

// userProfile returns drive_c/users/{user} in prefix: the expected user, unless the prefix has
// exactly one other.
func userProfile(prefix, expected string) string {
	if prefix == "" {
		return ""
	}
	users := filepath.Join(prefix, "drive_c", "users")
	want := filepath.Join(users, expected)
	entries, err := os.ReadDir(users)
	if err != nil {
		return want
	}
	if info, err := os.Stat(want); err == nil && info.IsDir() {
		return want
	}
	var candidates []string
	for _, e := range entries {
		// Public is Windows' shared profile, never the one a game runs as.
		if e.IsDir() && !strings.EqualFold(e.Name(), "Public") {
			candidates = append(candidates, filepath.Join(users, e.Name()))
		}
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	return want
}

func currentUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return os.Getenv("USER")
}

// FindRunners returns the runners installed, CrossOver bottles first; none on Windows. winePrefix
// is plain Wine's prefix.
func FindRunners(winePrefix string) []Runner {
	if runtime.GOOS == "windows" {
		return nil
	}
	home, _ := os.UserHomeDir()
	return findRunners(
		CrossOverApp,
		filepath.Join(home, "Library", "Application Support", "CrossOver", "Bottles"),
		wineCandidates(),
		winePrefix,
	)
}

func findRunners(crossOverApp, bottles string, wines []string, winePrefix string) []Runner {
	var runners []Runner
	if Available(CrossOver{App: crossOverApp}) {
		entries, _ := os.ReadDir(bottles)
		// A bottle is a folder holding cxbottle.conf; anything else there is not one.
		var names []string
		for _, e := range entries {
			if _, err := os.Stat(
				filepath.Join(bottles, e.Name(), "cxbottle.conf"),
			); e.IsDir() &&
				err == nil {
				names = append(names, e.Name())
			}
		}
		slices.SortFunc(
			names,
			func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) },
		)
		for _, name := range names {
			runners = append(
				runners,
				CrossOver{
					App:        crossOverApp,
					Bottle:     name,
					BottlePath: filepath.Join(bottles, name),
				},
			)
		}
	}
	for _, wine := range wines {
		if Available(Wine{Binary: wine}) {
			runners = append(runners, Wine{Binary: wine, WinePrefix: winePrefix})
			break
		}
	}
	return runners
}

// wineCandidates are PATH, then the usual places: an app started from the Dock lacks the shell's
// PATH.
func wineCandidates() []string {
	dirs := append(filepath.SplitList(os.Getenv("PATH")),
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/Applications/Wine Stable.app/Contents/Resources/wine/bin",
		"/Applications/Wine Devel.app/Contents/Resources/wine/bin",
		"/Applications/Wine Staging.app/Contents/Resources/wine/bin",
		"/usr/bin",
	)
	var out []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, filepath.Join(d, "wine"), filepath.Join(d, "wine64"))
	}
	return out
}
