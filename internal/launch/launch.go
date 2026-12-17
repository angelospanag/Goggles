// Package launch starts installed games: natively, or a Windows build on macOS and Linux through a
// Runner the user already has (CrossOver or Wine).
//
// Resolve picks the play task and Start runs it. FindRunners lists the runners installed, and
// Preferences remembers each game's. NeedsRosetta says when an Apple Silicon Mac needs it. Goggles
// never installs a runner.
package launch

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/manifest"
)

// ErrNoPlayTask is returned for a build whose info file names nothing to run.
var ErrNoPlayTask = errors.New("launch: the build has no play task to run")

// Target is everything needed to start a game.
type Target struct {
	Name       string
	Executable string
	WorkingDir string
	// Arguments are one Windows command line, as GOG ships them.
	Arguments string
	// Bundle is the macOS application bundle the executable is inside, if any.
	Bundle string
}

// Resolve returns what Play starts: the primary runnable task, or else the first.
func Resolve(info install.Info, dir string) (Target, error) {
	var runnable []install.PlayTask
	for _, t := range info.PlayTasks {
		if t.Runnable() {
			runnable = append(runnable, t)
		}
	}
	if len(runnable) == 0 {
		return Target{}, ErrNoPlayTask
	}
	task := runnable[0]
	if i := slices.IndexFunc(
		runnable,
		func(t install.PlayTask) bool { return t.IsPrimary },
	); i >= 0 {
		task = runnable[i]
	}

	// The info file is a third party's, so its paths are checked like a manifest's.
	rel, err := manifest.RelativePath(task.Path)
	if err != nil {
		return Target{}, err
	}
	executable := filepath.Join(dir, rel)
	workingDir := filepath.Dir(executable)
	if task.WorkingDir != "" {
		rel, err := manifest.RelativePath(task.WorkingDir)
		if err != nil {
			return Target{}, err
		}
		workingDir = filepath.Join(dir, rel)
	}
	name := task.Name
	if name == "" {
		name = cmp.Or(info.Name, "Game")
	}
	return Target{
		Name:       name,
		Executable: executable,
		WorkingDir: workingDir,
		Arguments:  task.Arguments,
		// LaunchServices gives a bundle its dock icon and activation; running the binary does not.
		Bundle: enclosingBundle(dir, executable),
	}, nil
}

// ResolveInstall reads an install's info file and resolves it.
func ResolveInstall(dir string, productID int64) (Target, error) {
	info, err := install.ReadInfo(dir, productID)
	if err != nil {
		return Target{}, err
	}
	return Resolve(info, dir)
}

// Process is a started game. Wait must be called, as it also closes the log.
type Process struct {
	cmd *exec.Cmd
	log *os.File
}

// Pid returns the process id.
func (p *Process) Pid() int { return p.cmd.Process.Pid }

// Wait waits for the process to exit, and ends its log with how it ended.
func (p *Process) Wait() error {
	err := p.cmd.Wait()
	if p.log != nil {
		ending := "finished"
		if p.cmd.ProcessState != nil {
			ending = fmt.Sprintf("exited with code %d", p.cmd.ProcessState.ExitCode())
		}
		_, _ = fmt.Fprintf(p.log, "# %s\n", ending)
		_ = p.log.Close()
	}
	return err // an *exec.ExitError, kept for callers to inspect
}

// Start starts t through runner, or natively when it is nil. logPath, if not "", gets the command
// line, everything the game prints and its exit code.
func Start(t Target, runner Runner, logPath string) (*Process, error) {
	if _, err := os.Stat(t.Executable); err != nil {
		return nil, fmt.Errorf(
			"launch: %q points at %s, which is not there: %w",
			t.Name,
			t.Executable,
			err,
		)
	}

	var cmd *exec.Cmd
	switch {
	case runner != nil:
		if !Available(runner) {
			return nil, fmt.Errorf(
				"launch: %s is not installed at %s any more: %w",
				runner.Name(),
				runner.Executable(),
				fs.ErrNotExist,
			)
		}
		// The runner owns how an .exe starts; it needs no executable bit.
		cmd = runner.Command(t)
	case t.Bundle != "" && runtime.GOOS == "darwin" && logPath == "":
		// Without -n, a running game comes to the front. -W waits until it quits, which saves and
		// play time depend on. open never returns the game's output, so a log needs the binary
		// itself.
		cmd = exec.Command("open", "-W", t.Bundle)
	default:
		if err := ensureExecutable(t.Executable); err != nil {
			return nil, err
		}
		cmd = exec.Command(t.Executable, SplitCommandLine(t.Arguments)...)
		cmd.Dir = t.WorkingDir
	}

	// Unset, the streams are /dev/null; an unread pipe would fill and stall the game.
	var log *os.File
	if logPath != "" {
		var err error
		if log, err = openLog(logPath, cmd); err != nil {
			return nil, err
		}
		cmd.Stdout, cmd.Stderr = log, log
	}
	if err := cmd.Start(); err != nil {
		if log != nil {
			_, _ = fmt.Fprintf(log, "# could not start: %v\n", err)
			_ = log.Close()
		}
		return nil, fmt.Errorf("launch: starting %q: %w", t.Name, err)
	}
	return &Process{cmd: cmd, log: log}, nil
}

func openLog(path string, cmd *exec.Cmd) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	args := make([]string, len(cmd.Args))
	for i, a := range cmd.Args {
		if strings.ContainsAny(a, " \t") {
			a = `"` + a + `"`
		}
		args[i] = a
	}
	_, _ = fmt.Fprintf(
		f,
		"# %s\n# %s\n# in %s\n",
		time.Now().Format("2006-01-02 15:04:05 -07:00"),
		strings.Join(args, " "),
		cmd.Dir,
	)
	return f, nil
}

// ensureExecutable sets the executable bit, for a build that did not flag its own entry point.
func ensureExecutable(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode()&0o100 == 0 {
		return os.Chmod(path, info.Mode()|0o100)
	}
	return nil
}

// enclosingBundle returns the outermost .app between the install directory and the executable.
func enclosingBundle(dir, executable string) string {
	root, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	current, err := filepath.Abs(executable)
	if err != nil {
		return ""
	}
	bundle := ""
	for strings.HasPrefix(current, root) {
		if strings.EqualFold(filepath.Ext(current), ".app") {
			bundle = current
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return bundle
}
