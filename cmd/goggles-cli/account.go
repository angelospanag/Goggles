package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/gog"
	"github.com/angelospanag/goggles/internal/gog/account"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/library"
)

func (a *app) login(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir := dumpFlag(fs)
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	s, err := a.open(*dumpDir, download.Options{})
	if err != nil {
		return err
	}
	defer s.Close()

	u := s.Auth.AuthorizationURL()
	fmt.Fprintf(
		a.stdout,
		"Opening GOG sign-in. If nothing happens, visit this URL yourself:\n\n  %s\n\n",
		u,
	)
	openBrowser(ctx, u, a.stderr)
	fmt.Fprint(a.stdout, "After signing in you will land on a blank-looking embed.gog.com page.\n"+
		"Copy the full address from the browser's address bar and paste it here.\n> ")

	line, err := bufio.NewReader(a.stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("reading the address: %w", err)
	}
	// Either the whole redirect address or a bare code, since people paste both.
	code := strings.TrimSpace(line)
	if code == "" {
		return usageError("nothing pasted")
	}
	if strings.Contains(code, "://") {
		var ok bool
		if code, ok = auth.CodeFromRedirect(code); !ok {
			return usageError("that address has no authorization code in it; expected " +
				auth.RedirectURL + "&code=…")
		}
	}

	t, err := s.Auth.ExchangeCode(ctx, code)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "\nSigned in. Token expires %s, stored in %s\n",
		t.ExpiresAt.Local().Format(time.DateTime), tokensPath(s))

	user, err := s.Account.UserData(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(
		a.stdout,
		"Hello, %s (%s): %d games owned.\n",
		user.Username,
		user.Email,
		user.PurchasedItems.Games,
	)
	return nil
}

func (a *app) whoami(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir := dumpFlag(fs)
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	s, err := a.open(*dumpDir, download.Options{})
	if err != nil {
		return err
	}
	defer s.Close()

	user, err := s.Account.UserData(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "Username    %s\n", user.Username)
	fmt.Fprintf(a.stdout, "Email       %s\n", user.Email)
	fmt.Fprintf(a.stdout, "User id     %s\n", user.UserID)
	fmt.Fprintf(a.stdout, "Galaxy id   %s\n", user.GalaxyUserID)
	fmt.Fprintf(a.stdout, "Country     %s\n", user.Country)
	fmt.Fprintf(a.stdout, "Games       %d\n", user.PurchasedItems.Games)
	fmt.Fprintf(a.stdout, "Checksum    %s\n", user.Checksum.Games)
	return nil
}

func (a *app) library(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir := dumpFlag(fs)
	hidden := fs.Bool("hidden", false, "include hidden products")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	s, err := a.open(*dumpDir, download.Options{})
	if err != nil {
		return err
	}
	defer s.Close()

	start := time.Now()
	synced, err := library.Sync(ctx, s.Account, "", *hidden)
	if err != nil {
		return err
	}
	took := time.Since(start)

	games := slices.Clone(synced.Games)
	slices.SortFunc(games, func(x, y library.Game) int {
		return strings.Compare(strings.ToLower(x.Title), strings.ToLower(y.Title))
	})
	for _, g := range games {
		platforms := cmp.Or(g.Platforms.String(), "-")
		var extra string
		if g.DLCCount > 0 {
			extra += fmt.Sprintf(" +%d DLC", g.DLCCount)
		}
		if g.Hidden {
			extra += " [hidden]"
		}
		fmt.Fprintf(
			a.stdout,
			"%-12d %-48s %-20s%s\n",
			g.ID,
			truncate(g.Title, 48),
			platforms,
			extra,
		)
	}
	fmt.Fprintf(a.stdout, "\n%d games over %d page(s) in %v.\nLibrary checksum: %s\n",
		len(games), synced.Pages, took.Round(time.Millisecond), synced.Checksum)
	return nil
}

func (a *app) logout(_ context.Context, fs *flag.FlagSet, args []string) error {
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	s, err := a.open("", download.Options{})
	if err != nil {
		return err
	}
	defer s.Close()

	if err := s.Auth.SignOut(); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "Cleared %s\n", tokensPath(s))
	return nil
}

