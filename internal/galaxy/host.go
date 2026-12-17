package galaxy

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"

	"github.com/angelospanag/goggles/internal/gog/account"
	"github.com/angelospanag/goggles/internal/gog/auth"
	"github.com/angelospanag/goggles/internal/gog/gameplay"
)

// State is whether a Host is answering games.
type State int

// Host states.
const (
	Stopped State = iota
	Running
	// PortInUse means another program, normally Galaxy or Comet, holds the port and answers games.
	PortInUse
)

func (s State) String() string {
	switch s {
	case Running:
		return "running"
	case PortInUse:
		return "port in use"
	}
	return "stopped"
}

// Host runs the service for an app, from the first launch until it quits or the user signs out.
//
// It starts lazily, so as not to take the port from Galaxy or Comet for someone who never plays
// through Goggles. It does not stop with the game, since Goggles cannot always tell when one exits.
type Host struct {
	Auth       *auth.Service
	Account    *account.Client
	Gameplay   *gameplay.GalaxyClient
	LedgerRoot string
	// LogPath gets every message and reply, credentials redacted, and is replaced each run; "" for
	// none.
	LogPath string
	// Addr is where to listen; "" is Addr, the port games connect to.
	Addr string

	mu      sync.Mutex
	state   State
	addr    net.Addr
	service *Service
	stop    context.CancelFunc
	done    chan struct{}
	logFile *os.File
	log     *slog.Logger
}

// Start starts the service unless it is running, and returns its state. Safe from any goroutine.
func (h *Host) Start() State {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == Running {
		return h.state
	}
	if h.log == nil {
		h.openLog()
	}
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", cmp.Or(h.Addr, Addr))
	if err != nil {
		// Never a reason not to launch the game: it just runs without anyone to report to.
		if addrInUse(err) {
			h.log.Warn(
				"the port is taken, by GOG Galaxy or Comet if they are running; games will be answered by that instead",
				"err",
				err,
			)
			h.state = PortInUse
		} else {
			h.log.Error("could not start the service", "err", err)
			h.state = Stopped
		}
		return h.state
	}

	h.service = &Service{
		Auth: h.Auth, Account: h.Account, Gameplay: h.Gameplay,
		LedgerRoot: h.LedgerRoot, Log: h.log,
	}
	server := &Server{Handler: logged(h.service, h.log), Log: h.log}
	ctx, cancel := context.WithCancel(context.Background())
	h.stop, h.done, h.addr = cancel, make(chan struct{}), l.Addr()
	go func(done chan<- struct{}) {
		defer close(done)
		if err := server.Serve(ctx, l); err != nil {
			h.log.Error("the service stopped", "err", err)
		}
	}(h.done)
	h.log.Info("listening", "addr", h.addr)
	h.state = Running
	return h.state
}

// State returns whether the service is answering games.
func (h *Host) State() State {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state
}

// ListenAddr returns where the service listens, nil when it is not running.
func (h *Host) ListenAddr() net.Addr {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state != Running {
		return nil
	}
	return h.addr
}

// WaitForSyncs waits for changes on their way to GOG, or until ctx is done.
func (h *Host) WaitForSyncs(ctx context.Context) error {
	h.mu.Lock()
	s := h.service
	h.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.WaitForSyncs(ctx)
}

// Stop stops answering games, after a brief wait for changes on their way to GOG. Call it on
// sign-out: the service remembers who is signed in.
func (h *Host) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	// The server first, so no game can start a new change while the service winds down.
	if h.stop != nil {
		h.stop()
		<-h.done
		h.stop, h.done = nil, nil
	}
	if h.service != nil {
		_ = h.service.Close()
		h.service = nil
	}
	h.state = Stopped
}

// Close stops the service and closes the log.
func (h *Host) Close() error {
	h.Stop()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.logFile == nil {
		return nil
	}
	err := h.logFile.Close()
	h.logFile, h.log = nil, nil
	return err
}

// openLog replaces last run's log. Failing to must not stop games from being answered.
func (h *Host) openLog() {
	h.log = slog.New(slog.DiscardHandler)
	if h.LogPath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(h.LogPath), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(h.LogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	h.logFile, h.log = f, slog.New(slog.NewTextHandler(f, nil))
}

// logged logs each message and its answer, credentials redacted.
func logged(h Handler, log *slog.Logger) Handler {
	return HandlerFunc(func(ctx context.Context, c *Conn, m Message) (*Message, error) {
		log.Info("<- "+m.String(), "conn", c.ID)
		reply, err := h.ServeGalaxy(ctx, c, m)
		switch {
		case errors.Is(err, ErrRefused):
			log.Info("-> (closing)", "conn", c.ID, "reason", err)
		case err != nil:
		case reply != nil:
			log.Info("-> "+reply.String(), "conn", c.ID)
		default:
			log.Info("-> (no answer)", "conn", c.ID)
		}
		return reply, err
	})
}
