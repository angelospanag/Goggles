package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"

	"github.com/angelospanag/goggles/internal/download"
	"github.com/angelospanag/goggles/internal/galaxy"
)

// galaxyService runs Galaxy's local service, printing every message and answer. -capture also saves
// each message, credentials redacted; bodies it cannot decode are kept as they came, so check a
// capture before sharing it.
func (a *app) galaxyService(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dumpDir := dumpFlag(fs)
	port := fs.Int("port", galaxy.Port, "the `port` to listen on; games expect 9977")
	capture := fs.String(
		"capture",
		"",
		"also save each message received to `dir`, credentials redacted",
	)
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *capture != "" {
		if err := os.MkdirAll(*capture, 0o750); err != nil {
			return err
		}
	}
	s, err := a.open(*dumpDir, download.Options{})
	if err != nil {
		return err
	}
	defer s.Close()

	log := slog.New(slog.NewTextHandler(a.stderr, nil))
	svc := &galaxy.Service{
		Auth:       s.Auth,
		Account:    s.Account,
		Gameplay:   s.GalaxyGameplay,
		LedgerRoot: filepath.Join(s.Dir, "gameplay"),
		Log:        log,
	}
	// After the server has stopped, so changes on their way to GOG can still land.
	defer svc.Close() // ctx is done by then; Close has its own grace period

	var received atomic.Int64
	handler := galaxy.HandlerFunc(
		func(ctx context.Context, c *galaxy.Conn, m galaxy.Message) (*galaxy.Message, error) {
			fmt.Fprintf(a.stdout, "[%d] <- %s\n", c.ID, m)
			if *capture != "" {
				a.capture(*capture, int(received.Add(1)), c.ID, m)
			}
			reply, err := svc.ServeGalaxy(ctx, c, m)
			switch {
			case errors.Is(err, galaxy.ErrRefused):
				fmt.Fprintf(a.stdout, "[%d] -> (closing: %v)\n", c.ID, err)
			case err != nil:
				fmt.Fprintf(a.stdout, "[%d] -> (failed: %v)\n", c.ID, err)
			case reply == nil:
				fmt.Fprintf(a.stdout, "[%d] -> (no answer)\n", c.ID)
			default:
				fmt.Fprintf(a.stdout, "[%d] -> %s\n", c.ID, reply)
			}
			return reply, err
		},
	)

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(*port))
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("is Galaxy, Comet or another Goggles holding the port? %w", err)
	}
	fmt.Fprintf(a.stdout, "Listening on %s. Launch a game; Ctrl+C to stop.\n", l.Addr())
	// Ctrl+C or kill cancels ctx, which closes games' connections cleanly.
	return (&galaxy.Server{Handler: handler, Log: log}).Serve(
		ctx,
		l,
	)
}

// capture writes m, redacted, as the n-th message received.
func (a *app) capture(dir string, n, conn int, m galaxy.Message) {
	frame, err := m.Redacted().Encode()
	if err == nil {
		name := fmt.Sprintf("%04d-c%d-s%d-t%d.bin", n, conn, m.Sort, m.Type)
		err = os.WriteFile(filepath.Join(dir, name), frame, 0o600)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "capture: %v\n", err)
	}
}
