// Package proto implements FreeAir's bounded video and control wire formats.
package proto

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	FrameHeaderBytes  = 20
	StreamHeaderBytes = 4
	MaxPictureBytes   = 8 << 20
)

var (
	ErrInvalidFrame        = errors.New("invalid frame")
	ErrInvalidStreamHeader = errors.New("invalid stream header")
)

// Frame is one encoded Annex B access unit.
type Frame struct {
	FrameID   uint64
	PTSMicros uint64
	Payload   []byte
}

func WriteStreamHeader(w io.Writer, id uint32) error {
	if id == 0 {
		return ErrInvalidStreamHeader
	}
	var b [StreamHeaderBytes]byte
	binary.BigEndian.PutUint32(b[:], id)
	return writeAll(w, b[:])
}
func ReadStreamHeader(r io.Reader) (uint32, error) {
	var b [StreamHeaderBytes]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	id := binary.BigEndian.Uint32(b[:])
	if id == 0 {
		return 0, ErrInvalidStreamHeader
	}
	return id, nil
}

func WriteFrame(w io.Writer, f Frame) error {
	if f.FrameID == 0 || len(f.Payload) == 0 || len(f.Payload) > MaxPictureBytes {
		return fmt.Errorf("%w: frame id %d payload size %d", ErrInvalidFrame, f.FrameID, len(f.Payload))
	}
	var h [FrameHeaderBytes]byte
	binary.BigEndian.PutUint64(h[0:8], f.FrameID)
	binary.BigEndian.PutUint64(h[8:16], f.PTSMicros)
	binary.BigEndian.PutUint32(h[16:20], uint32(len(f.Payload)))
	if err := writeAll(w, h[:]); err != nil {
		return err
	}
	return writeAll(w, f.Payload)
}
func ReadFrame(r io.Reader) (Frame, error) {
	var f Frame
	var h [FrameHeaderBytes]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return f, err
	}
	f.FrameID = binary.BigEndian.Uint64(h[0:8])
	n := binary.BigEndian.Uint32(h[16:20])
	if f.FrameID == 0 || n == 0 || n > MaxPictureBytes {
		return f, fmt.Errorf("%w: frame id %d payload size %d", ErrInvalidFrame, f.FrameID, n)
	}
	f.PTSMicros = binary.BigEndian.Uint64(h[8:16])
	f.Payload = make([]byte, int(n))
	if _, err := io.ReadFull(r, f.Payload); err != nil {
		return Frame{}, err
	}
	return f, nil
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if n < 0 || n > len(b) {
			return errors.New("invalid writer count")
		}
		b = b[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// IsIDR reports whether the first VCL NAL in an Annex B HEVC access unit is an
// IDR_W_RADL (type 19) or IDR_N_LP (type 20) slice. Additional slices in the
// same IDR picture are allowed. Malformed Annex B input is never an IDR.
func IsIDR(data []byte) bool {
	seen, idr := false, false
	ok := validNALs(data, func(typ byte) bool {
		if typ > 31 {
			return true
		}
		seen = true
		idr = typ == 19 || typ == 20
		return false
	})
	return ok && seen && idr
}

// IsGOPStart requires VPS, SPS and PPS in that order before the first IDR
// slice. Every VCL NAL must be a slice of that same IDR picture.
func IsGOPStart(data []byte) bool {
	stage := 0 // 1 VPS, 2 SPS, 3 PPS, 4 IDR
	idrType := byte(0)
	ok := validNALs(data, func(typ byte) bool {
		if typ <= 31 {
			switch {
			case typ != 19 && typ != 20:
				stage = -1
			case idrType != 0 && typ != idrType:
				stage = -1
			case idrType == 0 && stage != 3:
				stage = -1
			default:
				idrType, stage = typ, 4
			}
			return stage == 4
		}
		switch {
		case typ == 32 && stage == 0:
			stage = 1
		case typ == 33 && stage == 1:
			stage = 2
		case typ == 34 && stage == 2:
			stage = 3
		}
		return true
	})
	return ok && stage == 4
}

// validNALs calls visit with the type of each NAL unit until visit returns
// false. It reports false for input that does not begin with a start code,
// contains an empty NAL unit or a NAL unit header with the forbidden bit set or
// a zero temporal ID.
func validNALs(data []byte, visit func(byte) bool) bool {
	find := func(from int) (int, int) {
		for i := from; i+2 < len(data); i++ {
			if data[i] != 0 || data[i+1] != 0 {
				continue
			}
			if data[i+2] == 1 {
				return i, i + 3
			}
			if i+3 < len(data) && data[i+2] == 0 && data[i+3] == 1 {
				return i, i + 4
			}
		}
		return -1, -1
	}
	prefix, start := find(0)
	if prefix != 0 {
		return false
	}
	for {
		nextPrefix, next := find(start)
		end := len(data)
		if next >= 0 {
			end = nextPrefix
		}
		if end-start < 2 || data[start]&0x80 != 0 || data[start+1]&0x07 == 0 {
			return false
		}
		if !visit((data[start] >> 1) & 0x3f) {
			return true
		}
		if next < 0 {
			return true
		}
		start = next
	}
}
