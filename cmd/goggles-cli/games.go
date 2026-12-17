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
		s.Close()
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
	defer s.Close()

	if s.Unfinished.Has(in.ProductID, in.Path) {
		return fmt.Errorf("the install in %s never finished; goggles-cli download %d completes it",
			in.Path, in.ProductID)
	}
	t, err := launch.ResolveInstall(in.Path, in.ProductID)
	if err != nil {
		return err
	}
	_, statErr := os.Stat(t.Executable)
	fmt.Fprintf(a.stdout, "Task         %s\n", t.Name)
	fmt.Fprintf(a.stdout, "Executable   %s\n", t.Executable)
	fmt.Fprintf(a.stdout, "Working dir  %s\n", t.WorkingDir)
	fmt.Fprintf(a.stdout, "Arguments    %s\n", t.Arguments)
	fmt.Fprintf(a.stdout, "Bundle       %s\n", cmp.Or(t.Bundle, "-"))
	fmt.Fprintf(a.stdout, "Exists       %t\n", statErr == nil)
	if *dryRun {
		return nil
	}
	if _, err := launch.Start(t, nil, ""); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, "Launched.")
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
	defer s.Close()

	if !*yes {
		fmt.Fprintf(a.stdout, "Would delete %s (%s).\nRun again with -yes to remove it.\n",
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
		fmt.Fprintln(a.stdout, "Nothing to remove.")
		return nil
	}
	fmt.Fprintf(a.stdout, "Removed %s, freeing %s.\n", r.Path, size(s, r.BytesFreed))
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
	defer s.Close()

	scripts, err := setup.LoadScripts(in.Path, in.ProductID)
	if err != nil {
		return err
	}
	if len(scripts) == 0 {
		fmt.Fprintln(a.stdout, "No install script: nothing to set up.")
		return nil
	}
	if *dryRun {
		for _, script := range scripts {
			fmt.Fprintf(a.stdout, "goggame-%d.script\n", script.ProductID)
			for _, e := range script.Entries {
				step := "-"
				if e.Install != nil {
					step = e.Install.String()
				}
				fmt.Fprintf(a.stdout, "  %-32s %s\n", e.Name, step)
				if e.Uninstall != nil {
					fmt.Fprintf(a.stdout, "  %-32s uninstall: %s\n", "", e.Uninstall)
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
		fmt.Fprintln(a.stdout, "Already set up in this environment (-force runs it again).")
		return nil
	}
	fmt.Fprintf(a.stdout, "%d step(s) applied, %d problem(s).\n", r.Applied, len(r.Problems))
	for _, p := range r.Problems {
		fmt.Fprintf(a.stdout, "  %s\n", p)
	}
	if len(r.Problems) > 0 {
		return errSetupProblems
	}
	return nil
}
