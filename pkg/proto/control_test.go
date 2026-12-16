package proto

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"testing"
)

func validControlMessages() []any {
	return []any{
		Hello{Codec: "hevc", Chroma: "420-10bit", FPS: 60, BitrateMbps: 100},
		SessionConfig{ConfigID: 1, Width: 2560, Height: 1440, FPS: 60, Codec: "hevc", Chroma: "420-10bit", BitDepth: 10, ColorSpace: "bt709"},
		RequestIDR{LastCompleteFrameID: 0x0102030405060708, Reason: "stream_stalled"},
		Status{QueueDepth: 1, DroppedFrames: 3},
	}
}

func TestControlRoundTripValuesAndPointers(t *testing.T) {
	for _, m := range validControlMessages() {
		for _, input := range []any{m, pointerOf(m)} {
			var b bytes.Buffer
			if err := WriteControl(&b, input); err != nil {
				t.Fatalf("write %T: %v", input, err)
			}
			got, err := ReadControl(&b)
			if err != nil {
				t.Fatalf("read %T: %v", input, err)
			}
			if _, ok := got.(Hello); !ok {
				if _, ok = got.(SessionConfig); !ok {
					if _, ok = got.(RequestIDR); !ok {
						if _, ok = got.(Status); !ok {
							t.Fatalf("unexpected result type %T", got)
						}
					}
				}
			}
		}
	}
}
func pointerOf(v any) any {
	switch m := v.(type) {
	case Hello:
		return &m
	case SessionConfig:
		return &m
	case RequestIDR:
		return &m
	case Status:
		return &m
	}
	return nil
}

func TestControlFixedFramingAndHighBytes(t *testing.T) {
	m := RequestIDR{LastCompleteFrameID: 0x0102030405060708, Reason: "x"}
	var b bytes.Buffer
	if err := WriteControl(&b, m); err != nil {
		t.Fatal(err)
	}
	n := binary.BigEndian.Uint32(b.Bytes()[:4])
	if n != uint32(b.Len()-4) {
		t.Fatalf("length prefix %d, body %d", n, b.Len()-4)
	}
	var got RequestIDR
	if err := json.Unmarshal(b.Bytes()[4:], &got); err != nil {
		t.Fatal(err)
	}
	if got.LastCompleteFrameID != m.LastCompleteFrameID {
		t.Fatalf("id %x", got.LastCompleteFrameID)
	}
}

func TestControlRejectsMalformedAndOversized(t *testing.T) {
	cases := [][]byte{
		[]byte(`{"type":"HELLO","codec":"hevc","codec":"h264","chroma":"420-10bit","width":0,"height":0,"fps":60,"bitrate_mbps":100}`),
		[]byte(`{"type":"HELLO","codec":null,"chroma":"420-10bit","width":0,"height":0,"fps":60,"bitrate_mbps":100}`),
		[]byte(`{"type":"HELLO","codec":"hevc","chroma":"420-10bit","width":0,"fps":60,"bitrate_mbps":100}`),
		[]byte(`{"type":"STATUS","last_decoded_frame":null,"last_presented_frame":null,"queue_depth":0}`),
		[]byte(`{"type":"STATUS","last_decoded_frame":null,"last_presented_frame":null,"queue_depth":null,"dropped_frames":0}`),
		[]byte(`{"type":"OTHER"}`),
		[]byte{0xff},
	}
	for _, body := range cases {
		var wire bytes.Buffer
		var h [4]byte
		binary.BigEndian.PutUint32(h[:], uint32(len(body)))
		wire.Write(h[:])
		wire.Write(body)
		if _, err := ReadControl(&wire); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
	for _, n := range []uint32{0, MaxControlBytes + 1} {
		var h [4]byte
		binary.BigEndian.PutUint32(h[:], n)
		if _, err := ReadControl(bytes.NewReader(h[:])); err == nil {
			t.Errorf("accepted length %d", n)
		}
	}
	var b bytes.Buffer
	err := WriteControl(&b, Hello{Codec: "h264", Chroma: "420-10bit", FPS: 60, BitrateMbps: 100})
	if err == nil {
		t.Fatal("accepted unsupported format")
	}
}

func TestControlPartialReadsAndConcatenation(t *testing.T) {
	var b bytes.Buffer
	for _, m := range validControlMessages() {
		if err := WriteControl(&b, m); err != nil {
			t.Fatal(err)
		}
	}
	r := oneByteReader{&b}
	for range validControlMessages() {
		if _, err := ReadControl(r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReadControl(r); err != io.EOF {
		t.Fatalf("end: %v", err)
	}
}

func FuzzReadControl(f *testing.F) {
	var b bytes.Buffer
	_ = WriteControl(&b, validControlMessages()[0])
	f.Add(b.Bytes())
	f.Add([]byte{})
	f.Add([]byte{0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) { _, _ = ReadControl(bytes.NewReader(data)) })
}
