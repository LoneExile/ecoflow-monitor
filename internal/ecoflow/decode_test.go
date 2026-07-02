package ecoflow

import (
	"testing"

	"github.com/LoneExile/ecoflow-monitor/internal/ecoflow/pb"
	"google.golang.org/protobuf/proto"
)

func displayEnvelope(t *testing.T, encType, src, seq int32) []byte {
	t.Helper()
	up := &pb.Delta3DisplayPropertyUpload{
		CmsBattSoc:    proto.Float32(87),
		BmsBattSoc:    proto.Float32(86),
		PowInSumW:     proto.Float32(42),
		PowOutSumW:    proto.Float32(0),
		CmsChgRemTime: proto.Uint32(123),
	}
	pdata, err := proto.Marshal(up)
	if err != nil {
		t.Fatalf("marshal upload: %v", err)
	}
	if encType == 1 && src != 32 {
		pdata = xorDecode(pdata, byte(seq)) // pre-encode so Decode reverses it
	}
	env := &pb.Delta3HeaderMessage{
		Header: []*pb.Delta3Header{{
			Pdata:   pdata,
			CmdFunc: proto.Int32(254),
			CmdId:   proto.Int32(21),
			EncType: proto.Int32(encType),
			Src:     proto.Int32(src),
			Seq:     proto.Int32(seq),
		}},
	}
	raw, err := proto.Marshal(env)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return raw
}

func TestDecodeDisplayUpload(t *testing.T) {
	fields := Decode(displayEnvelope(t, 0, 0, 0))
	want := map[string]float64{
		"cms_batt_soc":     87,
		"bms_batt_soc":     86,
		"pow_in_sum_w":     42,
		"pow_out_sum_w":    0,
		"cms_chg_rem_time": 123,
	}
	for k, v := range want {
		if got, ok := fields[k]; !ok || got != v {
			t.Errorf("field %s = %v (ok=%v), want %v", k, got, ok, v)
		}
	}
}

func TestDecodeXORPath(t *testing.T) {
	// enc_type=1 and src!=32 => pdata is XORed with seq; Decode must reverse it.
	fields := Decode(displayEnvelope(t, 1, 20, 55))
	if got := fields["cms_batt_soc"]; got != 87 {
		t.Errorf("xor-path cms_batt_soc = %v, want 87", got)
	}
}

func TestDecodeGarbageReturnsNil(t *testing.T) {
	if fields := Decode([]byte{0xff, 0x00, 0x13, 0x37}); len(fields) != 0 {
		t.Errorf("expected no fields for garbage, got %v", fields)
	}
}
