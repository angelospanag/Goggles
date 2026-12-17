package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/launch"
)

// Installer applies install scripts and records where they have been applied.
//
// Setup runs before Play, not after the download, because a game's bottle can change. It runs again
// when the build, language or environment does.
//
// Registry changes go to the 32-bit view (/reg:32): GOG's interpreter is 32-bit, so games look for
// its HKLM\Software keys in WOW6432Node.
type Installer struct {
	Records *Records
	// SupportRoot holds every game's support files, in a folder per base product.
	SupportRoot string
}

// SupportDir is where a game's support files go, in a subfolder per product id.
func (in *Installer) SupportDir(productID int64) string {
	return filepath.Join(in.SupportRoot, strconv.FormatInt(productID, 10))
}

// Report is what a setup did.
type Report struct {
	// Ran is false when there was nothing to do: no scripts, or already applied.
	Ran     bool
	Applied int
	// Problems lists steps skipped or failed, one line each.
	Problems []string
	// Incomplete means a file or registry step failed, so the next setup runs the script again.
	Incomplete bool
}

// LoadScripts returns the install's scripts, the base product's first.
func LoadScripts(dir string, productID int64) ([]Script, error) {
	files, err := filepath.Glob(filepath.Join(dir, "goggame-*.script"))
	if err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	var scripts []Script
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		s, err := ParseScript(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
		scripts = append(scripts, s)
	}
	slices.SortFunc(scripts, func(a, b Script) int {
		return cmp.Or(
			compareBool(a.ProductID != productID, b.ProductID != productID),
			cmp.Compare(a.ProductID, b.ProductID),
		)
	})
	return scripts, nil
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// Install applies the install's scripts in env, unless this build, language and environment have
// had them. log, if not nil, gets a line per step and the helpers' output. Failed steps are
// reported; the error is for an unreadable script or record.
func (in *Installer) Install(
	ctx context.Context,
	productID int64,
	dir, language string,
	env Environment,
	log io.Writer,
) (Report, error) {
	scripts, err := LoadScripts(dir, productID)
	if err != nil || len(scripts) == 0 {
		return Report{}, err
	}
	var buildID string
	if info, err := install.ReadInfo(dir, productID); err == nil {
		buildID = info.BuildID
	}
	previous, ran := in.Records.Get(productID, env.ID())
	versionChanged := !ran || previous.BuildID == "" || previous.BuildID != buildID
	languageChanged := !ran || previous.Language != language
	if !versionChanged && !languageChanged {
		return Report{}, nil
	}

	doneOnce := map[string]bool{}
	for _, k := range previous.DoneOnce {
		doneOnce[k] = true
	}
	due := func(c Conditions, key string) bool {
		switch {
		case c&OnlyOnce != 0:
			return !doneOnce[key]
		case c&(OnLanguageChange|OnVersionChange) != 0:
			return !ran || c&OnLanguageChange != 0 && languageChanged ||
				c&OnVersionChange != 0 && versionChanged
		}
		return true
	}

	r := in.newRun(productID, dir, language, env, log)
	r.logf(
		"Setting up %d (build %s, %s) in %s\n",
		productID,
		cmp.Or(buildID, "unknown"),
		language,
		env.ID(),
	)
	report := r.apply(ctx, scripts, false, due, doneOnce)

	state := State{Language: language, DoneOnce: slices.Sorted(maps.Keys(doneOnce))}
	if !report.Incomplete {
		state.BuildID = buildID
	}
	if err := in.Records.Put(productID, env.ID(), state); err != nil {
		return report, fmt.Errorf("setup: recording: %w", err)
	}
	return report, ctx.Err()
}

// Uninstall runs the scripts' uninstall steps, if env is not nil, then deletes the support files
// and the record. Call it before deleting the install, which holds the scripts.
func (in *Installer) Uninstall(
	ctx context.Context,
	productID int64,
	dir, language string,
	env Environment,
	log io.Writer,
) (Report, error) {
	var report Report
	if env != nil {
		scripts, err := LoadScripts(dir, productID)
		if err != nil {
			return Report{}, err
		}
		if len(scripts) > 0 {
			r := in.newRun(productID, dir, language, env, log)
			r.logf("Removing %d from %s\n", productID, env.ID())
			report = r.apply(
				ctx,
				scripts,
				true,
				func(Conditions, string) bool { return true },
				map[string]bool{},
			)
		}
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if err := os.RemoveAll(in.SupportDir(productID)); err != nil {
		return report, fmt.Errorf("setup: %w", err)
	}
	return report, in.Records.Forget(productID)
}

// run is one pass over the scripts, in one environment.
type run struct {
	setup     *Installer
	productID int64
	dir       string
	language  string
	env       Environment
	log       io.Writer

	registry     RegistryFile
	registryOnce []string // OnlyOnce registry entries, done when the batch is imported
	report       Report
}

func (in *Installer) newRun(
	productID int64,
	dir, language string,
	env Environment,
	log io.Writer,
) *run {
	return &run{
		setup:     in,
		productID: productID,
		dir:       dir,
		language:  language,
		env:       env,
		log:       cmp.Or[io.Writer](log, io.Discard),
	}
}

func (r *run) apply(
	ctx context.Context,
	scripts []Script,
	uninstall bool,
	due func(Conditions, string) bool,
	doneOnce map[string]bool,
) Report {
	r.report.Ran = true
	for _, script := range scripts {
		support := filepath.Join(
			r.setup.SupportDir(r.productID),
			strconv.FormatInt(script.ProductID, 10),
		)
		paths, err := NewPaths(r.dir, support, script.ProductID, r.env)
		if err != nil {
			r.fail("paths", err)
			continue
		}
		for _, e := range script.Entries {
			step := e.Install
			if uninstall {
				step = e.Uninstall
			}
			if step == nil || !e.AppliesTo(r.language, r.env.Is64Bit()) {
				continue
			}
			if ctx.Err() != nil {
				r.report.Incomplete = true
				return r.report
			}
			key := strconv.FormatInt(script.ProductID, 10) + ":" + e.Name
			if !due(step.Conditions, key) {
				r.logf("  - %s: already done\n", e.Name)
				continue
			}
			if r.step(ctx, e.Name, step.Action, paths) && step.Conditions&OnlyOnce != 0 {
				switch step.Action.(type) {
				case *SetRegistry, *DeleteRegistry:
					r.registryOnce = append(r.registryOnce, key)
				default:
					doneOnce[key] = true
				}
			}
		}
	}
	if r.flushRegistry(ctx) {
		for _, k := range r.registryOnce {
			doneOnce[k] = true
		}
	}
	return r.report
}

// step runs one step and reports whether it was done. Failures are reported, not returned.
func (r *run) step(ctx context.Context, name string, action Action, paths *Paths) bool {
	var err error
	switch a := action.(type) {
	case *SetRegistry:
		data := ""
		if a.Value != nil {
			data = a.Value.Data
			if a.Value.Type == String {
				data = paths.Value(data)
			}
		}
		expanded := *a
		expanded.Subkey = paths.Value(a.Subkey)
		err = r.registry.Set(expanded, data)
	case *DeleteRegistry:
		r.registry.DeleteKey(a.Root, paths.Value(a.Subkey))
	case *SetINI:
		var file string
		if file, err = paths.File(a.File, ""); err == nil {
			err = setINI(file, a.Section, a.Key, paths.Value(a.Value), a.UTF8)
		}
	case *SupportData:
		err = copySupportData(a, paths)
	case *DeleteData:
		err = deleteData(a, paths)
	case *SavePath:
	case *Execute:
		// A helper may read what earlier steps wrote.
		r.flushRegistry(ctx)
		return r.execute(ctx, name, a, paths)
	case *InstallSDB:
		r.flushRegistry(ctx)
		return r.installSDB(ctx, name, a, paths)
	case *Unknown:
		r.problem(name, "unknown action '"+a.Action+"', skipped")
		return false
	}
	if err != nil {
		// Leaves setup incomplete, so the next Play tries again.
		r.fail(name, err)
		return false
	}
	r.report.Applied++
	r.logf("  ✓ %s: %s\n", name, action.describe())
	return true
}

func copySupportData(a *SupportData, paths *Paths) error {
	target, err := paths.File(a.Target, "")
	if err != nil {
		return err
	}
	if a.Source == "" {
		return os.MkdirAll(target, 0o750)
	}
	source, err := paths.File(a.Source, "")
	if err != nil {
		return err
	}
	if !a.Folder {
		return place(target, a.Overwrite, func() ([]byte, error) { return os.ReadFile(source) })
	}
	if info, err := os.Stat(source); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not there to copy", a.Source)
	}
	// Through os.Root, so a link among the support files cannot lead the copy outside them.
	root, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		return place(
			filepath.Join(target, filepath.FromSlash(p)),
			a.Overwrite,
			func() ([]byte, error) {
				return root.ReadFile(p)
			},
		)
	})
	if err != nil {
		return fmt.Errorf("copying %s: %w", a.Source, err)
	}
	return nil
}

