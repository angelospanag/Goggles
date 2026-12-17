package galaxy

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/angelospanag/goggles/internal/galaxy/pb"
	"google.golang.org/protobuf/proto"
)

func encode(t *testing.T, m Message) []byte {
	t.Helper()
	data, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func marshal(t *testing.T, m proto.Message) []byte {
	t.Helper()
	data, err := proto.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAMessageSurvivesEncodingAndReadingBack(t *testing.T) {
	original := Message{
		Sort: 1, Type: 4, Seq: proto.Uint32(12), ReplyTo: proto.Uint32(7),
		Status: pb.Response_NOT_FOUND, Payload: []byte{1, 2, 3, 250},
	}
	read, err := ReadMessage(bytes.NewReader(encode(t, original)))
	if err != nil {
		t.Fatal(err)
	}
	if read.Sort != 1 || read.Type != 4 || *read.Seq != 12 || *read.ReplyTo != 7 ||
		read.Status != pb.Response_NOT_FOUND || !bytes.Equal(read.Payload, original.Payload) {
		t.Errorf("%+v", read)
	}
}

// absoluteDriftAuthInfo is the first frame Absolute Drift's macOS build sent (captured 2026-11-14),
// its client secret redacted.
const absoluteDriftAuthInfo = "000808011003182320010a113532343732353639373731343233303239120a5b72656461637465645d28dfb902"

func TestAFrameCapturedFromARealGame(t *testing.T) {
	frame, _ := hex.DecodeString(absoluteDriftAuthInfo)
	m, err := ReadMessage(bytes.NewReader(frame))
	if err != nil {
		t.Fatal(err)
	}
	if m.Name() != "AUTH_INFO_REQUEST" || m.Seq == nil || *m.Seq != 1 {
		t.Errorf("%+v", m)
	}
	var body pb.AuthInfoRequest
	if err := proto.Unmarshal(m.Payload, &body); err != nil {
		t.Fatal(err)
	}
	if body.GetClientId() != "52472569771423029" || body.GetGamePid() != 40159 ||
		body.PlatformType != nil ||
		body.Openid != nil {
		t.Errorf("%v", &body)
	}
	// Re-encoding reproduces the game's bytes exactly, so replies are framed the way games frame.
	if got := hex.EncodeToString(encode(t, m)); got != absoluteDriftAuthInfo {
		t.Errorf("re-encoded as %s", got)
	}
}

func TestTheWireLayout(t *testing.T) {
	data := encode(t, Message{Sort: 1, Type: 3, Payload: []byte{9, 9}})
	n := binary.BigEndian.Uint16(data)
	var h pb.Header
	if err := proto.Unmarshal(data[2:2+n], &h); err != nil {
		t.Fatal(err)
	}
	if h.GetSort() != 1 || h.GetType() != 3 || h.GetSize() != 2 ||
		!bytes.Equal(data[2+n:], []byte{9, 9}) {
		t.Errorf("%v", &h)
	}
	// Optional header fields are left off when absent.
	if h.Oseq != nil || proto.HasExtension(&h, pb.E_Response_Rseq) ||
		proto.HasExtension(&h, pb.E_Response_Code) {
		t.Errorf("%v", &h)
	}
}

func TestConsecutiveMessagesAreReadOneAtATime(t *testing.T) {
	r := bytes.NewReader(append(
		encode(t, Message{Sort: 1, Type: 1, Seq: proto.Uint32(1)}),
		encode(t, Message{Sort: 1, Type: 3, Seq: proto.Uint32(2), Payload: []byte{5}})...))
	first, err1 := ReadMessage(r)
	second, err2 := ReadMessage(r)
	_, end := ReadMessage(r)
	if err1 != nil || err2 != nil || *first.Seq != 1 || *second.Seq != 2 ||
		!bytes.Equal(second.Payload, []byte{5}) {
		t.Errorf("%+v %v, %+v %v", first, err1, second, err2)
	}
	if !errors.Is(end, io.EOF) {
		t.Errorf("end: %v", end)
	}
}

func TestAConnectionClosedPartwayThroughAMessage(t *testing.T) {
	data := encode(t, Message{Sort: 1, Type: 3, Payload: []byte{1, 2, 3}})
	// Half the length prefix, part of the header, all but the last body byte.
	for _, keep := range []int{1, 4, len(data) - 1} {
		if _, err := ReadMessage(
			bytes.NewReader(data[:keep]),
		); !errors.Is(
			err,
			io.ErrUnexpectedEOF,
		) {
			t.Errorf("%d bytes: %v", keep, err)
		}
	}
}

func TestInvalidMessages(t *testing.T) {
	header := marshal(
		t,
		&pb.Header{
			Sort: proto.Uint32(1),
			Type: proto.Uint32(3),
			Size: proto.Uint32(MaxPayload + 1),
		},
	)
	absurd := binary.BigEndian.AppendUint16(nil, uint16(len(header)))
	for name, data := range map[string][]byte{
		// Refused before anything is allocated: the stream holds no body at all.
		"an absurd body size":           append(absurd, header...),
		"a header that is not protobuf": {0, 3, 0xFF, 0xFF, 0xFF},
	} {
		if _, err := ReadMessage(bytes.NewReader(data)); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func authInfo(t *testing.T) Message {
	return Message{
		Sort: SortCommunication,
		Type: uint32(pb.MessageType_AUTH_INFO_REQUEST),
		Seq:  proto.Uint32(3),
		Payload: marshal(t, &pb.AuthInfoRequest{
			ClientId: proto.String(
				"53987234598432",
			),
			ClientSecret: proto.String("the-games-secret"),
			GamePid:      proto.Uint32(4321),
		}),
	}
}

func TestMessagesAreNamedAsTheProtocolNamesThem(t *testing.T) {
	for want, m := range map[string]Message{
		"AUTH_INFO_REQUEST": authInfo(t),
		// The aliased session type is named for games rather than the overlay.
		"START_GAME_SESSION_REQUEST": {Sort: 1, Type: uint32(pb.MessageType_START_GAME_SESSION_REQUEST)},
		"sort 6 type 2":              {Sort: 6, Type: 2},
		"sort 1 type 9999":           {Sort: 1, Type: 9999},
	} {
		if got := m.Name(); got != want {
			t.Errorf("%s: %s", want, got)
		}
	}
}

func TestADescriptionDecodesTheBodyButNeverShowsTheSecret(t *testing.T) {
	s := authInfo(t).String()
	if !strings.HasPrefix(s, "AUTH_INFO_REQUEST seq=3") || !strings.Contains(s, "53987234598432") ||
		!strings.Contains(s, "4321") || strings.Contains(s, "the-games-secret") {
		t.Error(s)
	}
	if s := (Message{Sort: 7, Type: 1, Payload: []byte{1, 2, 3}}).String(); !strings.HasSuffix(
		s,
		"<3 bytes, not decoded>",
	) {
		t.Error(s)
	}
}

func TestRedacting(t *testing.T) {
	m := authInfo(t)
	r := m.Redacted()
	var body pb.AuthInfoRequest
	if err := proto.Unmarshal(r.Payload, &body); err != nil {
		t.Fatal(err)
	}
	if body.GetClientSecret() != "[redacted]" || body.GetClientId() != "53987234598432" ||
		body.GetGamePid() != 4321 ||
		*r.Seq != 3 {
		t.Errorf("%v", &body)
	}
	if !strings.Contains(string(m.Payload), "the-games-secret") {
		t.Error("redacting changed the original")
	}

	// A refresh token handed to a game is redacted too.
	reply := Message{
		Sort: 1,
		Type: uint32(pb.MessageType_AUTH_INFO_RESPONSE),
		Payload: marshal(t, &pb.AuthInfoResponse{
			RefreshToken: proto.String("secret-refresh"), UserName: proto.String("angelos"),
		}),
	}
	var resp pb.AuthInfoResponse
	if err := proto.Unmarshal(
		reply.Redacted().Payload,
		&resp,
	); err != nil || resp.GetRefreshToken() != "[redacted]" ||
		resp.GetUserName() != "angelos" {
		t.Errorf("%v, %v", &resp, err)
	}

	// A body with nothing to redact is returned untouched, bytes and all.
	plain := Message{
		Sort:    1,
		Type:    uint32(pb.MessageType_LIBRARY_INFO_REQUEST),
		Payload: marshal(t, &pb.LibraryInfoRequest{CompilerVersion: proto.String("19")}),
	}
	if got := plain.Redacted(); &got.Payload[0] != &plain.Payload[0] {
		t.Error("re-encoded a body with nothing to redact")
	}
}
