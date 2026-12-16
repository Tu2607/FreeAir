package capture

import (
	"errors"
	"fmt"
	"slices"

	"freeair/pkg/proto"
)

var (
	errSample   = errors.New("capture: malformed encoded sample")
	errTooLarge = fmt.Errorf("capture: encoded picture exceeds %d bytes", proto.MaxPictureBytes)
)

var startCode = []byte{0, 0, 0, 1}

// appendAnnexB converts one length-prefixed HEVC sample to Annex B and
// appends it to dst in a single copy. Keyframes pass their VPS, SPS and PPS in
// params, which are written first. Every length is checked before copying, and
// output larger than proto.MaxPictureBytes is rejected.
func appendAnnexB(dst, sample []byte, nalLen int, params [][]byte) ([]byte, error) {
	if nalLen != 1 && nalLen != 2 && nalLen != 4 || len(sample) == 0 {
		return dst, errSample
	}
	size := 0
	for _, p := range params {
		if len(p) == 0 {
			return dst, errSample
		}
		size += len(startCode) + len(p)
	}
	for off := 0; off < len(sample); {
		n, ok := nalAt(sample, off, nalLen)
		if !ok {
			return dst, errSample
		}
		size += len(startCode) + n
		off += nalLen + n
	}
	if size > proto.MaxPictureBytes {
		return dst, errTooLarge
	}
	dst = slices.Grow(dst, size)
	for _, p := range params {
		dst = append(dst, startCode...)
		dst = append(dst, p...)
	}
	for off := 0; off < len(sample); {
		n, _ := nalAt(sample, off, nalLen)
		off += nalLen
		dst = append(dst, startCode...)
		dst = append(dst, sample[off:off+n]...)
		off += n
	}
	return dst, nil
}

// nalAt reads the length prefix at off and reports whether a non-empty NAL
// unit of that length follows within sample.
func nalAt(sample []byte, off, nalLen int) (int, bool) {
	if len(sample)-off < nalLen {
		return 0, false
	}
	n := 0
	for _, b := range sample[off : off+nalLen] {
		n = n<<8 | int(b)
	}
	return n, n > 0 && n <= len(sample)-off-nalLen
}
