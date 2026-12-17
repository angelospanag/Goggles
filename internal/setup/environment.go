package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/angelospanag/goggles/internal/launch"
)

// Environment is the Windows a script is applied to: a Wine prefix (Wine), or Windows (Native).
type Environment interface {
	// ID identifies the environment across runs: each has its own registry, so its own setup.
	ID() string
	// UserProfile is the Windows user's profile folder, as a path on this machine.
	UserProfile() string
	Is64Bit() bool
	// CompatibilityDatabases reports whether sdbinst means anything here; Wine has none.
	CompatibilityDatabases() bool
	// WindowsPath is the path a Windows program sees for a path on this machine.
	WindowsPath(native string) string
	// Run runs a program, copying its output to out unless nil, and returns its exit code.
	Run(ctx context.Context, c Command, out io.Writer) (int, error)
}

// Command is a program for an Environment to run.
type Command struct {
	// Executable is a path on this machine, or a Windows built-in such as reg or cmd.
	Executable string
	// Args are passed through unchanged; Windows paths among them are already converted.
	Args []string
	// Dir is a path on this machine.
	Dir string
	// Elevated runs it as administrator. Windows only; under Wine everyone is one.
	Elevated bool
}

// For returns the environment a build for os runs in, nil if it needs none or has no runner.
func For(os string, runner launch.Runner) Environment {
	switch {
	case os != "windows":
		return nil
	case runtime.GOOS == "windows":
		return Native{}
	case runner != nil && runner.Prefix() != "":
		return NewWine(runner)
	}
	return nil
}

// Wine is a Wine prefix or CrossOver bottle, driven through the game's runner.
type Wine struct {
	runner launch.Runner
	drives func() []drive
}

type drive struct{ letter, target string }

// NewWine returns the prefix of runner, which must know it.
func NewWine(runner launch.Runner) *Wine {
	prefix := runner.Prefix()
	return &Wine{
		runner: runner,
		drives: sync.OnceValue(func() []drive { return readDrives(prefix) }),
	}
}

// ID implements Environment.
func (w *Wine) ID() string { return w.runner.ID() }

// UserProfile implements Environment.
func (w *Wine) UserProfile() string { return w.runner.UserProfile() }

// Is64Bit implements Environment. A prefix not created yet will be 64-bit, Wine's default.
func (w *Wine) Is64Bit() bool {
	windows := filepath.Join(w.runner.Prefix(), "drive_c", "windows")
	return !exists(windows) || exists(filepath.Join(windows, "syswow64"))
}

// CompatibilityDatabases implements Environment.
func (w *Wine) CompatibilityDatabases() bool { return false }

