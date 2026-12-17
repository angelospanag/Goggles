package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/install"
	"github.com/angelospanag/goggles/internal/launch"
	"github.com/angelospanag/goggles/internal/session"
	"github.com/angelospanag/goggles/internal/setup"
)

// installed opens a session and finds the install of the product named by args.
func (a *app) installed(
	fs *flag.FlagSet, args []string, root *string,
) (*session.Session, install.Installed, error) {
	pos, err := parse(fs, args, 1)
	if err != nil {
		return nil, install.Installed{}, err
	}
	id, err := productID(pos[0])
	if err != nil {
		return nil, install.Installed{}, err
	}
	s, err := a.open("", download.Options{})
	if err != nil {
		return nil, install.Installed{}, err
	}
	lib := libraryRoot(s, *root)
	in, ok := lib.Find(id)
	if !ok {
		return nil, install.Installed{}, fmt.Errorf("no install of %d under %s", id, lib.Root)
	}
	return s, in, nil
}

// play launches an installed game natively; -dry-run only shows what would start.
func (a *app) play(_ context.Context, fs *flag.FlagSet, args []string) error {
	root := libraryFlag(fs)
	dryRun := fs.Bool("dry-run", false, "resolve the play task without starting it")
	s, in, err := a.installed(fs, args, root)
	if err != nil {
		return err
	}
	if s.Unfinished.Has(in.ProductID, in.Path) {
		return fmt.Errorf("the install in %s never finished; goggles-cli download %d completes it",
			in.Path, in.ProductID)
	}
	t, err := launch.ResolveInstall(in.Path, in.ProductID)
	if err != nil {
		return err
	}
	_, statErr := os.Stat(t.Executable)
	a.printf("Task         %s\n", t.Name)
	a.printf("Executable   %s\n", t.Executable)
	a.printf("Working dir  %s\n", t.WorkingDir)
	a.printf("Arguments    %s\n", t.Arguments)
	a.printf("Bundle       %s\n", cmp.Or(t.Bundle, "-"))
	a.printf("Exists       %t\n", statErr == nil)
	if *dryRun {
		return nil
	}
	if _, err := launch.Start(t, nil, ""); err != nil {
		return err
	}
	a.println("Launched.")
	return nil
}

func (a *app) uninstall(ctx context.Context, fs *flag.FlagSet, args []string) error {
	root, platform := libraryFlag(fs), osFlag(fs)
	language := fs.String(
		"lang",
		"en-US",
		"the `language` the game was installed in, for its script",
	)
	yes := fs.Bool("yes", false, "really delete it")
	s, in, err := a.installed(fs, args, root)
	if err != nil {
		return err
	}
	if !*yes {
		a.printf("Would delete %s (%s).\nRun again with -yes to remove it.\n",
			in.Path, size(s, install.Size(in.Path)))
		return nil
	}
	// The script's uninstall steps read the install, so they go first.
	env := setup.For(*platform, runner(s, in.ProductID))
	if _, err := s.Setup.Uninstall(
		ctx,
		in.ProductID,
		in.Path,
		*language,
		env,
		a.stdout,
	); err != nil {
		return err
	}
	r, err := install.Uninstall(libraryRoot(s, *root).Root, in.Path, in.ProductID)
	if err != nil {
		return err
	}
	if !r.Removed {
		a.println("Nothing to remove.")
		return nil
	}
	a.printf("Removed %s, freeing %s.\n", r.Path, size(s, r.BytesFreed))
	return nil
}

// errSetupProblems is a setup that ran with problems; they have been printed.
var errSetupProblems = errors.New("setup finished with problems")

// setup applies a Windows build's install scripts, as the desktop app does before Play.
func (a *app) setup(ctx context.Context, fs *flag.FlagSet, args []string) error {
	root := libraryFlag(fs)
	language := fs.String("lang", "en-US", "the install's `language`")
	dryRun := fs.Bool("dry-run", false, "list the scripts' steps without running them")
	force := fs.Bool("force", false, "run the scripts even if they have run in this environment")
	s, in, err := a.installed(fs, args, root)
	if err != nil {
		return err
	}
	scripts, err := setup.LoadScripts(in.Path, in.ProductID)
	if err != nil {
		return err
	}
	if len(scripts) == 0 {
		a.println("No install script: nothing to set up.")
		return nil
	}
	if *dryRun {
		for _, script := range scripts {
			a.printf("goggame-%d.script\n", script.ProductID)
			for _, e := range script.Entries {
				step := "-"
				if e.Install != nil {
					step = e.Install.String()
				}
				a.printf("  %-32s %s\n", e.Name, step)
				if e.Uninstall != nil {
					a.printf("  %-32s uninstall: %s\n", "", e.Uninstall)
				}
			}
		}
		return nil
	}

	env := setup.For("windows", runner(s, in.ProductID))
	if env == nil {
		return errors.New("no Windows to set it up in: install CrossOver or Wine")
	}
	if *force {
		if err := s.Setup.Records.Forget(in.ProductID); err != nil {
			return err
		}
	}
	r, err := s.Setup.Install(ctx, in.ProductID, in.Path, *language, env, a.stdout)
	if err != nil {
		return err
	}
	if !r.Ran {
		a.println("Already set up in this environment (-force runs it again).")
		return nil
	}
	a.printf("%d step(s) applied, %d problem(s).\n", r.Applied, len(r.Problems))
	for _, p := range r.Problems {
		a.printf("  %s\n", p)
	}
	if len(r.Problems) > 0 {
		return errSetupProblems
	}
	return nil
}