// stats prints gameplay.gog.com's decoded and raw answers, to check the decoding of an undocumented
// host.
func (a *app) stats(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir := dumpFlag(fs)
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	id, err := productID(pos[0])
	if err != nil {
		return err
	}
	s, err := a.open(*dumpDir, download.Options{})
	if err != nil {
		return err
	}
	defer s.Close()

	t, err := s.Auth.Token(ctx)
	if err != nil {
		return err
	}
	userID, err := strconv.ParseInt(t.UserID, 10, 64)
	if err != nil {
		return fmt.Errorf("the signed-in token has no usable user id (%q)", t.UserID)
	}

	achievements, err := s.Gameplay.Achievements(ctx, id, userID)
	if err != nil {
		return err
	}
	unlocked := achievements.Unlocked()
	fmt.Fprintf(a.stdout, "Achievements: %d/%d unlocked\n", len(unlocked), achievements.Total)
	for _, ach := range unlocked {
		fmt.Fprintf(
			a.stdout,
			"  - %s (unlocked %s)\n",
			ach.Name,
			ach.UnlockedAt.Format(time.RFC3339),
		)
	}

	minutes, known, err := s.Gameplay.Playtime(ctx, id, userID)
	switch {
	case err != nil:
		return err
	case known:
		fmt.Fprintf(a.stdout, "Playtime: %d minutes\n", minutes)
	default:
		fmt.Fprintln(
			a.stdout,
			"Playtime: not available (an answer in a shape Goggles does not know)",
		)
	}

	signed := &http.Client{Transport: &auth.Transport{Auth: s.Auth, Host: "gameplay.gog.com"}}
	for _, what := range []string{"achievements", "sessions"} {
		u := fmt.Sprintf("%s/clients/%d/users/%d/%s", gog.GameplayHost, id, userID, what)
		fmt.Fprintf(a.stdout, "Raw %s answer (%s):\n", what, u)
		if err := a.printRaw(ctx, signed, u); err != nil {
			return err
		}
	}
	return nil
}

// printRaw prints the body of a GET, whatever its status.
func (a *app) printRaw(ctx context.Context, c *http.Client, u string) error {
	resp, err := gog.Get(ctx, c, u, nil)
	var refused *gog.StatusError
	if errors.As(err, &refused) {
		fmt.Fprintf(a.stdout, "%d %s\n", refused.StatusCode, refused.Body)
		return nil
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(a.stdout, resp.Body); err != nil {
		return fmt.Errorf("reading %s: %w", u, err)
	}
	fmt.Fprintln(a.stdout)
	return nil
}

// details prints a game's decoded gameDetails; with -extra, it downloads one goodie instead.
func (a *app) details(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir := dumpFlag(fs)
	extra := fs.Int("extra", -1, "download goodie `n` (numbered from 0) into -out")
	out := fs.String("out", "fixtures", "where -extra saves the goodie")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	id, err := productID(pos[0])
	if err != nil {
		return err
	}
	s, err := a.open(*dumpDir, download.Options{})
	if err != nil {
		return err
	}
	defer s.Close()

	d, err := s.Account.GameDetails(ctx, id)
	if err != nil {
		return err
	}

	if *extra >= 0 {
		if *extra >= len(d.Extras) || d.Extras[*extra].ManualURL == "" {
			return usageError(
				fmt.Sprintf(
					"no extra #%d; this game has %d, numbered from 0",
					*extra,
					len(d.Extras),
				),
			)
		}
		start := time.Now()
		path, err := s.Account.DownloadExtra(ctx, d.Extras[*extra].ManualURL, *out, nil)
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "Saved %s to %s (%s, %.1fs)\n",
			d.Extras[*extra].Name, path, size(s, info.Size()), time.Since(start).Seconds())
		return nil
	}

	redactKeys(&d)
	e := json.NewEncoder(a.stdout)
	e.SetIndent("", "  ")
	return e.Encode(d)
}

// redactKeys hides the CD keys of d and its DLC: they are the user's to keep.
func redactKeys(d *account.GameDetails) {
	if d.CDKey != "" {
		d.CDKey = "[redacted]"
	}
	for i := range d.DLCs {
		redactKeys(&d.DLCs[i])
	}
}