// WindowsPath implements Environment, through the prefix's most specific drive letter, else Z:.
func (w *Wine) WindowsPath(native string) string {
	full, err := filepath.Abs(native)
	if err != nil {
		full = filepath.Clean(native)
	}
	for _, d := range w.drives() {
		if rel, err := filepath.Rel(d.target, full); err == nil && filepath.IsLocal(rel) {
			if rel == "." {
				rel = ""
			}
			return d.letter + `:\` + strings.ReplaceAll(rel, "/", `\`)
		}
	}
	return "Z:" + strings.ReplaceAll(full, "/", `\`)
}

// Run implements Environment.
func (w *Wine) Run(ctx context.Context, c Command, out io.Writer) (int, error) {
	cmd := w.runner.Command(launch.Target{
		Name:       filepath.Base(c.Executable),
		Executable: c.Executable,
		WorkingDir: c.Dir,
		Arguments:  launch.JoinCommandLine(c.Args),
	})
	return runProcess(ctx, cmd, out)
}

// readDrives returns a prefix's drive letters and their targets, longest target first.
func readDrives(prefix string) []drive {
	dosdevices := filepath.Join(prefix, "dosdevices")
	entries, err := os.ReadDir(dosdevices)
	if err != nil {
		return nil
	}
	var drives []drive
	for _, e := range entries {
		// "c:" is a drive; "d::" is the raw device behind one.
		name := e.Name()
		if len(name) != 2 || name[1] != ':' || !isASCIILetter(name[0]) {
			continue
		}
		link, err := os.Readlink(filepath.Join(dosdevices, name))
		if err != nil {
			continue
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(dosdevices, link)
		}
		drives = append(drives, drive{strings.ToUpper(name[:1]), filepath.Clean(link)})
	}
	slices.SortStableFunc(
		drives,
		func(a, b drive) int { return cmp.Compare(len(b.target), len(a.target)) },
	)
	return drives
}

func isASCIILetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Native is Windows itself, when Goggles runs there. Untested on Windows so far.
type Native struct{}

// ID implements Environment.
func (Native) ID() string { return "windows" }

// UserProfile implements Environment.
func (Native) UserProfile() string {
	home, _ := os.UserHomeDir()
	return home
}

// Is64Bit implements Environment. A 32-bit Goggles learns it from PROCESSOR_ARCHITEW6432.
func (Native) Is64Bit() bool {
	return runtime.GOARCH != "386" || os.Getenv("PROCESSOR_ARCHITEW6432") != ""
}

// CompatibilityDatabases implements Environment.
func (Native) CompatibilityDatabases() bool { return true }

// WindowsPath implements Environment.
func (Native) WindowsPath(native string) string {
	if full, err := filepath.Abs(native); err == nil {
		return full
	}
	return native
}

// Run implements Environment. Elevation goes through PowerShell's Start-Process, as Go has no
// ShellExecuteEx; its output cannot be captured.
func (Native) Run(ctx context.Context, c Command, out io.Writer) (int, error) {
	if !c.Elevated {
		cmd := exec.Command(c.Executable, c.Args...) // run stops it, with its children
		cmd.Dir = c.Dir
		return runProcess(ctx, cmd, out)
	}
	script := "$p = Start-Process -FilePath " + psQuote(c.Executable) +
		" -WorkingDirectory " + psQuote(c.Dir) + " -Verb RunAs -Wait -PassThru"
	if len(c.Args) > 0 {
		script += " -ArgumentList " + psQuote(launch.JoinCommandLine(c.Args))
	}
	script += "; exit $p.ExitCode"
	// Run stops it, with its children.
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Dir = c.Dir
	return runProcess(ctx, cmd, nil)
}

// psQuote quotes s as a PowerShell literal string.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// helperTimeout is how long a setup program may take before it is assumed stuck.
const helperTimeout = 5 * time.Minute

// errTimeout is returned for a program stopped at helperTimeout.
var errTimeout = errors.New("did not finish within 5 minutes")

// runProcess runs cmd, copying its output to out. When ctx ends or the helper times out, everything
// it started is stopped.
func runProcess(ctx context.Context, cmd *exec.Cmd, out io.Writer) (int, error) {
	if out != nil {
		w := &indented{out: out}
		defer w.flush()
		cmd.Stdout, cmd.Stderr = w, w
	}
	newProcessGroup(cmd)
	// Wine leaves wineserver running, which can hold the output pipes open.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return 0, err
	}

	timeout, cancel := context.WithTimeoutCause(ctx, helperTimeout, errTimeout)
	defer cancel()
	var err error
	done := make(chan struct{})
	go func() { err = cmd.Wait(); close(done) }()

	select {
	case <-done:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
			return 0, err
		}
		return cmd.ProcessState.ExitCode(), nil
	case <-timeout.Done():
		killProcessGroup(cmd)
		<-done // killed: its exit status says nothing
		return 0, fmt.Errorf("%s: %w", filepath.Base(cmd.Path), context.Cause(timeout))
	}
}

// indented writes each line indented, for the setup log.
type indented struct {
	out     io.Writer
	partial []byte
}

func (w *indented) Write(p []byte) (int, error) {
	w.partial = append(w.partial, p...)
	for {
		i := slices.Index(w.partial, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := strings.TrimSuffix(string(w.partial[:i]), "\r")
		w.partial = w.partial[i+1:]
		if _, err := fmt.Fprintln(w.out, "    "+line); err != nil {
			return len(p), err
		}
	}
}

func (w *indented) flush() {
	if len(w.partial) > 0 {
		_, _ = fmt.Fprintln(w.out, "    "+string(w.partial))
		w.partial = nil
	}
}
