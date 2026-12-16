package capture

import (
	"bytes"
	"errors"
	"testing"

	"freeair/pkg/proto"
)

// prefixed builds a length-prefixed sample from NAL units.
func prefixed(nalLen int, nals ...[]byte) []byte {
	var out []byte
	for _, n := range nals {
		for i := nalLen - 1; i >= 0; i-- {
			out = append(out, byte(len(n)>>(8*i)))
		}
		out = append(out, n...)
	}
	return out
}

func annexB(nals ...[]byte) []byte {
	var out []byte
	for _, n := range nals {
		out = append(out, 0, 0, 0, 1)
		out = append(out, n...)
	}
	return out
}

var (
	vps   = []byte{32 << 1, 1, 0x0c}
	sps   = []byte{33 << 1, 1, 0x01}
	pps   = []byte{34 << 1, 1, 0xc1}
	idr   = []byte{19 << 1, 1, 0xaf, 0x00, 0x00, 0x03, 0x01}
	slice = []byte{1 << 1, 1, 0xd0}
	sei   = []byte{39 << 1, 1, 0x05, 0x80}
)

func TestAppendAnnexB(t *testing.T) {
	for _, nalLen := range []int{1, 2, 4} {
		got, err := appendAnnexB(nil, prefixed(nalLen, sei, idr), nalLen, [][]byte{vps, sps, pps})
		if err != nil {
			t.Fatalf("nalLen %d: %v", nalLen, err)
		}
		if want := annexB(vps, sps, pps, sei, idr); !bytes.Equal(got, want) {
			t.Fatalf("nalLen %d: got % x, want % x", nalLen, got, want)
		}
		if !proto.IsGOPStart(got) {
			t.Fatalf("nalLen %d: keyframe is not a GOP start", nalLen)
		}
		got, err = appendAnnexB(nil, prefixed(nalLen, slice, slice), nalLen, nil)
		if err != nil || !bytes.Equal(got, annexB(slice, slice)) {
			t.Fatalf("nalLen %d: dependent frame % x, %v", nalLen, got, err)
		}
	}
}

func TestAppendAnnexBReusesBuffer(t *testing.T) {
	buf := make([]byte, 0, 64)
	got, err := appendAnnexB(buf, prefixed(4, slice), 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	if &got[0] != &buf[:1][0] {
		t.Fatal("conversion did not reuse the pooled buffer")
	}
}

func TestAppendAnnexBRejects(t *testing.T) {
	valid := prefixed(4, slice)
	tests := map[string]struct {
		sample []byte
		nalLen int
		params [][]byte
	}{
		"empty sample":         {nil, 4, nil},
		"length size 3":        {valid, 3, nil},
		"length size 0":        {valid, 0, nil},
		"truncated prefix":     {valid[:2], 4, nil},
		"truncated NAL":        {valid[:len(valid)-1], 4, nil},
		"zero-length NAL":      {[]byte{0, 0, 0, 0}, 4, nil},
		"length past end":      {[]byte{0, 0, 0, 9, 2, 1}, 4, nil},
		"trailing prefix byte": {append(prefixed(4, slice), 0), 4, nil},
		"empty parameter set":  {valid, 4, [][]byte{vps, {}, pps}},
	}
	for name, tt := range tests {
		out, err := appendAnnexB([]byte{7}, tt.sample, tt.nalLen, tt.params)
		if !errors.Is(err, errSample) {
			t.Fatalf("%s: error = %v", name, err)
		}
		if !bytes.Equal(out, []byte{7}) {
			t.Fatalf("%s: dst modified on error", name)
		}
	}
}

func TestAppendAnnexBSizeLimit(t *testing.T) {
	fits := make([]byte, proto.MaxPictureBytes-4)
	fits[0], fits[1] = 1<<1, 1
	out, err := appendAnnexB(nil, prefixed(4, fits), 4, nil)
	if err != nil || len(out) != proto.MaxPictureBytes {
		t.Fatalf("picture at the cap: len %d, %v", len(out), err)
	}
	over := make([]byte, proto.MaxPictureBytes-3)
	over[0], over[1] = 1<<1, 1
	if _, err := appendAnnexB(nil, prefixed(4, over), 4, nil); !errors.Is(err, errTooLarge) {
		t.Fatalf("oversized picture: %v", err)
	}
	if _, err := appendAnnexB(nil, prefixed(4, fits), 4, [][]byte{vps}); !errors.Is(err, errTooLarge) {
		t.Fatalf("parameter sets pushing past the cap: %v", err)
	}
}

func FuzzAppendAnnexB(f *testing.F) {
	f.Add(prefixed(4, sei, idr), uint8(4), true)
	f.Add(prefixed(2, slice), uint8(2), false)
	f.Add(prefixed(1, slice, slice), uint8(1), false)
	f.Add([]byte{0, 0, 0, 0}, uint8(4), false)
	f.Fuzz(func(t *testing.T, sample []byte, nalLen uint8, key bool) {
		var params [][]byte
		if key {
			params = [][]byte{vps, sps, pps}
		}
		out, err := appendAnnexB(nil, sample, int(nalLen), params)
		if err != nil {
			if out != nil {
				t.Fatal("output on error")
			}
			return
		}
		if len(out) > proto.MaxPictureBytes {
			t.Fatalf("output %d bytes exceeds the cap", len(out))
		}
		// Rebuild the expected output from the accepted sample.
		want := annexB(params...)
		for off := 0; off < len(sample); {
			n := 0
			for _, b := range sample[off : off+int(nalLen)] {
				n = n<<8 | int(b)
			}
			off += int(nalLen)
			want = append(want, annexB(sample[off:off+n])...)
			off += n
		}
		if !bytes.Equal(out, want) {
			t.Fatalf("got % x, want % x", out, want)
		}
	})
}
