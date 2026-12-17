// Command goggles-cli is the development harness for Goggles, not a product. It does what the
// desktop app cannot: capture raw GOG responses (-dump), outline undocumented blobs, run one step
// on its own, and work headless.
//
// Usage:
//
//	goggles-cli <command> [arguments] [flags]
//
// Run goggles-cli help for the commands. Flags may come before or after the arguments.
//
// Dumps are redacted of credentials but still hold the account's email, id and library: never
// commit them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/dump"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/launch"
	"github.com/angelospanag/goggles/internal/session"
)

// A command is one subcommand. run registers its flags on fs and parses args with parse.
type command struct {
	name     string
	synopsis string
	summary  string
	run      func(a *app, ctx context.Context, fs *flag.FlagSet, args []string) error
}

var commands = []command{
	{"login", "", "Sign in to GOG and store the tokens", (*app).login},
	{"whoami", "", "Show the signed-in account", (*app).whoami},
	{"library", "[-hidden]", "Sync and list the owned library", (*app).library},
	{"logout", "", "Forget the stored tokens", (*app).logout},
	{
		"stats",
		"<productId>",
		"Print achievements and playtime, and the raw gameplay.gog.com answers",
		(*app).stats,
	},
	{
		"details",
		"<productId> [-extra n]",
		"Print a game's account details; -extra fetches one goodie",
		(*app).details,
	},
	{"builds", "<productId> [-os name]", "List a product's content-system builds", (*app).builds},
	{
		"manifest",
		"<productId> [-depots]",
		"Fetch a build's metadata and outline its shape",
		(*app).manifest,
	},
	{
		"securelink",
		"<productId> [-path /]",
		"Fetch the signed CDN endpoints for a product",
		(*app).secureLink,
	},
	{
		"chunk",
		"<productId> <compressedMd5>",
		"Download one depot chunk and verify it",
		(*app).chunk,
	},
	{
		"resolve",
		"<productId>",
		"Resolve a build into the files that would be downloaded",
		(*app).resolve,
	},
	{"download", "<productId>", "Download a build into the library", (*app).download},
	{
		"update",
		"<productId> [-dry-run]",
		"Update an installed game to the newest build on its branch",
		(*app).update,
	},
	{"play", "<productId> [-dry-run]", "Launch an installed game natively", (*app).play},
	{
		"uninstall",
		"<productId> [-yes]",
		"Delete an installed game (a dry run without -yes)",
		(*app).uninstall,
	},
	{
		"setup",
		"<productId> [-dry-run] [-force]",
		"Apply a Windows build's install script",
		(*app).setup,
	},
	{
		"saves",
		"<productId> [-sync] [-download] [-upload]",
		"Where a game's saves live; what the cloud holds",
		(*app).saves,
	},
	{
		"galaxy-service",
		"[-capture dir]",
		"Stand in for Galaxy's local service and log what games ask",
		(*app).galaxyService,
	},
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	a := &app{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}
	code := a.run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

// app is one run of the CLI.
type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	// dir is the data directory; "" is the app's own.
	dir string
	// session is what open built, if the command opened one; run closes it.
	session *session.Session
}

// printf writes to stdout. A harness has nothing to do about output that cannot be written.
func (a *app) printf(format string, args ...any) { _, _ = fmt.Fprintf(a.stdout, format, args...) }

func (a *app) println(args ...any) { _, _ = fmt.Fprintln(a.stdout, args...) }

// errorf writes to stderr.
func (a *app) errorf(format string, args ...any) { _, _ = fmt.Fprintf(a.stderr, format, args...) }

// run runs the command args name and returns the exit status: 1 for a failure, 2 for wrong usage.
func (a *app) run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		a.usage(a.stderr)
		return 2
	}
	name, args := args[0], args[1:]
	switch name {
	case "help", "-h", "-help", "--help":
		a.usage(a.stdout)
		return 0
	}
	i := slices.IndexFunc(commands, func(c command) bool { return c.name == name })
	if i < 0 {
		a.errorf("goggles-cli: unknown command %q\n\n", name)
		a.usage(a.stderr)
		return 2
	}
	c := commands[i]
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.Usage = func() {
		a.errorf("usage: goggles-cli %s %s\n\n%s.\n", c.name, c.synopsis, c.summary)
		hasFlags := false
		fs.VisitAll(func(*flag.Flag) { hasFlags = true })
		if hasFlags {
			a.errorf("\n")
			fs.PrintDefaults()
		}
	}

	err := c.run(a, ctx, fs, args)
	if a.session != nil {
		err = errors.Join(err, a.session.Close())
	}
	var ue usageError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errBadFlags):
		return 2 // the flag package has said why
	case errors.As(err, &ue):
		a.errorf("goggles-cli %s: %s\n\n", c.name, ue)
		fs.Usage()
		return 2
	default:
		a.report(c.name, err)
		return 1
	}
}