// place writes what read returns to target, unless it exists and overwrite is false.
func place(target string, overwrite bool, read func() ([]byte, error)) error {
	if !overwrite && exists(target) {
		return nil
	}
	data, err := read()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

func deleteData(a *DeleteData, paths *Paths) error {
	target, err := paths.File(a.Target, "")
	if err != nil {
		return err
	}
	if !a.Folder {
		if info, err := os.Lstat(target); err == nil && !info.IsDir() {
			return os.Remove(target)
		}
		return nil
	}
	// Never a whole root: the install, the support directory or the user's profile.
	if slices.Contains(paths.roots, target) {
		return fmt.Errorf("refusing to delete %s", target)
	}
	return os.RemoveAll(target)
}

// execute runs a helper. A failure is reported but not retried: under Wine, firewall.cmd and
// directplay.cmd always fail, harmlessly.
func (r *run) execute(ctx context.Context, name string, a *Execute, paths *Paths) bool {
	executable, err := findExecutable(a.Executable, paths)
	if err != nil {
		r.problem(name, err.Error())
		return false
	}
	dir := filepath.Dir(executable)
	if a.WorkingDir != "" {
		if dir, err = paths.File(a.WorkingDir, paths.Install); err != nil {
			r.problem(name, err.Error())
			return false
		}
	}
	args := launch.SplitCommandLine(paths.Value(a.Arguments))
	c := Command{Executable: executable, Args: args, Dir: dir, Elevated: a.RunAsAdmin}
	if ext := strings.ToLower(filepath.Ext(executable)); ext == ".cmd" || ext == ".bat" {
		c.Executable, c.Args = "cmd", append([]string{"/c", r.env.WindowsPath(executable)}, args...)
	}
	r.logf("  > %s: %s\n", name, a.Executable)
	return r.helper(ctx, name, filepath.Base(executable), c)
}

func (r *run) installSDB(ctx context.Context, name string, a *InstallSDB, paths *Paths) bool {
	if !r.env.CompatibilityDatabases() {
		r.logf("  - %s: compatibility database skipped; Wine has none\n", name)
		return false
	}
	file, err := paths.File(a.File, "")
	if err != nil {
		r.problem(name, err.Error())
		return false
	}
	return r.helper(
		ctx,
		name,
		"sdbinst",
		Command{
			Executable: "sdbinst",
			Args:       []string{"-q", file},
			Dir:        paths.Install,
			Elevated:   true,
		},
	)
}

func (r *run) helper(ctx context.Context, name, program string, c Command) bool {
	code, err := r.env.Run(ctx, c, r.log)
	switch {
	case err != nil:
		r.problem(name, err.Error())
		return false
	case code != 0:
		r.problem(name, program+" exited with "+strconv.Itoa(code))
		return false
	}
	r.report.Applied++
	r.logf("  ✓ %s\n", name)
	return true
}

// findExecutable finds a helper: a bare name is a support file, or failing that the game's.
func findExecutable(template string, paths *Paths) (string, error) {
	path, err := paths.File(template, paths.Support)
	if err == nil && !exists(path) && !strings.ContainsAny(template, "{%") {
		path, err = paths.File(template, paths.Install)
	}
	if err != nil {
		return "", err
	}
	if !exists(path) {
		return "", fmt.Errorf("%s is not in the install or its support files", template)
	}
	return path, nil
}

// flushRegistry imports the registry changes so far, and reports whether that worked.
func (r *run) flushRegistry(ctx context.Context) bool {
	if r.registry.Empty() {
		return true
	}
	defer r.registry.Reset()
	err := r.importRegistry(ctx)
	if err != nil {
		r.fail("registry", err)
	}
	return err == nil
}

func (r *run) importRegistry(ctx context.Context) error {
	f, err := os.CreateTemp("", "goggles-setup-"+strconv.FormatInt(r.productID, 10)+"-*.reg")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(r.registry.Bytes())
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	r.logf("  > importing registry changes\n")
	code, err := r.env.Run(ctx, Command{
		Executable: "reg",
		Args:       []string{"import", r.env.WindowsPath(f.Name()), "/reg:32"},
		Dir:        r.dir,
		Elevated:   true,
	}, r.log)
	if err == nil && code != 0 {
		err = fmt.Errorf("reg import exited with %d", code)
	}
	return err
}

// fail reports a step whose failure leaves the setup incomplete.
func (r *run) fail(name string, err error) {
	r.report.Incomplete = true
	r.problem(name, err.Error())
}

// logf writes to the log, which a step never fails over.
func (r *run) logf(format string, args ...any) { _, _ = fmt.Fprintf(r.log, format, args...) }

func (r *run) problem(name, problem string) {
	r.report.Problems = append(r.report.Problems, name+": "+problem)
	r.logf("  ✗ %s: %s\n", name, problem)
}
