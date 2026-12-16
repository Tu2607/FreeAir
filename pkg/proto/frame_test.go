package proto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

func TestFrameHeaderBytesAndRoundTrip(t *testing.T) {
	f := Frame{FrameID: 0x0102030405060708, PTSMicros: 0x1112131415161718, Payload: []byte{0, 1, 2, 3}}
	var b bytes.Buffer
	if err := WriteFrame(&b, f); err != nil {
		t.Fatal(err)
	}
	want := []byte{1, 2, 3, 4, 5, 6, 7, 8, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0, 0, 0, 4, 0, 1, 2, 3}
	if !bytes.Equal(b.Bytes(), want) {
		t.Fatalf("wire bytes %x, want %x", b.Bytes(), want)
	}
	got, err := ReadFrame(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got.FrameID != f.FrameID || got.PTSMicros != f.PTSMicros || !bytes.Equal(got.Payload, f.Payload) {
		t.Fatalf("round trip %#v", got)
	}
}

type oneByteReader struct{ r io.Reader }

func (r oneByteReader) Read(p []byte) (int, error) {
	if len(p) > 1 {
		p = p[:1]
	}
	return r.r.Read(p)
}

func TestConcatenatedFramesWithPartialReads(t *testing.T) {
	var b bytes.Buffer
	for i := uint64(1); i <= 2; i++ {
		if err := WriteFrame(&b, Frame{FrameID: i, PTSMicros: i * 100, Payload: []byte{byte(i)}}); err != nil {
			t.Fatal(err)
		}
	}
	r := oneByteReader{bytes.NewReader(b.Bytes())}
	for i := uint64(1); i <= 2; i++ {
		f, err := ReadFrame(r)
		if err != nil {
			t.Fatal(err)
		}
		if f.FrameID != i || f.Payload[0] != byte(i) {
			t.Fatalf("frame %d: %#v", i, f)
		}
	}
}

func TestStreamHeaderAndInvalidFrameLengths(t *testing.T) {
	var b bytes.Buffer
	if err := WriteStreamHeader(&b, 0x10203040); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.Bytes(), []byte{0x10, 0x20, 0x30, 0x40}) {
		t.Fatalf("stream header %x", b.Bytes())
	}
	id, err := ReadStreamHeader(bytes.NewReader(b.Bytes()))
	if err != nil || id != 0x10203040 {
		t.Fatalf("read stream header %x: %v", id, err)
	}
	for _, n := range []uint32{0, MaxPictureBytes + 1} {
		var h [FrameHeaderBytes]byte
		binary.BigEndian.PutUint64(h[:8], 1)
		binary.BigEndian.PutUint32(h[16:], n)
		if _, err := ReadFrame(bytes.NewReader(h[:])); !errors.Is(err, ErrInvalidFrame) {
			t.Errorf("length %d: %v", n, err)
		}
	}
	var truncated bytes.Buffer
	_, _ = truncated.Write([]byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 2, 7})
	if _, err := ReadFrame(&truncated); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated payload: %v", err)
	}
}

func TestIsIDRAndGOPStart(t *testing.T) {
	annexB := func(types ...byte) []byte {
		var b []byte
		for _, typ := range types {
			b = append(b, 0, 0, 0, 1, typ<<1, 1, 0x55)
		}
		return b
	}
	if !IsIDR(annexB(20)) || IsIDR(annexB(19)) == false {
		t.Fatal("IDR NAL not recognized")
	}
	if IsIDR(annexB(1)) {
		t.Fatal("non-IDR recognized as IDR")
	}
	if !IsGOPStart(annexB(32, 33, 34, 19)) {
		t.Fatal("parameter sets plus IDR not recognized")
	}
	if !IsGOPStart(annexB(32, 33, 34, 19, 19)) {
		t.Fatal("multi-slice IDR not recognized")
	}
	if IsGOPStart(annexB(32, 33, 19)) {
		t.Fatal("missing PPS accepted")
	}
	if IsGOPStart(annexB(32, 34, 33, 19)) || IsGOPStart(annexB(32, 33, 34, 1, 19)) {
		t.Fatal("out-of-order parameters or preceding dependent picture accepted")
	}
	invalidHeader := annexB(32, 33, 34, 19)
	invalidHeader[len(invalidHeader)-2] = 0
	if IsGOPStart(invalidHeader) {
		t.Fatal("invalid NAL header accepted")
	}
	if IsIDR(annexB(1, 19)) {
		t.Fatal("IDR after dependent VCL accepted")
	}
	if !IsGOPStart(annexB(32, 33, 34, 39, 20, 20)) {
		t.Fatal("SEI before IDR_N_LP slices not accepted")
	}
	if IsGOPStart(annexB(32, 33, 34, 19, 20)) || IsGOPStart(annexB(32, 33, 34, 19, 1)) {
		t.Fatal("mixed slice types accepted")
	}
	if IsGOPStart(nil) || IsIDR(nil) || IsGOPStart(annexB(32, 33, 34)) {
		t.Fatal("access unit without an IDR accepted")
	}
	leading := append([]byte{0x55}, annexB(32, 33, 34, 19)...)
	if IsGOPStart(leading) || IsIDR(leading) {
		t.Fatal("data before the first start code accepted")
	}
	short := append([]byte{0, 0, 1, 32 << 1, 1}, annexB(33, 34, 19)...)
	if !IsGOPStart(short) {
		t.Fatal("three-byte start code not accepted")
	}
	empty := append(annexB(32, 33, 34), append([]byte{0, 0, 0, 1}, annexB(19)...)...)
	if IsGOPStart(empty) {
		t.Fatal("empty NAL unit accepted")
	}
	forbidden := annexB(32, 33, 34, 19)
	forbidden[4] |= 0x80
	if IsGOPStart(forbidden) {
		t.Fatal("forbidden zero bit accepted")
	}
}

func TestTemporalLayerSlices(t *testing.T) {
	// VideoToolbox's low-latency mode can place dependent slices in temporal
	// layers above 0. The receiver must accept them as non-IDR pictures.
	trail := []byte{0, 0, 0, 1, 1 << 1, 2, 0xd0}
	if !validNALs(trail, func(byte) bool { return true }) {
		t.Fatal("temporal layer 1 slice rejected")
	}
	if IsIDR(trail) || IsGOPStart(trail) {
		t.Fatal("temporal layer slice reported as an IDR")
	}
}

func FuzzAccessUnit(f *testing.F) {
	f.Add([]byte{0, 0, 0, 1, 32 << 1, 1, 0, 0, 1, 33 << 1, 1, 0, 0, 1, 34 << 1, 1, 0, 0, 1, 19 << 1, 1})
	f.Add([]byte{0, 0, 1})
	f.Fuzz(func(t *testing.T, data []byte) {
		if IsGOPStart(data) && !IsIDR(data) {
			t.Fatal("GOP start is not an IDR")
		}
	})
}

func FuzzReadFrame(f *testing.F) {
	var b bytes.Buffer
	_ = WriteFrame(&b, Frame{FrameID: 1, Payload: []byte{1, 2, 3}})
	f.Add(b.Bytes())
	f.Add([]byte{})
	f.Add(make([]byte, FrameHeaderBytes))
	f.Fuzz(func(t *testing.T, data []byte) { _, _ = ReadFrame(bytes.NewReader(data)) })
}
