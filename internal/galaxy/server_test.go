package galaxy

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

// player plays a game's side of a connection.
type player struct {
	t  *testing.T
	nc net.Conn
}

func connect(t *testing.T, addr net.Addr) *player {
	t.Helper()
	nc, err := net.Dial("tcp", addr.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nc.Close() })
	return &player{t: t, nc: nc}
}

func (p *player) send(m Message) {
	p.t.Helper()
	if _, err := p.nc.Write(encode(p.t, m)); err != nil {
		p.t.Fatal(err)
	}
}

// receive reads the next message; io.EOF means the service closed the connection.
func (p *player) receive() (Message, error) {
	_ = p.nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	return ReadMessage(p.nc)
}

func (p *player) reply() Message {
	p.t.Helper()
	m, err := p.receive()
	if err != nil {
		p.t.Fatal(err)
	}
	return m
}

func (p *player) closed() {
	p.t.Helper()
	if _, err := p.receive(); !errors.Is(err, io.EOF) {
		p.t.Fatalf("still open: %v", err)
	}
}

// serve starts a Server with h on a free loopback port, stopped when the test ends.
func serve(t *testing.T, h HandlerFunc) net.Addr {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- (&Server{Handler: h}).Serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("the server did not stop with a game still connected")
		}
	})
	return l.Addr()
}

func seq(n uint32) *uint32 { return proto.Uint32(n) }

func TestAReplyQuotesTheRequestSequenceAndKeepsItsSort(t *testing.T) {
	addr := serve(t, func(_ context.Context, _ *Conn, m Message) (*Message, error) {
		// Sort is overwritten: a reply always travels in the request's subprotocol.
		return &Message{Sort: 99, Type: m.Type + 1, Payload: []byte{42}}, nil
	})
	game := connect(t, addr)
	game.send(Message{Sort: 1, Type: 1, Seq: seq(7)})
	if r := game.reply(); r.Sort != 1 || r.Type != 2 || *r.ReplyTo != 7 || r.Payload[0] != 42 {
		t.Errorf("%+v", r)
	}
}

func TestNoReplyFailuresAndPushes(t *testing.T) {
	addr := serve(t, func(_ context.Context, c *Conn, m Message) (*Message, error) {
		switch *m.Seq {
		case 1:
			return nil, nil // no reply
		case 2:
			return nil, errors.New("boom")
		case 3:
			if err := c.Send(Message{Sort: 1, Type: 58}); err != nil {
				return nil, err
			}
		}
		return &Message{Type: 4}, nil
	})
	game := connect(t, addr)
	game.send(Message{Sort: 1, Type: 1, Seq: seq(1)})
	game.send(Message{Sort: 1, Type: 1, Seq: seq(2)})
	game.send(Message{Sort: 1, Type: 3, Seq: seq(3)})
	// Nothing for the first two, and the connection carried on; the push comes before the reply.
	if pushed := game.reply(); pushed.Type != 58 || pushed.ReplyTo != nil {
		t.Errorf("pushed %+v", pushed)
	}
	if r := game.reply(); r.Type != 4 || *r.ReplyTo != 3 {
		t.Errorf("reply %+v", r)
	}
}

func TestARefusalOrUnreadableBytesCloseOnlyThatConnection(t *testing.T) {
	addr := serve(t, func(_ context.Context, _ *Conn, m Message) (*Message, error) {
		if m.Type == 1 {
			return nil, errors.Join(ErrRefused, errors.New("not owned"))
		}
		return &Message{Type: 4}, nil
	})
	refused, broken, healthy := connect(t, addr), connect(t, addr), connect(t, addr)
	refused.send(Message{Sort: 1, Type: 1, Seq: seq(1)})
	refused.closed()
	if _, err := broken.nc.Write([]byte{0, 3, 0xFF, 0xFF, 0xFF}); err != nil {
		t.Fatal(err)
	}
	broken.closed()
	healthy.send(Message{Sort: 1, Type: 3, Seq: seq(2)})
	if r := healthy.reply(); *r.ReplyTo != 2 {
		t.Errorf("%+v", r)
	}
}

func TestAClosedConnectionEndsItsContext(t *testing.T) {
	ended := make(chan struct{})
	addr := serve(t, func(_ context.Context, c *Conn, _ Message) (*Message, error) {
		// The connection's lifetime.
		context.AfterFunc(c.Context(), func() { close(ended) })
		return &Message{Type: 4}, nil
	})
	game := connect(t, addr)
	game.send(Message{Sort: 1, Type: 3, Seq: seq(1)})
	game.reply()
	_ = game.nc.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the connection's context outlived it")
	}
}