func (a *app) report(name string, err error) {
	a.errorf("goggles-cli %s: %v\n", name, err)
	var refused *auth.Error
	if errors.As(err, &refused) && refused.Body != "" {
		a.errorf("%s\n", refused.Body)
	}
	if auth.SignInRequired(err) {
		a.errorf("Sign in with: goggles-cli login\n")
	}
}

func (a *app) usage(w io.Writer) {
	var b strings.Builder
	b.WriteString(`goggles-cli: a development harness for Goggles

Usage:

	goggles-cli <command> [arguments] [flags]

Commands:

`)
	for _, c := range commands {
		fmt.Fprintf(&b, "\t%-15s %s\n", c.name, c.summary)
	}
	b.WriteString(`
Run goggles-cli <command> -h for a command's flags. Flags may follow the arguments.
Most commands take -dump <dir>, which writes every GOG response to dir with credentials
redacted; dumps still hold the account's email, id and library, so never commit them.
`)
	_, _ = io.WriteString(w, b.String())
}

// usageError is a command used wrongly. It exits with status 2 and the command's usage.
type usageError string

func (e usageError) Error() string { return string(e) }

// errBadFlags is a flag the flag package refused; it has already said why.
var errBadFlags = errors.New("bad flags")

// parse is fs.Parse, but also reads flags after the arguments. want is how many arguments to
// expect.
func parse(fs *flag.FlagSet, args []string, want int) ([]string, error) {
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err // compared with errors.Is
			}
			return nil, errBadFlags
		}
		if fs.NArg() == 0 {
			break
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(rest) != want {
		return nil, usageError(fmt.Sprintf("takes %d argument(s), got %d", want, len(rest)))
	}
	return rest, nil
}

// productID reads a product id argument.
func productID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, usageError(fmt.Sprintf("%q is not a product id", s))
	}
	return id, nil
}

// dumpFlag registers -dump.
func dumpFlag(fs *flag.FlagSet) *string {
	return fs.String("dump", "", "write every GOG response to `dir`, credentials redacted")
}

// osFlag registers -os.
func osFlag(fs *flag.FlagSet) *string {
	return fs.String("os", "windows", "the builds' platform: windows, osx or linux")
}

// libraryFlag registers -library.
func libraryFlag(fs *flag.FlagSet) *string {
	return fs.String(
		"library",
		"",
		"where games are installed (default: the desktop app's library folder)",
	)
}

// open builds the command's session, recording responses into dumpDir if set. run closes it.
func (a *app) open(dumpDir string, d download.Options) (*session.Session, error) {
	o := session.Options{Dir: a.dir, Download: d}
	if dumpDir != "" {
		if err := os.MkdirAll(dumpDir, 0o750); err != nil {
			return nil, err
		}
		o.Wrap = func(t http.RoundTripper) http.RoundTripper {
			return &dump.Transport{Dir: dumpDir, Log: a.stderr, Base: t}
		}
	}
	s, err := session.New(o)
	a.session = s
	return s, err
}

// libraryRoot is the -library flag, or the desktop app's library folder.
func libraryRoot(s *session.Session, flagValue string) install.Library {
	if flagValue != "" {
		return install.Library{Root: flagValue}
	}
	return install.Library{Root: s.Settings.Load().Library()}
}

// runner is the one the desktop app would use for a Windows build; nil if none is needed or
// installed.
func runner(s *session.Session, productID int64) launch.Runner {
	if runtime.GOOS == "windows" {
		return nil
	}
	return s.Runners.Choose(productID, launch.FindRunners(s.WinePrefix))
}

// size writes n bytes in the units the desktop app is set to.
func size(s *session.Session, n int64) string { return s.Settings.Load().SizeUnits.Size(n) }

// truncate shortens s to n runes, marking the cut.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// tokensPath is where the session keeps its tokens, for messages.
func tokensPath(s *session.Session) string { return filepath.Join(s.Dir, "tokens.json") }

// openBrowser opens u in the default browser, if there is one to open.
func (a *app) openBrowser(ctx context.Context, u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", u)
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", u)
	}
	// Headless machines land here; the printed URL still works.
	if err := cmd.Run(); err != nil {
		a.errorf("  (could not open a browser: %v)\n", err)
	}
}

// says is how a yes-or-no reads in the output.
func says(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}
