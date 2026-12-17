// Package galaxy stands in for GOG Galaxy's local Communication Service, which games connect to on
// 127.0.0.1:9977 for sign-in, achievements and stats. Without it, a game started outside Galaxy has
// nobody to report to.
//
// Server speaks the wire protocol (Message) and hands requests to a Handler. Service is the handler
// that answers games, from a ledger it keeps in step with GOG. Host runs both for an app. The
// generated message types are in pb.
package galaxy

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/angelospanag/goggles/internal/galaxy/pb"
	"google.golang.org/protobuf/proto"
)

// MaxPayload is the largest body accepted: the size field is input from a socket.
const MaxPayload = 16 << 20

// ErrInvalidMessage is returned for a header that is not protobuf, or a body that is too large.
var ErrInvalidMessage = errors.New("galaxy: invalid message")

// Message is a Galaxy message: its header's routing fields, and its body, still encoded.
type Message struct {
	// Sort is the subprotocol: SortCommunication for achievements, stats and sign-in.
	Sort uint32
	// Type is the message type within the subprotocol, such as 3 for AUTH_INFO_REQUEST.
	Type uint32
	// Seq is the sender's sequence number (oseq), or nil. A reply quotes it as ReplyTo.
	Seq *uint32
	// ReplyTo is the Seq of the message this one answers (rseq, header extension 100).
	ReplyTo *uint32
	// Status is a reply's status, numbered like HTTP (header extension 101). Zero means OK.
	Status  pb.Response_Status
	Payload []byte
}

// ReadMessage reads a message: a big-endian u16 header length, a protobuf Header, then Header.size
// bytes of body. It returns io.EOF only between messages.
func ReadMessage(r io.Reader) (Message, error) {
	var prefix [2]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return Message{}, err // io.EOF is compared, not read
	}
	raw := make([]byte, binary.BigEndian.Uint16(prefix[:]))
	if _, err := io.ReadFull(r, raw); err != nil {
		return Message{}, noEOF(err)
	}
	var h pb.Header
	if err := proto.Unmarshal(raw, &h); err != nil {
		return Message{}, fmt.Errorf("%w: header: %w", ErrInvalidMessage, err)
	}
	if h.GetSize() > MaxPayload {
		return Message{}, fmt.Errorf(
			"%w: a %d-byte body; the limit is %d",
			ErrInvalidMessage,
			h.GetSize(),
			MaxPayload,
		)
	}
	m := Message{
		Sort:    h.GetSort(),
		Type:    h.GetType(),
		Seq:     h.Oseq,
		Payload: make([]byte, h.GetSize()),
	}
	if proto.HasExtension(&h, pb.E_Response_Rseq) {
		m.ReplyTo = proto.Uint32(proto.GetExtension(&h, pb.E_Response_Rseq).(uint32))
	}
	if proto.HasExtension(&h, pb.E_Response_Code) {
		m.Status = proto.GetExtension(&h, pb.E_Response_Code).(pb.Response_Status)
	}
	if _, err := io.ReadFull(r, m.Payload); err != nil {
		return Message{}, noEOF(err)
	}
	return m, nil
}

// noEOF reports a message cut short as such: only a close between messages is io.EOF.
func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Encode returns m exactly as it goes on the wire, length prefix included.
func (m Message) Encode() ([]byte, error) {
	if len(m.Payload) > MaxPayload {
		return nil, fmt.Errorf(
			"%w: a %d-byte body; the limit is %d",
			ErrInvalidMessage,
			len(m.Payload),
			MaxPayload,
		)
	}
	size := uint32(len(m.Payload)) // at most MaxPayload, checked above
	h := &pb.Header{Sort: &m.Sort, Type: &m.Type, Size: &size, Oseq: m.Seq}
	if m.ReplyTo != nil {
		proto.SetExtension(h, pb.E_Response_Rseq, *m.ReplyTo)
	}
	if m.Status != 0 {
		proto.SetExtension(h, pb.E_Response_Code, m.Status)
	}
	header, err := proto.Marshal(h)
	if err != nil {
		return nil, fmt.Errorf("galaxy: %w", err)
	}
	if len(header) > math.MaxUint16 {
		return nil, fmt.Errorf("%w: a %d-byte header", ErrInvalidMessage, len(header))
	}
	n := uint16(len(header)) // at most MaxUint16, checked above
	out := make([]byte, 0, 2+len(header)+len(m.Payload))
	out = binary.BigEndian.AppendUint16(out, n)
	out = append(out, header...)
	return append(out, m.Payload...), nil
}
