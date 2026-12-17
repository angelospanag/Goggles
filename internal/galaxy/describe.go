package galaxy

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/angelospanag/goggles/internal/galaxy/pb"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// SortCommunication is the subprotocol number of the communication service.
const SortCommunication = uint32(pb.MessageSort_MESSAGE_SORT)

// sensitive names fields that hold credentials, matched across every message.
var sensitive = map[protoreflect.Name]bool{
	"client_secret": true, "steam_ticket": true, "refresh_token": true, "access_token": true,
}

const redacted = "[redacted]"

// Name returns the protocol's name for m's type, as AUTH_INFO_REQUEST, or a numeric one if unknown.
func (m Message) Name() string {
	if m.Sort == SortCommunication {
		values := pb.MessageType(0).Descriptor().Values()
		// Types 49 and 50 are aliased; the later, game-session names are what Comet saw games mean.
		for i := values.Len() - 1; i >= 0; i-- {
			if v := values.Get(i); uint32(v.Number()) == m.Type { // enum numbers are small
				return string(v.Name())
			}
		}
	}
	return "sort " + strconv.FormatUint(
		uint64(m.Sort),
		10,
	) + " type " + strconv.FormatUint(
		uint64(m.Type),
		10,
	)
}

// String describes m in one line for logs, credentials redacted.
func (m Message) String() string {
	parts := []string{m.Name()}
	if m.Seq != nil {
		parts = append(parts, "seq="+strconv.FormatUint(uint64(*m.Seq), 10))
	}
	if m.ReplyTo != nil {
		parts = append(parts, "re="+strconv.FormatUint(uint64(*m.ReplyTo), 10))
	}
	if m.Status != 0 {
		parts = append(parts, "status="+m.Status.String())
	}
	if body := m.body(); body != nil {
		redact(body.ProtoReflect())
		parts = append(parts, protojson.MarshalOptions{}.Format(body))
	} else if len(m.Payload) > 0 {
		parts = append(parts, fmt.Sprintf("<%d bytes, not decoded>", len(m.Payload)))
	}
	return strings.Join(parts, " ")
}

// Redacted returns m with credentials in its body replaced. A body it cannot decode is unchanged,
// so check a capture before committing it.
func (m Message) Redacted() Message {
	body := m.body()
	if body == nil || !redact(body.ProtoReflect()) {
		return m
	}
	payload, err := proto.Marshal(body)
	if err != nil {
		return m
	}
	m.Payload = payload
	return m
}

// body decodes m's payload by the protocol's naming: AUTH_INFO_REQUEST carries an AuthInfoRequest.
// It returns nil if there is no such type, or the bytes do not parse.
func (m Message) body() proto.Message {
	if m.Sort != SortCommunication {
		return nil
	}
	var name strings.Builder
	name.WriteString("galaxy.protocols.communication_service.")
	for word := range strings.SplitSeq(m.Name(), "_") {
		if word != "" {
			name.WriteString(word[:1])
			name.WriteString(strings.ToLower(word[1:]))
		}
	}
	t, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName(name.String()))
	if err != nil {
		return nil
	}
	body := t.New().Interface()
	if proto.Unmarshal(m.Payload, body) != nil {
		return nil
	}
	return body
}

// redact overwrites m's non-empty sensitive strings, nested ones too, and reports any change.
func redact(m protoreflect.Message) bool {
	changed := false
	m.Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case f.Kind() == protoreflect.StringKind && !f.IsList() && sensitive[f.Name()] && v.String() != "":
			m.Set(f, protoreflect.ValueOfString(redacted))
			changed = true
		case f.Kind() == protoreflect.MessageKind && f.IsList():
			for i := range v.List().Len() {
				changed = redact(v.List().Get(i).Message()) || changed
			}
		case f.Kind() == protoreflect.MessageKind && !f.IsMap():
			changed = redact(v.Message()) || changed
		}
		return true
	})
	return changed
}
