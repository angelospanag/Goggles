package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelospanag/goggles/internal/install"
)

// cli runs the CLI against a data directory and a library of its own, never the real ones.
type cli struct {
	t       *testing.T
	app     *app
	out     *bytes.Buffer
	errs    *bytes.Buffer
	library string
}

func newCLI(t *testing.T) *cli {
	t.Helper()
	out, errs := new(bytes.Buffer), new(bytes.Buffer)
	return &cli{
		t:       t,
		app:     &app{stdin: strings.NewReader(""), stdout: out, stderr: errs, dir: t.TempDir()},
		out:     out,
		errs:    errs,
		library: t.TempDir(),
	}
}

func (c *cli) run(args ...string) int {
	c.t.Helper()
	c.out.Reset()
	c.errs.Reset()
	return c.app.run(context.Background(), args)
}

func (c *cli) write(path, content string) {
	c.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

// installGame puts an install of product 7 in the library, as a finished download leaves it.
func (c *cli) installGame() string {
	dir := filepath.Join(c.library, "Game")
	c.write(filepath.Join(dir, "goggame-7.info"), `{"gameId": "7", "name": "Game", "buildId": "11",
	  "playTasks": [{"isPrimary": true, "name": "Game", "path": "bin/game", "type": "FileTask"}]}`)
	c.write(filepath.Join(dir, "bin", "game"), "#!/bin/sh\n")
	return dir
}

func TestParseReadsFlagsOnEitherSideOfTheArguments(t *testing.T) {
	for _, args := range [][]string{{"7", "-os", "osx"}, {"-os", "osx", "7"}, {"--os=osx", "7"}} {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		platform := fs.String("os", "windows", "")
		pos, err := parse(fs, args, 1)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if len(pos) != 1 || pos[0] != "7" || *platform != "osx" {
			t.Errorf("%q: arguments %q, -os %q", args, pos, *platform)
		}
	}
}

func TestParseCountsTheArguments(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	_, err := parse(fs, []string{"7", "8"}, 1)
	if _, ok := err.(usageError); !ok { // parse returns it unwrapped
		t.Errorf("err = %v, want a usage error", err)
	}
}

func TestExitStatus(t *testing.T) {
	tests := []struct {
		args   []string
		status int
		// stderr is something the error output must say.
		stderr string
	}{
		{nil, 2, "Commands:"},
		{[]string{"help"}, 0, ""},
		{[]string{"nope"}, 2, `unknown command "nope"`},
		{[]string{"builds"}, 2, "usage: goggles-cli builds <productId>"},
		{[]string{"builds", "x"}, 2, `"x" is not a product id`},
		{[]string{"builds", "-nope", "7"}, 2, "flag provided but not defined: -nope"},
		{[]string{"builds", "-h"}, 0, "-os"},
		{[]string{"saves", "7", "-keep", "both"}, 2, "-keep takes local or cloud"},
	}
	for _, tt := range tests {
		c := newCLI(t)
		if got := c.run(tt.args...); got != tt.status {
			t.Errorf("%q exited %d, want %d; stderr:\n%s", tt.args, got, tt.status, c.errs)
		}
		if !strings.Contains(c.errs.String(), tt.stderr) {
			t.Errorf("%q: stderr does not say %q:\n%s", tt.args, tt.stderr, c.errs)
		}
	}
}

func TestHelpListsEveryCommand(t *testing.T) {
	c := newCLI(t)
	c.run("help")
	for _, cmd := range commands {
		if !strings.Contains(c.out.String(), "\t"+cmd.name+" ") {
			t.Errorf("help leaves out %s", cmd.name)
		}
	}
}

func TestOutlineShowsTheShapeInOrder(t *testing.T) {
	var b strings.Builder
	err := outline(&b, []byte(`{"version": 2, "zeta": null, "depots": [
	  {"manifest": "abc", "size": 10, "languages": ["*"]},
	  {"manifest": "def", "size": 20, "languages": []}
	], "nested": {"deeper": {"deepest": true}}, "empty": []}`), 2)
	if err != nil {
		t.Fatal(err)
	}
	want := `$  {5 keys}
  version  number  2
  zeta  null
  depots  [2]
    [0]  {3 keys}
      …
    … 1 more
  nested  {1 keys}
    deeper  {1 keys}
      …
  empty  [0]
`
	if b.String() != want {
		t.Errorf("outline:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestOutlineShortensLongValues(t *testing.T) {
	var b strings.Builder
	if err := outline(&b, []byte(`"`+strings.Repeat("x", 100)+`"`), 4); err != nil {
		t.Fatal(err)
	}
	if want := `$  string  "` + strings.Repeat("x", 59) + "…\"\n"; b.String() != want {
		t.Errorf("outline = %q, want %q", b.String(), want)
	}
}

func TestOutlineRefusesBrokenJSON(t *testing.T) {
	if err := outline(io.Discard, []byte(`{"a": `), 4); err == nil {
		t.Error("outline accepted a truncated document")
	}
}

func TestPlayDryRunResolvesWithoutStarting(t *testing.T) {
	c := newCLI(t)
	dir := c.installGame()
	if got := c.run("play", "7", "-library", c.library, "-dry-run"); got != 0 {
		t.Fatalf("play exited %d:\n%s", got, c.errs)
	}
	for _, want := range []string{
		"Executable   " + filepath.Join(dir, "bin", "game"),
		"Working dir  " + filepath.Join(dir, "bin"),
		"Exists       true",
	} {
		if !strings.Contains(c.out.String(), want) {
			t.Errorf("play does not say %q:\n%s", want, c.out)
		}
	}
	if strings.Contains(c.out.String(), "Launched") {
		t.Error("a dry run launched the game")
	}
}

func TestPlayRefusesAnUnfinishedInstall(t *testing.T) {
	c := newCLI(t)
	dir := c.installGame()
	if err := install.NewUnfinished(filepath.Join(c.app.dir, "unfinished-installs.json")).
		Mark(7, dir); err != nil {
		t.Fatal(err)
	}
	if got := c.run("play", "7", "-library", c.library, "-dry-run"); got != 1 {
		t.Fatalf("play exited %d, want 1", got)
	}
	if !strings.Contains(c.errs.String(), "never finished") {
		t.Errorf("stderr:\n%s", c.errs)
	}
}

func TestPlayWithNothingInstalled(t *testing.T) {
	c := newCLI(t)
	if got := c.run("play", "7", "-library", c.library); got != 1 {
		t.Fatalf("play exited %d, want 1", got)
	}
	if !strings.Contains(c.errs.String(), "no install of 7") {
		t.Errorf("stderr:\n%s", c.errs)
	}
}

func TestUninstallDeletesOnlyWhenTold(t *testing.T) {
	c := newCLI(t)
	dir := c.installGame()

	if got := c.run("uninstall", "7", "-library", c.library, "-os", "linux"); got != 0 {
		t.Fatalf("uninstall exited %d:\n%s", got, c.errs)
	}
	if !strings.Contains(c.out.String(), "Would delete "+dir) {
		t.Errorf("the dry run says:\n%s", c.out)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the dry run deleted the game: %v", err)
	}

	if got := c.run("uninstall", "7", "-library", c.library, "-os", "linux", "-yes"); got != 0 {
		t.Fatalf("uninstall -yes exited %d:\n%s", got, c.errs)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the game is still there: %v", err)
	}
}

func TestSetupDryRunListsTheSteps(t *testing.T) {
	c := newCLI(t)
	dir := c.installGame()
	c.write(filepath.Join(dir, "goggame-7.script"), `{"productId": "7", "actions": [
	  {"name": "keys", "install": {"action": "setRegistry", "arguments": {"root": "HKLM",
	    "subkey": "Software\\Game", "valueName": "Path", "valueType": "string", "valueData": "{app}"}},
	   "uninstall": {"action": "delRegistry", "arguments": {"root": "HKLM", "subkey": "Software\\Game"}}}
	]}`)
	if got := c.run("setup", "7", "-library", c.library, "-dry-run"); got != 0 {
		t.Fatalf("setup exited %d:\n%s", got, c.errs)
	}
	for _, want := range []string{"goggame-7.script", "keys", `uninstall: delete registry Software\Game`} {
		if !strings.Contains(c.out.String(), want) {
			t.Errorf("setup -dry-run does not say %q:\n%s", want, c.out)
		}
	}
}

func TestLogoutForgetsTheTokens(t *testing.T) {
	c := newCLI(t)
	tokens := filepath.Join(c.app.dir, "tokens.json")
	c.write(
		tokens,
		`{"accessToken": "a", "refreshToken": "r", "expiresAt": "2026-12-13T10:00:00Z"}`,
	)
	if got := c.run("logout"); got != 0 {
		t.Fatalf("logout exited %d:\n%s", got, c.errs)
	}
	if _, err := os.Stat(tokens); !os.IsNotExist(err) {
		t.Errorf("tokens.json is still there: %v", err)
	}
}

func TestLoginWithNothingPastedSendsNothing(t *testing.T) {
	c := newCLI(t)
	// Opening the browser may fail on a machine without one; only what follows is checked.
	c.app.stdin = strings.NewReader("\n")
	t.Setenv("PATH", "")
	if got := c.run("login"); got != 2 {
		t.Fatalf("login exited %d, want 2:\n%s", got, c.errs)
	}
	if !strings.Contains(c.errs.String(), "nothing pasted") {
		t.Errorf("stderr:\n%s", c.errs)
	}
}
