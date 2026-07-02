package ecoflow

import (
	"encoding/base64"

	"github.com/LoneExile/ecoflow-monitor/internal/ecoflow/pb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// messageFor returns a fresh protobuf message for a known (cmdFunc, cmdId)
// pair, mirroring tolwi/hassio-ecoflow-cloud's Delta3._decode_message_by_type.
// Unknown combinations return nil and are ignored (keeps the field map clean).
func messageFor(cmdFunc, cmdID int32) proto.Message {
	switch {
	case cmdFunc == 254 && cmdID == 21:
		return &pb.Delta3DisplayPropertyUpload{} // SoC, watts, remaining time
	case cmdFunc == 254 && cmdID == 22:
		return &pb.Delta3RuntimePropertyUpload{}
	case cmdFunc == 32 && cmdID == 2:
		return &pb.Delta3CMSHeartBeatReport{}
	default:
		return nil
	}
}

// Decode parses a DELTA 3 MQTT payload (a Delta3HeaderMessage envelope of one or
// more headers), XOR-decodes each payload when required, decodes the known inner
// messages, and flattens all numeric fields into a name->value map.
//
// XOR rule (from the reference implementation): when enc_type == 1 and src != 32
// each pdata byte is XORed with the low byte of seq.
func Decode(raw []byte) map[string]float64 {
	env := parseEnvelope(raw)
	if env == nil {
		return nil
	}
	out := make(map[string]float64)
	for _, h := range env.GetHeader() {
		pdata := h.GetPdata()
		if len(pdata) == 0 {
			continue
		}
		if h.GetEncType() == 1 && h.GetSrc() != 32 {
			pdata = xorDecode(pdata, byte(h.GetSeq()))
		}
		msg := messageFor(h.GetCmdFunc(), h.GetCmdId())
		if msg == nil {
			continue
		}
		if err := proto.Unmarshal(pdata, msg); err != nil {
			continue
		}
		extractNumeric(msg.ProtoReflect(), out)
	}
	return out
}

// parseEnvelope tries raw protobuf first, then a base64-wrapped payload.
func parseEnvelope(raw []byte) *pb.Delta3HeaderMessage {
	env := &pb.Delta3HeaderMessage{}
	if err := proto.Unmarshal(raw, env); err == nil && len(env.GetHeader()) > 0 {
		return env
	}
	if decoded, err := base64.StdEncoding.DecodeString(string(raw)); err == nil {
		env2 := &pb.Delta3HeaderMessage{}
		if err := proto.Unmarshal(decoded, env2); err == nil && len(env2.GetHeader()) > 0 {
			return env2
		}
	}
	return nil
}

func xorDecode(pdata []byte, key byte) []byte {
	out := make([]byte, len(pdata))
	for i, b := range pdata {
		out[i] = b ^ key
	}
	return out
}

// extractNumeric walks a message and flattens every set scalar numeric field
// (recursing into nested messages) into out, keyed by the leaf field name.
func extractNumeric(m protoreflect.Message, out map[string]float64) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsMap() || fd.IsList():
			return true
		case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
			extractNumeric(v.Message(), out)
		default:
			if f, ok := scalarToFloat(fd, v); ok {
				out[string(fd.Name())] = f
			}
		}
		return true
	})
}

func scalarToFloat(fd protoreflect.FieldDescriptor, v protoreflect.Value) (float64, bool) {
	switch fd.Kind() {
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return v.Float(), true
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return float64(v.Int()), true
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return float64(v.Uint()), true
	case protoreflect.BoolKind:
		if v.Bool() {
			return 1, true
		}
		return 0, true
	default:
		return 0, false
	}
}
