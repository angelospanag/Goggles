package galaxy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
)

// Port is where games' Galaxy SDKs connect; it is fixed on their side.
const Port = 9977

// Addr is loopback only: the protocol carries tokens and has no authentication.
const Addr = "127.0.0.1:9977"

// ErrRefused in a Handler's error closes the game's connection, so its SDK stops asking.
var ErrRefused = errors.New("galaxy: connection refused")

// Handler answers messages from games.
//
// ServeGalaxy returns the reply, or nil to send nothing. An error wrapping ErrRefused ends the
// connection; any other is logged and the connection carries on. The server fills in the reply's
// Sort and ReplyTo.
type Handler interface {
	ServeGalaxy(ctx context.Context, c *Conn, m Message) (*Message, error)
}

// HandlerFunc adapts a function to a Handler.
type HandlerFunc func(ctx context.Context, c *Conn, m Message) (*Message, error)

// ServeGalaxy implements Handler.
func (f HandlerFunc) ServeGalaxy(ctx context.Context, c *Conn, m Message) (*Message, error) {
	return f(ctx, c, m)
}

// Server accepts games' connections and hands their messages to Handler, in order per connection.
type Server struct {
	Handler Handler
	// Log, if set, gets connections opened, closed and dropped, and handler failures.
	Log *slog.Logger

	nextID atomic.Int64
}

// Serve accepts connections until ctx is done, then closes l and waits for them to end.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()

	var conns sync.WaitGroup
	defer conns.Wait()
	for {
		nc, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("galaxy: %w", err)
		}
		conns.Go(func() { s.serve(ctx, nc) })
	}
}

func (s *Server) logger() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}

func (s *Server) serve(ctx context.Context, nc net.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	c := &Conn{ID: int(s.nextID.Add(1)), RemoteAddr: nc.RemoteAddr(), nc: nc, ctx: ctx}
	log := s.logger().With("conn", c.ID)
	log.Info("connection opened", "from", c.RemoteAddr)
	// Closing the socket on shutdown is what ends a read blocked on it.
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer func() {
		stop()
		_ = nc.Close()
		cancel() // ends c.Context, for work that belongs at the end of a game's session
		log.Info("connection closed")
	}()

	r := bufio.NewReader(nc)
	for {
		m, err := ReadMessage(r)
		switch {
		case errors.Is(err, io.EOF) || ctx.Err() != nil:
			return
		case err != nil:
			// An unreadable message ends this connection and nothing else.
			log.Info("connection dropped", "err", err)
			return
		}
		reply, err := s.Handler.ServeGalaxy(ctx, c, m)
		switch {
		case errors.Is(err, ErrRefused):
			log.Info("connection refused", "reason", err)
			return
		case err != nil:
			log.Warn("handling failed", "message", m.Name(), "err", err)
		case reply != nil:
			reply.Sort, reply.ReplyTo = m.Sort, m.Seq
			if err := c.Send(*reply); err != nil {
				log.Info("connection dropped", "err", err)
				return
			}
		}
	}
}

// Conn is one game's connection.
type Conn struct {
	// ID numbers connections in the order they opened, for logs.
	ID         int
	RemoteAddr net.Addr

	nc  net.Conn
	ctx context.Context // the connection's lifetime, handed out by Context
	mu  sync.Mutex
}

// Context is done once the connection has closed.
func (c *Conn) Context() context.Context { return c.ctx }

// Send sends m, a reply or a push. Sends are serialised.
func (c *Conn) Send(m Message) error {
	data, err := m.Encode()
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.nc.Write(data)
	return err
}
